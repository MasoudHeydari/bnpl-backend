package s3

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	coreobjectstorage "github.com/parstis/bnpl-backend/pkg/core/objectstorage"
)

// fakeS3 is a minimal path-style S3 emulation: PUT honoring If-None-Match: *,
// GET, and HEAD.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := r.URL.Path

	switch r.Method {
	case http.MethodPut:
		if _, exists := f.objects[key]; exists && r.Header.Get("If-None-Match") == "*" {
			w.WriteHeader(http.StatusPreconditionFailed)

			return
		}

		body, _ := io.ReadAll(r.Body)
		f.objects[key] = body
		f.types[key] = r.Header.Get("Content-Type")
		w.Header().Set("ETag", `"etag"`)
		w.WriteHeader(http.StatusOK)

	case http.MethodGet, http.MethodHead:
		body, ok := f.objects[key]
		if !ok {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusNotFound)

			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`<?xml version="1.0"?><Error><Code>NoSuchKey</Code></Error>`))
			}

			return
		}

		w.Header().Set("Content-Type", f.types[key])
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("ETag", `"etag"`)
		w.WriteHeader(http.StatusOK)

		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func newTestStore(t *testing.T) (*Store, *fakeS3) {
	t.Helper()

	fake := &fakeS3{objects: map[string][]byte{}, types: map[string]string{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	store, err := New(Config{
		Endpoint:        server.URL,
		Region:          "us-east-1",
		Bucket:          "bucket",
		AccessKeyID:     "key",
		SecretAccessKey: "secret",
		KeyPrefix:       "prefix",
		UsePathStyle:    true,
	})
	require.NoError(t, err)

	return store, fake
}

func TestStorePutIfAbsentGetHead(t *testing.T) {
	store, fake := newTestStore(t)
	ctx := context.Background()
	payload := []byte("%PDF-1.7 test")

	info, err := store.PutIfAbsent(ctx, "agreements/a/doc.pdf", bytes.NewReader(payload), int64(len(payload)), coreobjectstorage.PutOptions{
		ContentType: "application/pdf",
	})
	require.NoError(t, err)
	require.Equal(t, int64(len(payload)), info.Size)
	require.Contains(t, fake.objects, "/bucket/prefix/agreements/a/doc.pdf")

	_, err = store.PutIfAbsent(ctx, "agreements/a/doc.pdf", bytes.NewReader([]byte("other")), -1, coreobjectstorage.PutOptions{})
	require.ErrorIs(t, err, coreobjectstorage.ErrExists)

	head, err := store.Head(ctx, "agreements/a/doc.pdf")
	require.NoError(t, err)
	require.Equal(t, int64(len(payload)), head.Size)
	require.Equal(t, "application/pdf", head.ContentType)

	body, _, err := store.Get(ctx, "agreements/a/doc.pdf")
	require.NoError(t, err)

	got, err := io.ReadAll(body)
	require.NoError(t, err)
	require.NoError(t, body.Close())
	require.Equal(t, payload, got)
	require.False(t, coreobjectstorage.IsDisabled(store))
}

func TestStoreNotFoundAndInvalidKeys(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	_, err := store.Head(ctx, "missing")
	require.ErrorIs(t, err, coreobjectstorage.ErrNotFound)

	_, _, err = store.Get(ctx, "missing")
	require.ErrorIs(t, err, coreobjectstorage.ErrNotFound)

	for _, key := range []string{"", "/abs", "a/../b", "a//b", `a\b`} {
		_, err = store.Head(ctx, key)
		require.Error(t, err, key)
	}
}

func TestStoreRejectsSizeMismatchAndOversize(t *testing.T) {
	store, _ := newTestStore(t)
	store.maxObjectSize = 4

	_, err := store.PutIfAbsent(context.Background(), "k", strings.NewReader("abc"), 5, coreobjectstorage.PutOptions{})
	require.Error(t, err)

	_, err = store.PutIfAbsent(context.Background(), "k", strings.NewReader("abcdef"), -1, coreobjectstorage.PutOptions{})
	require.Error(t, err)
}

func TestNewValidatesConfig(t *testing.T) {
	_, err := New(Config{})
	require.Error(t, err)

	_, err = New(Config{Region: "r", Bucket: "b"})
	require.Error(t, err)
}
