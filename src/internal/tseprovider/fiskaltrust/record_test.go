package fiskaltrust_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
)

var closedAt = time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC)

// ut-docs#8927: the daily closing is an empty receipt of its own case. Sent
// again, it is the same request under the same id, so it exists only once.
func TestRecord_DayClose(t *testing.T) {
	r := newRig()
	rec := fiskaltrust.Record{ID: "z-1", Kind: fiskaltrust.RecordDayClose, At: closedAt}
	for range 2 {
		if res := r.p.Record(rec); res.Kind != tseprovider.KindOK {
			t.Fatalf("%+v", res)
		}
	}
	a, b := r.stub.Requests()[0], r.stub.Requests()[1]
	if a.Header[fiskaltrust.HeaderOperationID] != b.Header[fiskaltrust.HeaderOperationID] || !bytes.Equal(a.Body, b.Body) {
		t.Error("the repeated closing is another request")
	}
	m := decodeSign(t, a)
	if u64(t, m["ftReceiptCase"]) != 0x4445_2000_0000_2011 || m["cbReceiptReference"] != "z-1" || m["cbReceiptMoment"] != "2026-12-03T21:00:00Z" ||
		len(m["cbChargeItems"].([]any)) != 0 || len(m["cbPayItems"].([]any)) != 0 {
		t.Errorf("%s", a.Body)
	}
}

// The shape of the published examples DrawerMoneyManagement_3 and _4: cash on
// one side, the vault on the other, together nothing.
func TestRecord_CashMovement(t *testing.T) {
	for amount, want := range map[int64]float64{5000: 50, -1250: -12.5} {
		r := newRig()
		if res := r.p.Record(fiskaltrust.Record{ID: "m-1", Kind: fiskaltrust.RecordCash, Movement: "skim", At: closedAt, AmountMinor: amount}); res.Kind != tseprovider.KindOK {
			t.Fatalf("%+v", res)
		}
		m := decodeSign(t, r.stub.Requests()[0])
		pays := m["cbPayItems"].([]any)
		if u64(t, m["ftReceiptCase"]) != 0x4445_2000_0000_0002 || len(m["cbChargeItems"].([]any)) != 0 || len(pays) != 2 {
			t.Fatalf("%v", m)
		}
		vault, cash := pays[0].(map[string]any), pays[1].(map[string]any)
		if f64(t, vault["Amount"]) != -want || u64(t, vault["ftPayItemCase"]) != 0x4445_2000_0000_000C ||
			f64(t, cash["Amount"]) != want || u64(t, cash["ftPayItemCase"]) != 0x4445_2000_0000_0001 {
			t.Errorf("%v", pays)
		}
	}
}

// Nothing incomplete goes out, and no answer is ever made up.
func TestRecord_Refusals(t *testing.T) {
	for name, rec := range map[string]fiskaltrust.Record{
		"no id":           {Kind: fiskaltrust.RecordDayClose, At: closedAt},
		"no time":         {ID: "z", Kind: fiskaltrust.RecordDayClose},
		"unknown kind":    {ID: "z", Kind: "x", At: closedAt},
		"cash of nothing": {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "skim", At: closedAt},
		// A wrong signed record cannot be corrected. Only cash to the safe is a
		// transfer; a payout and a deposit refund are other types (DSFinV-K 3.0.1).
		"payout":         {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "payout", At: closedAt, AmountMinor: -500},
		"adjustment":     {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "adjustment", At: closedAt, AmountMinor: 500},
		"deposit refund": {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "deposit_refund", At: closedAt, AmountMinor: -25},
		"not said":       {ID: "z", Kind: fiskaltrust.RecordCash, At: closedAt, AmountMinor: -500},
	} {
		r := newRig()
		if res := r.p.Record(rec); res.Kind == tseprovider.KindOK || len(r.stub.Requests()) != 0 {
			t.Errorf("%s: %+v, %d requests", name, res, len(r.stub.Requests()))
		}
	}
	r := newRig()
	r.stub.SetFailedMode(true)
	if res := r.p.Record(fiskaltrust.Record{ID: "z-1", Kind: fiskaltrust.RecordDayClose, At: closedAt}); res.Kind != tseprovider.KindUnreachable {
		t.Errorf("failed mode: %+v", res)
	}
	if _, set := r.st.Get(fiskaltrust.FailedModeKey); !set {
		t.Error("failed mode is not noted")
	}
}
