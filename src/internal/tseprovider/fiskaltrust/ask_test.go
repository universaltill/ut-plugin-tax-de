package fiskaltrust_test

import (
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust/ftstub"
)

func skim() fiskaltrust.Record {
	return fiskaltrust.Record{ID: "skim-1", Kind: fiskaltrust.RecordCash, Movement: fiskaltrust.MovementSkim, At: fixedNow, AmountMinor: -500}
}

// ADR-0056, amendment 2 of 2026-12-27 (Proposed): the till asks for a stored
// answer. The request is the first one plus the flag "receipt request". Every
// ask has its own operation id: under an old one the service repeats its old
// "not there" (sandbox, 2026-12-27).
func TestAskRecord_IsTheSameReceiptWithTheRequestFlag(t *testing.T) {
	r := newRig()
	clock := fixedNow
	r.p = fiskaltrust.New(fiskaltrust.Config{Environment: fiskaltrust.EnvSandbox, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken), Store: r.st,
		Now: func() time.Time { clock = clock.Add(time.Second); return clock }}, r.stub)
	if res := r.p.Record(skim()); res.Kind != tseprovider.KindOK {
		t.Fatalf("%+v", res)
	}
	for range 2 {
		if found, res := r.p.AskRecord(skim()); !found || res.Kind != tseprovider.KindOK {
			t.Fatalf("%v %+v", found, res)
		}
	}
	q := r.stub.Requests()
	first, ask := decodeSign(t, q[0]), decodeSign(t, q[1])
	if u64(t, ask["ftReceiptCase"]) != u64(t, first["ftReceiptCase"])|0x8000_0000 {
		t.Errorf("case %v", ask["ftReceiptCase"])
	}
	for _, k := range []string{"cbReceiptReference", "cbReceiptMoment"} {
		if first[k] != ask[k] {
			t.Errorf("%s changed: %v, %v", k, first[k], ask[k])
		}
	}
	ids := map[string]bool{}
	for _, x := range q {
		ids[x.Header["x-operation-id"]] = true
	}
	if len(ids) != 3 {
		t.Errorf("%d operation ids for 3 requests", len(ids))
	}
	if k := r.p.Kept(); len(k) != 3 || k[1].Kind != fiskaltrust.RecordCash || k[1].Ref != "skim-1" {
		t.Errorf("kept %+v", k)
	}
}

// Only the service's own "nothing stored" means that it never got the
// movement. Every other failure leaves the question open.
func TestAskRecord_NotThere(t *testing.T) {
	for body, there := range map[string]bool{
		`{"type":"https://tools.ietf.org/html/rfc9110","title":"Error","status":400,"detail":"\" Empty response from Middleware.\""}`: false,
		`{"title":"Error","status":400,"detail":"something else"}`:                                                                    true,
		`Empty response from Middleware.`: true,
	} {
		r := newRig()
		r.stub.Next(ftstub.Reply{Status: 400, Body: []byte(body)})
		found, res := r.p.AskRecord(skim())
		if found || (res.Kind == tseprovider.KindOK) == there {
			t.Errorf("%s: found %v, %+v", body, found, res)
		}
	}
}

func TestAskRecord_Refusals(t *testing.T) {
	r := newRig()
	adjustment := skim()
	adjustment.Movement = "adjustment"
	if found, res := r.p.AskRecord(adjustment); found || res.Kind != tseprovider.KindOK {
		t.Errorf("a movement that was never sent: %v %+v", found, res)
	}
	closing := fiskaltrust.Record{ID: "day-1", Kind: fiskaltrust.RecordDayClose, At: fixedNow}
	if _, res := r.p.AskRecord(closing); res.Kind != tseprovider.KindNotSupported {
		t.Errorf("a closing: %+v", res)
	}
	if n := len(r.stub.Requests()); n != 0 {
		t.Errorf("%d requests", n)
	}
}

// The owner accepted ADR-0056 amendment 2 on 2026-12-29, after the sandbox
// test: real shops ask as well. Closed production records stay closed.
func TestAskRecord_Production(t *testing.T) {
	for _, open := range []bool{true, false} {
		r := newRig()
		r.p = fiskaltrust.New(fiskaltrust.Config{Environment: fiskaltrust.EnvProduction, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken), AllowProductionRecords: open,
			PosSystemID: "44444444-4444-4444-8444-444444444444", Store: r.st, Now: func() time.Time { return fixedNow }}, r.stub)
		found, res := r.p.AskRecord(skim())
		if n := len(r.stub.Requests()); open && (res.Kind == tseprovider.KindNotSupported || n != 1) || !open && (found || res.Kind != tseprovider.KindNotSupported || n != 0) {
			t.Errorf("records open %v: %v %+v, %d requests", open, found, res, n)
		}
	}
}
