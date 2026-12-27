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

// ADR-0056 amendment (Proposed): a sale of an outage goes out as "failed
// receipt" under the operation id of the sale itself. fiskaltrust answers 409
// when it already has that sale, so it can never be there twice.
func TestLateSale_IsTheSameReceiptWithTheFailedFlag(t *testing.T) {
	r := newRig()
	s := sale()
	r.p.Finish(s)
	if res := r.p.LateSale(s); res.Kind != tseprovider.KindUnreachable || res.Reason != fiskaltrust.ReasonAlreadyKnown {
		t.Errorf("a sale that is signed: %+v", res)
	}
	q := r.stub.Requests()
	if q[0].Header["x-operation-id"] != q[1].Header["x-operation-id"] {
		t.Error("the late receipt has another operation id")
	}
	first, late := decodeSign(t, q[0]), decodeSign(t, q[1])
	if u64(t, late["ftReceiptCase"]) != u64(t, first["ftReceiptCase"])|0x1_0000 {
		t.Errorf("case %v", late["ftReceiptCase"])
	}
	for _, k := range []string{"cbReceiptReference", "cbReceiptMoment"} {
		if first[k] != late[k] {
			t.Errorf("%s changed: %v, %v", k, first[k], late[k])
		}
	}
}

func TestLateSale_SentAgainIsTheSameRequest(t *testing.T) {
	r := newRig()
	for range 2 {
		if res := r.p.LateSale(sale()); res.Kind != tseprovider.KindOK {
			t.Fatalf("%+v", res)
		}
	}
	a, b := r.stub.Requests()[0], r.stub.Requests()[1]
	if a.Header["x-operation-id"] != b.Header["x-operation-id"] || !bytes.Equal(a.Body, b.Body) {
		t.Error("the repeated receipt is another request")
	}
}

// Nothing of it reaches a production account before the amendment is accepted.
func TestLateSaleAndCancel_NotInProduction(t *testing.T) {
	r := newRig()
	r.p = fiskaltrust.New(fiskaltrust.Config{Environment: fiskaltrust.EnvProduction, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken),
		PosSystemID: "44444444-4444-4444-8444-444444444444", Store: r.st, Now: func() time.Time { return fixedNow }}, r.stub)
	for name, f := range map[string]func() tseprovider.Result{
		"late":   func() tseprovider.Result { return r.p.LateSale(sale()) },
		"cancel": func() tseprovider.Result { return r.p.CancelSale(sale(), time.Now()) },
	} {
		if res := f(); res.Kind != tseprovider.KindNotSupported {
			t.Errorf("%s: %+v", name, res)
		}
	}
	if n := len(r.stub.Requests()); n != 0 {
		t.Errorf("%d requests to the production address", n)
	}
}

// ADR-0044 amendment (Proposed). Both sides negative: with only one of them the
// export's cash total was wrong (sandbox, 2026-12-27).
func TestCancelSale(t *testing.T) {
	r := newRig()
	s := sale()
	s.VAT = []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "2.04"}}
	s.Payments = []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "2.04"}}
	s.Items = []fiscalsign.Item{
		{Kind: fiscalsign.ItemArticle, Name: "Cola", Quantity: "2", Amount: 240, VATRate: "NORMAL"},
		{Kind: fiscalsign.ItemDiscount, Quantity: "1", Amount: -36, VATRate: "NORMAL"},
	}
	at := time.Date(2026, 12, 3, 9, 31, 0, 0, time.UTC)
	for range 2 {
		if res := r.p.CancelSale(s, at); res.Kind != tseprovider.KindOK {
			t.Fatalf("%+v", res)
		}
	}
	a, b := r.stub.Requests()[0], r.stub.Requests()[1]
	if a.Header["x-operation-id"] != b.Header["x-operation-id"] || !bytes.Equal(a.Body, b.Body) {
		t.Error("the repeated cancellation is another request")
	}
	m := decodeSign(t, a)
	if u64(t, m["ftReceiptCase"]) != 0x4445_2000_0004_0001 || m["cbPreviousReceiptReference"] != s.ReceiptRef || m["cbReceiptReference"] == s.ReceiptRef || m["cbReceiptMoment"] != "2026-12-03T09:31:00Z" {
		t.Errorf("head %s", a.Body)
	}
	items, pay := m["cbChargeItems"].([]any), m["cbPayItems"].([]any)
	for i, want := range [][2]float64{{-2, -2.4}, {1, 0.36}} {
		it := items[i].(map[string]any)
		if f64(t, it["Quantity"]) != want[0] || f64(t, it["Amount"]) != want[1] {
			t.Errorf("item %d %v", i, it)
		}
	}
	if f64(t, pay[0].(map[string]any)["Amount"]) != -2.04 {
		t.Errorf("payment %v", pay[0])
	}
}

// The entry stays with the manager until the cancellation itself is signed.
func TestCancelSale_WithoutASignatureIsNotDone(t *testing.T) {
	for _, state := range []uint64{0x4445_2000_0000_0000, 0x4445_2000_0000_0008} {
		r := newRig()
		r.st.Set(fiskaltrust.InitSentKey(fiskaltrust.EnvSandbox, testBox), "x")
		r.stub.Next(ftstub.Reply{Status: 200, Body: ftstub.WithRef(ftstub.Receipt(state, nil), "cancel-"+sale().SaleID)})
		if res := r.p.CancelSale(sale(), fixedNow); res.Kind != tseprovider.KindUnreachable {
			t.Errorf("state %x: %+v", state, res)
		}
	}
}

// A sale made while late receipts are being sent is signed like any other; the
// state of the queue says "failed mode", the signature is there (sandbox run of
// 2026-12-27, transaction 46).
func TestFinish_SignedInFailedModeIsSigned(t *testing.T) {
	r := newRig()
	if res := r.p.LateSale(sale()); res.Kind != tseprovider.KindOK {
		t.Fatalf("%+v", res)
	}
	s := sale()
	s.SaleID, s.ReceiptRef = "sale-2", "sale-2"
	ev, res := r.p.Finish(s)
	if res.Kind != tseprovider.KindOK || ev.Signature == "" {
		t.Errorf("%+v %+v", res, ev)
	}
	if _, set := r.st.Get(fiskaltrust.FailedModeKey); !set {
		t.Error("nothing says that the mode must be ended")
	}
	if res := r.p.ZeroReceipt("z", time.Time{}); res.Kind != tseprovider.KindOK {
		t.Errorf("%+v", res)
	}
	if _, set := r.st.Get(fiskaltrust.FailedModeKey); set {
		t.Error("the zero receipt did not end the mode")
	}
}
