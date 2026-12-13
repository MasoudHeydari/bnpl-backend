//go:build development

package fakefixture

import (
	"fmt"
	"io"
	"os"

	"gopkg.in/yaml.v3"
)

// Load reads exactly one strict YAML document. Decode errors intentionally
// omit the input, which can include personal data in a misconfigured file.
func Load(path string, target any) error {
	const op = "fakefixture.Load"

	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%s: open fixture: %w", op, err)
	}

	defer file.Close()

	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	err = decoder.Decode(target)
	if err != nil {
		return fmt.Errorf("%s: invalid fixture document", op)
	}

	var extra yaml.Node
	err = decoder.Decode(&extra)
	if err != io.EOF {
		return fmt.Errorf("%s: expected exactly one fixture document", op)
	}

	return nil
}
