//go:build development

package fakereply

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

const sampleServiceFixture = `
version: 1
services:
  fixture.test.Source:
    methods:
      Get:
        rules:
          - match: {name: null}
            error: {code: NOT_FOUND}
          - match: {name: "", options: {java_package: fixture}, dependency: [a, b]}
            response: {name: exact}
          - match: {name: "other", options: {optimized: true}}
            response: {name: nested}
        otherwise:
          response: {name: alternate}
`

func sampleService(t *testing.T) protoreflect.ServiceDescriptor {
	t.Helper()

	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:       proto.String("fakereply_fixture_contract.proto"),
		Package:    proto.String("fixture.test"),
		Syntax:     proto.String("proto3"),
		Dependency: []string{"google/protobuf/descriptor.proto"},
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name: proto.String("Source"),
			Method: []*descriptorpb.MethodDescriptorProto{{
				Name:       proto.String("Get"),
				InputType:  proto.String(".google.protobuf.FileDescriptorProto"),
				OutputType: proto.String(".google.protobuf.FileDescriptorProto"),
			}},
		}},
	}, protoregistry.GlobalFiles)
	require.NoError(t, err)

	return file.Services().ByName("Source")
}

func TestMatchPresenceNestedSubsetAndRepeatedExact(t *testing.T) {
	t.Parallel()

	const rpc = "/fixture.test.Source/Get"

	fixture := strings.Replace(sampleServiceFixture, "optimized: true", "optimize_for: CODE_SIZE", 1)
	conn, err := Parse(strings.NewReader(fixture), sampleService(t))
	require.NoError(t, err)

	cases := []struct {
		name string
		req  *descriptorpb.FileDescriptorProto
		out  string
		code codes.Code
	}{
		{name: "absent optional is not empty default", req: &descriptorpb.FileDescriptorProto{}, code: codes.NotFound},
		{
			name: "explicit empty and multiple AND conditions",
			req: &descriptorpb.FileDescriptorProto{
				Name:       proto.String(""),
				Options:    &descriptorpb.FileOptions{JavaPackage: proto.String("fixture"), GoPackage: proto.String("ignored")},
				Dependency: []string{"a", "b"},
			},
			out: "exact",
		},
		{
			name: "ordered repeated equality",
			req: &descriptorpb.FileDescriptorProto{
				Name:       proto.String(""),
				Options:    &descriptorpb.FileOptions{JavaPackage: proto.String("fixture")},
				Dependency: []string{"b", "a"},
			},
			out: "alternate",
		},
		{
			name: "nested enum and unrelated nested setting",
			req: &descriptorpb.FileDescriptorProto{
				Name:    proto.String("other"),
				Options: &descriptorpb.FileOptions{OptimizeFor: descriptorpb.FileOptions_CODE_SIZE.Enum(), GoPackage: proto.String("ignored")},
			},
			out: "nested",
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			out := &descriptorpb.FileDescriptorProto{}
			err := conn.Invoke(t.Context(), rpc, test.req, out)
			require.Equal(t, test.code, status.Code(err))
			require.Equal(t, test.out, out.GetName())
		})
	}
}

func TestOverlappingPartialMatchesAreRejected(t *testing.T) {
	t.Parallel()

	fixture := strings.Replace(sampleServiceFixture,
		`{name: "other", options: {optimized: true}}`,
		`{options: {go_package: distinct_field_is_not_exclusive}}`, 1)
	_, err := Parse(strings.NewReader(fixture), sampleService(t))
	require.ErrorContains(t, err, "overlap")
}
