package fiscalsign

import (
	"encoding/json"
	"testing"
)

// Lines of an order record: what was taken back is negative in all its numbers.
func TestRecordItems(t *testing.T) {
	yes, no := true, false
	line := func(s string) (l Line) {
		if err := json.Unmarshal([]byte(s), &l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	for _, c := range []struct {
		name, line string
		inclusive  *bool
		ok         bool
		amount     int64
		unitPrice  int64
	}{
		{"added", `{"name":"Tea","quantity":2,"unit_price":120,"amount":240,"rate_bp":1900}`, &yes, true, 240, 120},
		{"taken back", `{"name":"Tea","quantity":-2,"unit_price":120,"amount":-240,"rate_bp":1900}`, &yes, true, -240, 120},
		{"net prices", `{"name":"Tea","quantity":-1,"unit_price":100,"amount":-100,"tax":-19,"rate_bp":1900}`, &no, true, -119, 0},
		{"with a discount: the unit price would not fit", `{"name":"Tea","quantity":2,"unit_price":120,"discount":40,"amount":200,"rate_bp":1900}`, &yes, true, 200, 0},
		{"weight", `{"name":"Nuts","quantity":0.125,"unit_price":800,"amount":100,"rate_bp":700,"unit":"kg"}`, &yes, true, 100, 800},
		{"given away", `{"name":"Tea","quantity":1,"amount":0,"rate_bp":1900}`, &yes, true, 0, 0},
		{"mixed signs", `{"name":"Tea","quantity":-1,"amount":120,"rate_bp":1900}`, &yes, false, 0, 0},
		{"mixed signs, positive", `{"name":"Tea","quantity":1,"amount":-120,"rate_bp":1900}`, &yes, false, 0, 0},
		{"no name", `{"quantity":1,"amount":120,"rate_bp":1900}`, &yes, false, 0, 0},
		{"no quantity", `{"name":"Tea","quantity":0,"amount":0,"rate_bp":1900}`, &yes, false, 0, 0},
		{"unknown rate", `{"name":"Tea","quantity":1,"amount":120,"rate_bp":1234}`, &yes, false, 0, 0},
		{"price mode unknown", `{"name":"Tea","quantity":1,"amount":120,"rate_bp":1900}`, nil, false, 0, 0},
	} {
		got, ok := RecordItems([]Line{line(c.line)}, c.inclusive)
		if ok != c.ok || ok && (len(got) != 1 || got[0].Amount != c.amount || got[0].UnitPrice != c.unitPrice || got[0].VATRate == "") {
			t.Errorf("%s: %v %+v", c.name, ok, got)
		}
	}
	if _, ok := RecordItems(nil, &yes); ok {
		t.Error("a record without lines")
	}
}
