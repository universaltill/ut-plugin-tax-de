package fiskaltrust_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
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

// The published German table "Cash Drawer Movements (Kassenlade)": one charge
// item that names the purpose and the cash, both with the same amount.
func TestRecord_CashMovement(t *testing.T) {
	for _, c := range []struct {
		move    string
		amount  int64
		want    float64
		receipt uint64
		item    uint64
		vat     float64
	}{
		{"skim", -1250, -12.5, 0x4445_2000_0000_0002, 0x4445_2091_0000_00A8, 0},    // Geldtransit
		{"float", 10000, 100, 0x4445_2000_0000_0002, 0x4445_2091_0000_00A8, 0},     // change put in: Geldtransit
		{"difference", -50, -0.5, 0x4445_2000_0000_0002, 0x4445_2095_0000_00A8, 0}, // DifferenzSollIst
		{"difference", 25, 0.25, 0x4445_2000_0000_0002, 0x4445_2095_0000_00A8, 0},
		{"payout", -5000, -50, 0x4445_2000_0000_0002, 0x4445_2000_0000_00A8, 0},          // Auszahlung
		{"deposit_refund", -25, -0.25, 0x4445_2000_0000_0001, 0x4445_2000_0012_0003, 19}, // PfandRueckzahlung
	} {
		r := newRig()
		if res := r.p.Record(fiskaltrust.Record{ID: "m-1", Kind: fiskaltrust.RecordCash, Movement: c.move, At: closedAt, AmountMinor: c.amount, RateBP: 1900}); res.Kind != tseprovider.KindOK {
			t.Fatalf("%s: %+v", c.move, res)
		}
		m := decodeSign(t, r.stub.Requests()[0])
		items, pays := m["cbChargeItems"].([]any), m["cbPayItems"].([]any)
		if u64(t, m["ftReceiptCase"]) != c.receipt || len(items) != 1 || len(pays) != 1 {
			t.Fatalf("%s: %v", c.move, m)
		}
		item, cash := items[0].(map[string]any), pays[0].(map[string]any)
		if f64(t, item["Amount"]) != c.want || u64(t, item["ftChargeItemCase"]) != c.item || f64(t, item["VATRate"]) != c.vat || item["Description"] == "" ||
			f64(t, cash["Amount"]) != c.want || u64(t, cash["ftPayItemCase"]) != 0x4445_2000_0000_0001 {
			t.Errorf("%s: %v %v", c.move, item, cash)
		}
	}
}

// fiskaltrust says that it does not process returnable items yet, so a deposit
// refund goes to the sandbox only.
func TestRecord_DepositRefundStaysOutOfProduction(t *testing.T) {
	if fiskaltrust.MaySendDepositRefund(fiskaltrust.EnvProduction) || !fiskaltrust.MaySendDepositRefund(fiskaltrust.EnvSandbox) {
		t.Error("a deposit refund belongs in the sandbox only")
	}
}

// Nothing incomplete goes out, and no answer is ever made up.
func TestRecord_Refusals(t *testing.T) {
	for name, rec := range map[string]fiskaltrust.Record{
		"no id":           {Kind: fiskaltrust.RecordDayClose, At: closedAt},
		"no time":         {ID: "z", Kind: fiskaltrust.RecordDayClose},
		"unknown kind":    {ID: "z", Kind: "x", At: closedAt},
		"cash of nothing": {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "skim", At: closedAt},
		// A wrong signed record cannot be corrected.
		"adjustment":        {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "adjustment", At: closedAt, AmountMinor: 500},
		"float out of till": {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "float", At: closedAt, AmountMinor: -500},
		"no difference":     {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "difference", At: closedAt},
		"payout into till":  {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "payout", At: closedAt, AmountMinor: 500},
		"deposit into till": {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "deposit_refund", At: closedAt, AmountMinor: 25, RateBP: 1900},
		"deposit odd rate":  {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "deposit_refund", At: closedAt, AmountMinor: -25, RateBP: 800},
		"deposit no rate":   {ID: "z", Kind: fiskaltrust.RecordCash, Movement: "deposit_refund", At: closedAt, AmountMinor: -25},
		"not said":          {ID: "z", Kind: fiskaltrust.RecordCash, At: closedAt, AmountMinor: -500},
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

// The digits of fiskaltrust's German tables (ftChargeItemCase, ftPayItemCase,
// read 2026-12-26). "Non-cash" 0x2 is a stored-value card in the export; 0xB is
// "Unbar", which DSFinV-K allows when the till does not know the kind of card.
func TestSale_GermanVATDigitsAndPayment(t *testing.T) {
	for bucket, want := range map[string]uint64{"NORMAL": 3, "REDUCED_1": 1, "SPECIAL_RATE_1": 4, "SPECIAL_RATE_2": 5, "NULL": 7} {
		r := newRig()
		sale := sale()
		sale.VAT = []fiscalsign.VATAmount{{VATRate: bucket, Amount: "3.50"}}
		sale.Payments = []fiscalsign.PaymentAmount{{PaymentType: "NON_CASH", Amount: "3.50"}}
		r.p.Finish(sale)
		m := decodeSign(t, r.stub.Requests()[0])
		if got := u64(t, m["cbChargeItems"].([]any)[0].(map[string]any)["ftChargeItemCase"]) & 0xF; got != want {
			t.Errorf("%s: digit %d, want %d", bucket, got, want)
		}
		if got := u64(t, m["cbPayItems"].([]any)[0].(map[string]any)["ftPayItemCase"]); got != 0x4445_2000_0000_000B {
			t.Errorf("card payment: %#x", got)
		}
	}
}
