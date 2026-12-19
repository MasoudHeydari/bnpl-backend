package condition

import (
	"encoding/json"
	"testing"
)

func TestExactIntegerAndMissingNegatedFact(t *testing.T) {
	f := map[string]Kind{"amount": Integer}
	e := Expression{Field: "amount", Operator: "eq", Value: json.RawMessage(`9007199254740993`)}
	p, err := Compile(&e, f)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := p.Match(map[string]Value{"amount": IntegerValue(9007199254740993)})
	if err != nil || !ok {
		t.Fatal("integer precision lost")
	}
	p, err = Compile(&Expression{Not: &e}, f)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err = p.Match(nil); err == nil || ok {
		t.Fatal("missing fact must not authorize through not")
	}
}
func TestRejectInvalidConditions(t *testing.T) {
	f := map[string]Kind{"amount": Integer}
	for _, e := range []Expression{{}, {Field: "unknown", Operator: "eq", Value: json.RawMessage(`1`)}, {Field: "amount", Operator: "eq", Value: json.RawMessage(`1.5`)}, {All: []Expression{}}, {Field: "amount", Operator: "between", Value: json.RawMessage(`[2,1]`)}, {Any: []Expression{{Field: "amount", Operator: "eq", Value: json.RawMessage(`1`)}}, Field: "amount"}} {
		if _, err := Compile(&e, f); err == nil {
			t.Fatalf("accepted invalid expression: %+v", e)
		}
	}
}
