package fiskaltrust_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust/ftstub"
)

// ut-docs#9086, contract 1.32.0: fiskaltrust takes the start of the sale from
// the earliest Moment of its items ("Moment of a charge item", Germany). sale()
// is paid at 09:30:00.

func twoLines(first, second string) tseprovider.Sale {
	s := sale()
	s.VAT = []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "3.00"}}
	s.Payments = []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "3.00"}}
	s.Items = []fiscalsign.Item{
		{Kind: fiscalsign.ItemArticle, Name: "Tea", Quantity: "1", Amount: 100, VATRate: "NORMAL", At: first},
		{Kind: fiscalsign.ItemArticle, Name: "Cake", Quantity: "1", Amount: 200, VATRate: "NORMAL", At: second},
	}
	return s
}

func moments(t *testing.T, req fiskaltrust.Request) []string {
	t.Helper()
	var out []string
	for _, i := range decodeSign(t, req)["cbChargeItems"].([]any) {
		m, _ := i.(map[string]any)["Moment"].(string)
		out = append(out, m)
	}
	return out
}

func TestFinish_SendsWhenTheSaleBegan(t *testing.T) {
	const a, b, early, late = "2026-12-03T09:28:00Z", "2026-12-03T09:29:00Z", "2026-12-03T09:27:00Z", "2026-12-03T09:31:00Z"
	for name, c := range map[string]struct {
		started, first, second string
		want                   [2]string
	}{
		"each line has its own":                   {a, a, b, [2]string{a, b}},
		"first line was taken out again":          {early, b, a, [2]string{b, early}},
		"only the start is known":                 {early, "", "", [2]string{early, ""}},
		"no start":                                {"", b, "", [2]string{b, ""}},
		"another time zone":                       {"", "2026-12-03T10:28:00+01:00", "", [2]string{a, ""}},
		"clock set back: after the payment":       {late, late, late, [2]string{"", ""}},
		"only one line is after the payment":      {a, a, late, [2]string{a, ""}},
		"clock was not set: 31 days and more ago": {"1970-01-01T00:00:10Z", "1970-01-01T00:00:10Z", b, [2]string{"", b}},
		"not a time":                              {"soon", "x", "", [2]string{"", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig()
			s := twoLines(c.first, c.second)
			s.StartedAt = c.started
			if _, res := r.p.Finish(s); res.Kind != tseprovider.KindOK {
				t.Fatalf("not signed: %+v", res)
			}
			if got := moments(t, r.stub.Requests()[0]); got[0] != c.want[0] || got[1] != c.want[1] {
				t.Errorf("moments %q, want %q", got, c.want)
			}
		})
	}
}

// Sums per VAT rate go out when the lines do not add up. They carry the start too.
func TestFinish_SumsCarryTheStart(t *testing.T) {
	r := newRig()
	s := sale()
	s.Items, s.StartedAt = nil, "2026-12-03T09:28:00Z"
	r.p.Finish(s)
	if got := moments(t, r.stub.Requests()[0]); got[0] != s.StartedAt {
		t.Errorf("moments %q", got)
	}
}

// An older till sends no times: not one byte changes, and nothing says "Moment".
func TestFinish_WithoutTimesTheRequestIsAsBefore(t *testing.T) {
	r := newRig()
	r.p.Finish(twoLines("", ""))
	if bytes.Contains(r.stub.Requests()[0].Body, []byte("Moment\":\"\"")) || moments(t, r.stub.Requests()[0])[0] != "" {
		t.Errorf("%s", r.stub.Requests()[0].Body)
	}
}

// A return and a cancellation begin when they are made, not when the sale did.
func TestMoment_NotOnReturnsAndCancellations(t *testing.T) {
	s := twoLines("2026-12-03T09:28:00Z", "2026-12-03T09:29:00Z")
	s.StartedAt = "2026-12-03T09:28:00Z"
	r := newRig()
	r.p.CancelSale(s, time.Date(2026, 12, 3, 9, 40, 0, 0, time.UTC))
	s.SaleID, s.SaleType = "ret-1", "return"
	r.p.Finish(s)
	for i, q := range r.stub.Requests() {
		if got := moments(t, q); got[0] != "" || got[1] != "" {
			t.Errorf("request %d has %q", i, got)
		}
	}
	if n := len(r.stub.Requests()); n != 2 {
		t.Errorf("%d requests", n)
	}
}

// Nothing new reaches a production account before the sandbox run has shown it.
func TestMoment_ProductionWaitsForTheProof(t *testing.T) {
	for _, open := range []bool{false, true} {
		r := newRig()
		r.p = fiskaltrust.New(fiskaltrust.Config{Environment: fiskaltrust.EnvProduction, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken),
			PosSystemID: "44444444-4444-4444-8444-444444444444", AllowProductionMoments: open, Store: r.st, Now: func() time.Time { return fixedNow }}, r.stub)
		r.p.Finish(twoLines("2026-12-03T09:28:00Z", ""))
		if got := moments(t, r.stub.Requests()[0])[0] != ""; got != open {
			t.Errorf("open=%v: sent=%v", open, got)
		}
	}
	if fiskaltrust.ProductionMomentsProven {
		t.Error("open in production: name the sandbox run that proved it")
	}
}

// 0x…001F is the start of the sale as fiskaltrust recorded it. It is extra: a
// missing or unreadable one never costs the signature.
func TestEvidence_ActionStart(t *testing.T) {
	for data, want := range map[string]string{
		"2026-12-03T10:28:00+01:00":             "2026-12-03T09:28:00Z",
		"":                                      "",
		"yesterday":                             "",
		string(bytes.Repeat([]byte("9"), 5000)): "",
	} {
		r := newRig()
		r.stub.Next(ftstub.Reply{Status: 201, Body: ftstub.DEResponseAnd(fiskaltrust.SigTypeActionStart, data)})
		ev, res := r.p.Finish(sale())
		if res.Kind != tseprovider.KindOK || ev.ActionStart != want || ev.Signature == "" {
			t.Errorf("%.30q: start %q, %+v", data, ev.ActionStart, res)
		}
	}
}
