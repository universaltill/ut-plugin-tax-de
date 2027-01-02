package fiskaltrust_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust/ftstub"
)

// ut-docs#9086, ADR-0138 amendment 2027-01-02. All codes and the behaviour
// behind them were seen in the sandbox on 2027-01-02.

func order(id, first string, quantity string, amount int64) fiskaltrust.Record {
	return fiskaltrust.Record{ID: id, FirstID: first, Kind: fiskaltrust.RecordOrder, At: fixedNow,
		Items: []fiscalsign.Item{{Kind: fiscalsign.ItemArticle, Name: "Tea", Quantity: quantity, Amount: amount, VATRate: "NORMAL", Unit: "each"}}}
}

func productionRig(change func(*fiskaltrust.Config)) *rig {
	r := newRig()
	c := fiskaltrust.Config{Environment: fiskaltrust.EnvProduction, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken),
		PosSystemID: "44444444-4444-4444-8444-444444444444", Store: r.st, Now: func() time.Time { return fixedNow }}
	change(&c)
	r.p = fiskaltrust.New(c, r.stub)
	return r
}

// A change is a record of its own. Every later one names the first, because
// fiskaltrust makes the named reference the group of the export.
func TestRecord_Order(t *testing.T) {
	r := newRig()
	first := order("o-1", "", "2", 240)
	first.StartedAt = fixedNow.Add(-3 * time.Minute).Format(time.RFC3339)
	for _, rec := range []fiskaltrust.Record{first, order("o-2", "o-1", "-1", -120)} {
		if res := r.p.Record(rec); res.Kind != tseprovider.KindOK {
			t.Fatalf("%+v", res)
		}
	}
	for i, want := range []struct {
		prev             any
		quantity, amount float64
		moment           any
	}{{nil, 2, 2.4, first.StartedAt}, {"o-1", -1, -1.2, nil}} {
		m := decodeSign(t, r.stub.Requests()[i])
		items, pays := m["cbChargeItems"].([]any), m["cbPayItems"].([]any)
		if u64(t, m["ftReceiptCase"]) != 0x4445_2000_0000_3004 || len(items) != 1 || len(pays) != 0 || m["cbPreviousReceiptReference"] != want.prev {
			t.Fatalf("%d: %v", i, m)
		}
		item := items[0].(map[string]any)
		if f64(t, item["Quantity"]) != want.quantity || f64(t, item["Amount"]) != want.amount || item["Moment"] != want.moment || u64(t, item["ftChargeItemCase"]) != 0x4445_2000_0000_0003 {
			t.Errorf("%d: %v", i, item)
		}
	}
	if k := r.p.Kept(); len(k) != 2 || k[0].Kind != "order" || k[0].Ref != "o-1" {
		t.Errorf("kept %+v", k)
	}
}

func TestRecord_ClearedBasket(t *testing.T) {
	r := newRig()
	rec := order("c-1", "", "2", 240)
	rec.Kind = fiskaltrust.RecordAbort
	if res := r.p.Record(rec); res.Kind != tseprovider.KindOK {
		t.Fatalf("%+v", res)
	}
	m := decodeSign(t, r.stub.Requests()[0])
	if u64(t, m["ftReceiptCase"]) != 0x4445_2040_0000_3004 || len(m["cbPayItems"].([]any)) != 0 {
		t.Errorf("%v", m)
	}
}

// Only an unchanged request finds the stored answer (sandbox, 2027-01-02).
func TestAskRecord_OrderAndClearedBasketAskWithTheSameContent(t *testing.T) {
	for _, kind := range []string{fiskaltrust.RecordOrder, fiskaltrust.RecordAbort} {
		r := newRig()
		rec := order("o-2", "o-1", "2", 240)
		rec.Kind, rec.StartedAt = kind, fixedNow.Add(-time.Minute).Format(time.RFC3339)
		r.p.Record(rec)
		if found, res := r.p.AskRecord(rec); !found || res.Kind != tseprovider.KindOK {
			t.Fatalf("%s: %v %+v", kind, found, res)
		}
		sent, asked := string(r.stub.Requests()[0].Body), string(r.stub.Requests()[1].Body)
		a, b := decodeSign(t, r.stub.Requests()[0]), decodeSign(t, r.stub.Requests()[1])
		if u64(t, b["ftReceiptCase"]) != u64(t, a["ftReceiptCase"])|0x8000_0000 {
			t.Errorf("%s: case %v", kind, b["ftReceiptCase"])
		}
		if _, x, _ := strings.Cut(sent, `"cbReceiptReference"`); !strings.HasSuffix(asked, x) || !strings.Contains(x, "Moment") {
			t.Errorf("%s: the content changed:\n%s\n%s", kind, sent, asked)
		}
		r.stub.Next(ftstub.Reply{Status: 400, Body: []byte(`{"title":"Error","status":400,"detail":"\" Empty response from Middleware.\""}`)})
		if found, res := r.p.AskRecord(rec); found || res.Kind != tseprovider.KindOK {
			t.Errorf("%s not there: %v %+v", kind, found, res)
		}
	}
}

func TestRecord_OrderRefusals(t *testing.T) {
	empty, noRate, zero, long, longFirst := order("o", "", "1", 1), order("o", "", "1", 1), order("o", "", "0", 1), order(strings.Repeat("x", 51), "", "1", 1), order("o", strings.Repeat("x", 51), "1", 1)
	empty.Items, noRate.Items[0].VATRate = nil, "?"
	for name, rec := range map[string]fiskaltrust.Record{"no line": empty, "unknown rate": noRate, "nothing of it": zero, "long id": long, "long first id": longFirst} {
		r := newRig()
		if res := r.p.Record(rec); res.Kind == tseprovider.KindOK || len(r.stub.Requests()) != 0 {
			t.Errorf("%s: %+v, %d requests", name, res, len(r.stub.Requests()))
		}
	}
}

// Production takes each kind only after its own proof through the till.
func TestRecord_OrdersAndClearedBasketsInProduction(t *testing.T) {
	abort := order("c-1", "", "1", 120)
	abort.Kind = fiskaltrust.RecordAbort
	for _, c := range []struct {
		orders, aborts bool
		rec            fiskaltrust.Record
		want           bool
	}{{false, true, order("o-1", "", "1", 120), false}, {true, false, order("o-1", "", "1", 120), true}, {true, false, abort, false}, {false, true, abort, true}} {
		r := productionRig(func(f *fiskaltrust.Config) {
			f.AllowProductionRecords, f.AllowProductionOrders, f.AllowProductionAborts = true, c.orders, c.aborts
		})
		res := r.p.Record(c.rec)
		if (res.Kind == tseprovider.KindOK) != c.want || (!c.want && (res.Kind != tseprovider.KindNotSupported || len(r.stub.Requests()) != 0)) {
			t.Errorf("%+v: %+v", c, res)
		}
		if _, ask := r.p.AskRecord(c.rec); (ask.Kind == tseprovider.KindOK) != c.want {
			t.Errorf("%+v ask: %+v", c, ask)
		}
	}
	if fiskaltrust.ProductionOrdersProven || fiskaltrust.ProductionAbortsProven {
		t.Error("open in production: name the run through the till that proved it")
	}
}

func TestFinish_NamesTheFirstOrder(t *testing.T) {
	r := newRig()
	plain, paid := sale(), sale()
	paid.OrderRef = "o-1"
	r.p.Finish(plain)
	r.p.Finish(paid)
	a, b := r.stub.Requests()[0].Body, r.stub.Requests()[1].Body
	if m := decodeSign(t, r.stub.Requests()[1]); m["cbPreviousReceiptReference"] != "o-1" {
		t.Errorf("%s", b)
	}
	if !bytes.Equal(a, bytes.Replace(b, []byte(`"cbPreviousReceiptReference":"o-1",`), nil, 1)) {
		t.Error("more than the reference changed")
	}
	for name, ref := range map[string]string{"too long": strings.Repeat("x", 51)} {
		r, s := newRig(), sale()
		s.OrderRef = ref
		if _, res := r.p.Finish(s); res.Kind != tseprovider.KindOK || bytes.Contains(r.stub.Requests()[0].Body, []byte("Previous")) {
			t.Errorf("%s: %+v", name, res)
		}
	}
	p := productionRig(func(*fiskaltrust.Config) {})
	p.p.Finish(paid)
	if bytes.Contains(p.stub.Requests()[0].Body, []byte("Previous")) {
		t.Error("named in production before the proof")
	}
}

// fiskaltrust picks the VAT key by the time of the line (sandbox, 2027-01-02:
// a sale paid on 1 January 2021 with a line of the day before got the old key).
func TestMoment_DoesNotCrossAChangeOfVATRates(t *testing.T) {
	for _, c := range []struct{ entered, paid, want string }{
		{"2020-12-31T22:30:00Z", "2020-12-31T22:45:00Z", "2020-12-31T22:30:00Z"}, // both before
		{"2020-12-31T22:30:00Z", "2020-12-31T23:10:00Z", ""},                     // midnight in Germany
		{"2020-12-31T23:10:00Z", "2021-01-01T00:10:00Z", ""},                     // midnight in UTC
		{"2021-01-01T00:10:00Z", "2021-01-01T00:20:00Z", "2021-01-01T00:10:00Z"}, // both after
		{"2020-06-30T20:00:00Z", "2020-07-01T10:00:00Z", ""},
		{"2026-12-31T20:00:00Z", "2027-01-01T10:00:00Z", "2026-12-31T20:00:00Z"}, // a year without a change
	} {
		r := newRig()
		s := twoLines(c.entered, "")
		s.Moment, _ = time.Parse(time.RFC3339, c.paid)
		r.p.Finish(s)
		if got := moments(t, r.stub.Requests()[0])[0]; got != c.want {
			t.Errorf("%s paid %s: %q, want %q", c.entered, c.paid, got, c.want)
		}
	}
}
