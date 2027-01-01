package serdser

import (
	"encoding/json"
	"io"
)

// NewStrictJSONDecoder rejects unknown object fields. Consumers that stream
// arrays retain responsibility for item counts and the enclosing delimiter.
func NewStrictJSONDecoder(body io.Reader) *json.Decoder {
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	return decoder
}

// DecodeStrictJSON reads exactly one JSON document. The trailing flag
// distinguishes errors in a second document from first-document errors so
// callers can preserve their existing HTTP error contracts. A second valid
// document has trailing=true and err=nil.
func DecodeStrictJSON(body io.Reader, dst any) (trailing bool, err error) {
	decoder := NewStrictJSONDecoder(body)
	if err := decoder.Decode(dst); err != nil {
		return false, err
	}

	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return true, err
	}

	return false, nil
}
