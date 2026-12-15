//go:build development

package fakereply

import (
	"errors"
	"fmt"
	"io"
	"os"

	"gopkg.in/yaml.v3"
)

// LoadDocument loads a typed fixture without requiring an RPC descriptor.
// It is used by Credit Assessment, which has no provider-owned protobuf yet.
func LoadDocument(path string, target any) error {
	const op = "fakereply.LoadDocument"

	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%s: open fixture: %w", op, err)
	}

	defer file.Close()

	return DecodeDocument(file, target)
}

// DecodeDocument reads exactly one strict YAML document. Decode errors omit
// input values, which may contain personal data in a misconfigured file.
func DecodeDocument(r io.Reader, target any) error {
	const op = "fakereply.DecodeDocument"

	decoder := yaml.NewDecoder(r)
	decoder.KnownFields(true)

	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%s: invalid fixture document", op)
	}

	var extra yaml.Node

	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: expected exactly one fixture document", op)
	}

	return nil
}
