package dynamicpolicy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// DecodeObject rejects missing, null, duplicate and unknown fields. Unlike a
// zero-value decode it distinguishes an intentional zero from a missing value.
func DecodeObject(raw json.RawMessage, target any, required ...string) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('{') {
		return fmt.Errorf("policy configuration must be an object")
	}
	fields := map[string]bool{}
	allowed := make(map[string]bool, len(required))
	for _, field := range required {
		allowed[field] = true
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return err
		}
		name, ok := key.(string)
		if !ok || fields[name] {
			return fmt.Errorf("duplicate or invalid configuration field %v", key)
		}
		if !allowed[name] {
			return fmt.Errorf("unknown configuration field %s", name)
		}
		fields[name] = true
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return err
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("null configuration field %s", name)
		}
	}
	if _, err = d.Token(); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return fmt.Errorf("trailing policy configuration")
	}
	for _, name := range required {
		if !fields[name] {
			return fmt.Errorf("missing configuration field %s", name)
		}
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(target)
}
