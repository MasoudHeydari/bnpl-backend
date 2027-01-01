package dynamicpolicy

import (
	"encoding/json"
	"testing"
)

func TestDecodeObjectRequiresExplicitTypedFields(t *testing.T) {
	type config struct {
		Value int `json:"value"`
	}
	for _, raw := range []string{`{}`, `{"value":null}`, `{"value":0,"value":1}`, `{"value":0,"other":1}`, `{"value":0,"Value":1}`, `{"value":0} {}`, `{"value":"0"}`} {
		var c config
		if err := DecodeObject(json.RawMessage(raw), &c, "value"); err == nil {
			t.Fatalf("accepted invalid configuration: %s", raw)
		}
	}
	var c config
	if err := DecodeObject(json.RawMessage(`{"value":0}`), &c, "value"); err != nil || c.Value != 0 {
		t.Fatalf("explicit zero rejected: %v", err)
	}
}
