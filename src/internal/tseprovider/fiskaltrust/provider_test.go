package fiskaltrust_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust/ftstub"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/providertest"
)

const (
	testBox   = "11111111-2222-4333-8444-555555555555"
	testToken = "tok-SECRET-do-not-leak-123"
	lateFlag  = uint64(0x0001_0000) // the flag bit of 0x2000_0001_0000 (ADR-0056): never sent
)

var fixedNow = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

type spyLog struct{ lines []string }

func (s *spyLog) Logf(format string, args ...any) {
	s.lines = append(s.lines, fmt.Sprintf(format, args...))
}

type rig struct {
	p    *fiskaltrust.Provider
	stub *ftstub.Stub
	log  *spyLog
	st   *fiskaltrust.MemStore
}

func newRig() *rig {
	r := &rig{stub: ftstub.New(testBox, testToken), log: &spyLog{}, st: fiskaltrust.NewMemStore()}
	r.p = fiskaltrust.New(fiskaltrust.Config{
		Environment: fiskaltrust.EnvSandbox, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken),
		Logger: r.log, Store: r.st, Now: func() time.Time { return fixedNow },
	}, r.stub)
	return r
}

func sale() tseprovider.Sale {
	s := providertest.FixtureSale
	s.Moment = time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
	s.ReceiptRef = "R-1"
	return s
}

func decodeSign(t *testing.T, req fiskaltrust.Request) map[string]any {
	t.Helper()
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(req.Body))
	d.UseNumber() // ftReceiptCase is a uint64: float64 would round it
	if err := d.Decode(&m); err != nil {
		t.Fatalf("body not JSON: %v: %s", err, req.Body)
	}
	return m
}

func u64(t *testing.T, v any) uint64 {
	t.Helper()
	n, ok := v.(json.Number)
	if !ok {
		t.Fatalf("%v (%T) is not a number", v, v)
	}
	u, err := strconv.ParseUint(n.String(), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func f64(t *testing.T, v any) float64 {
	t.Helper()
	n, ok := v.(json.Number)
	if !ok {
		t.Fatalf("%v (%T) is not a number", v, v)
	}
	f, err := n.Float64()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFinish_ApprovedMapsDEEvidenceAndQR(t *testing.T) {
	r := newRig()
	ev, res := r.p.Finish(sale())
	if res.Kind != tseprovider.KindOK || res.Reason != "" {
		t.Fatalf("res = %+v", res)
	}
	want := ftstub.WantEvidence(1)
	if ev != want {
		t.Fatalf("evidence = %+v\nwant %+v", ev, want)
	}
	if ev.QRCodeData == "" || len(ev.QRCodeData) > fiscalsign.ReceiptQRMaxBytes {
		t.Fatalf("QR payload len %d not in 1..1024", len(ev.QRCodeData))
	}
}

func TestFinish_RequestShape(t *testing.T) {
	r := newRig()
	r.p.Finish(sale())
	reqs := r.stub.Requests()
	if len(reqs) != 1 || reqs[0].Method != "POST" || reqs[0].URL != "https://possystem-api-sandbox.fiskaltrust.eu/v2/sign" {
		t.Fatalf("requests = %+v", reqs)
	}
	m := decodeSign(t, reqs[0])
	if m["cbReceiptReference"] != "R-1" || m["cbReceiptMoment"] != "2026-12-03T09:30:00Z" {
		t.Errorf("ref/moment = %v / %v", m["cbReceiptReference"], m["cbReceiptMoment"])
	}
	if got := u64(t, m["ftReceiptCase"]); got != 0x4445_2000_0000_0001 {
		t.Errorf("ftReceiptCase = %#x", got)
	}
	items := m["cbChargeItems"].([]any)
	if len(items) != 1 {
		t.Fatalf("charge items = %v", items)
	}
	it := items[0].(map[string]any)
	if f64(t, it["Amount"]) != 13.18 || f64(t, it["VATRate"]) != 19 || f64(t, it["Quantity"]) != 1 || it["Description"] == "" {
		t.Errorf("charge item = %v", it)
	}
	if u64(t, it["ftChargeItemCase"]) == 0 {
		t.Errorf("ftChargeItemCase missing")
	}
	pays := m["cbPayItems"].([]any)
	if len(pays) != 1 || f64(t, pays[0].(map[string]any)["Amount"]) != 13.18 {
		t.Errorf("pay items = %v", pays)
	}
	// the amount is the exact decimal string, not a float re-render
	if !strings.Contains(string(reqs[0].Body), `"Amount":13.18`) {
		t.Errorf("amount not verbatim in %s", reqs[0].Body)
	}
}

func TestFinish_OnePerVATBucketAndReducedRate(t *testing.T) {
	r := newRig()
	s := sale()
	s.VAT = []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "10.00"}, {VATRate: "REDUCED_1", Amount: "5.35"}}
	s.Payments = []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "5.35"}, {PaymentType: "NON_CASH", Amount: "10.00"}}
	r.p.Finish(s)
	m := decodeSign(t, r.stub.Requests()[0])
	items := m["cbChargeItems"].([]any)
	if len(items) != 2 || f64(t, items[1].(map[string]any)["VATRate"]) != 7 {
		t.Fatalf("items = %v", items)
	}
	pays := m["cbPayItems"].([]any)
	if len(pays) != 2 || u64(t, pays[0].(map[string]any)["ftPayItemCase"]) == u64(t, pays[1].(map[string]any)["ftPayItemCase"]) {
		t.Fatalf("cash and non-cash must differ: %v", pays)
	}
}

// Returns are not signed until the sandbox run proves the refund shape (the
// swagger's own refund examples use Quantity -1, negative amounts, the
// direction flag on pay items and cbPreviousReceiptReference).
func TestFinish_ReturnIsUnmappedAndSendsNothing(t *testing.T) {
	r := newRig()
	s := sale()
	s.SaleType = "return"
	ev, res := r.p.Finish(s)
	if res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_unmapped_sale" || ev != (tseprovider.Evidence{}) || len(r.stub.Requests()) != 0 {
		t.Fatalf("%+v %+v reqs=%d", ev, res, len(r.stub.Requests()))
	}
}

func TestFinish_UnmappedVATOrAmountIsUnreachableAndSendsNothing(t *testing.T) {
	for name, mut := range map[string]func(*tseprovider.Sale){
		"vat":    func(s *tseprovider.Sale) { s.VAT = []fiscalsign.VATAmount{{VATRate: "WEIRD", Amount: "1.00"}} },
		"amount": func(s *tseprovider.Sale) { s.VAT = []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "1e3"}} },
		"leading zero (json.Number refuses it)": func(s *tseprovider.Sale) {
			s.VAT = []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "007.00"}}
		},
		"leading zero pay": func(s *tseprovider.Sale) {
			s.Payments = []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "00.50"}}
		},
		"empty sale":  func(s *tseprovider.Sale) { s.VAT, s.Payments = nil, nil },
		"zero moment": func(s *tseprovider.Sale) { s.Moment = time.Time{} },
		"no sale id":  func(s *tseprovider.Sale) { s.SaleID = "" },
	} {
		r := newRig()
		s := sale()
		mut(&s)
		ev, res := r.p.Finish(s)
		if res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_unmapped_sale" || ev != (tseprovider.Evidence{}) || len(r.stub.Requests()) != 0 {
			t.Errorf("%s: %+v %+v reqs=%d", name, ev, res, len(r.stub.Requests()))
		}
	}
}

func TestHeaders_OnEverySignAndEchoCall(t *testing.T) {
	r := newRig()
	r.p.Finish(sale())
	r.p.Status()
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	for _, q := range r.stub.Requests() {
		if q.Header["x-cashbox-id"] != testBox || q.Token.Reveal() != testToken {
			t.Errorf("%s: auth headers = %v", q.URL, q.Header)
		}
		if q.Header["x-possystem-id"] != fiskaltrust.SandboxPosSystemID {
			t.Errorf("%s: possystem = %q", q.URL, q.Header["x-possystem-id"])
		}
		if !uuid.MatchString(q.Header["x-operation-id"]) {
			t.Errorf("%s: operation id %q is not a UUIDv5", q.URL, q.Header["x-operation-id"])
		}
		if q.Header["Content-Type"] != "application/json" {
			t.Errorf("%s: content type %q", q.URL, q.Header["Content-Type"])
		}
	}
}

func TestOperationID_StableForSameSaleAcrossRetries(t *testing.T) {
	r := newRig()
	r.stub.Next(ftstub.Reply{Err: errors.New("connection reset")})
	if _, res := r.p.Finish(sale()); res.Reason != "ft_transport" {
		t.Fatalf("first = %+v", res)
	}
	ev, res := r.p.Finish(sale())
	if res.Kind != tseprovider.KindOK || ev.TransactionNumber != 1 {
		t.Fatalf("retry = %+v %+v", ev, res)
	}
	q := r.stub.Requests()
	if q[0].Header["x-operation-id"] != q[1].Header["x-operation-id"] {
		t.Errorf("a retry must reuse the sale's operation id: %q vs %q", q[0].Header["x-operation-id"], q[1].Header["x-operation-id"])
	}
	// replay of a finished sale: same id + same body => original result (200), same evidence.
	ev2, res2 := r.p.Finish(sale())
	if res2.Kind != tseprovider.KindOK || ev2 != ev {
		t.Errorf("replay = %+v %+v", ev2, res2)
	}
	// different sale => different id
	other := sale()
	other.SaleID = "sale-2"
	other.ReceiptRef = "R-2"
	r.p.Finish(other)
	q = r.stub.Requests()
	if q[len(q)-1].Header["x-operation-id"] == q[0].Header["x-operation-id"] {
		t.Error("two sales share an operation id")
	}
}

func TestFinish_DifferentBodySameOperationIsConflictNeverNewID(t *testing.T) {
	r := newRig()
	r.p.Finish(sale())
	changed := sale()
	changed.VAT = []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "99.00"}}
	_, res := r.p.Finish(changed)
	if res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_operation_conflict" {
		t.Fatalf("res = %+v", res)
	}
	q := r.stub.Requests()
	if q[0].Header["x-operation-id"] != q[1].Header["x-operation-id"] || len(q) != 2 {
		t.Errorf("no second operation id may be minted for a sale: %d requests", len(q))
	}
}

func TestReceiptRefFallsBackToSaleID(t *testing.T) {
	r := newRig()
	s := sale()
	s.ReceiptRef = ""
	if _, res := r.p.Finish(s); res.Kind != tseprovider.KindOK {
		t.Fatalf("res = %+v", res)
	}
	if m := decodeSign(t, r.stub.Requests()[0]); m["cbReceiptReference"] != "sale-1" {
		t.Errorf("ref = %v", m["cbReceiptReference"])
	}
}

type outcomeCase struct {
	name       string
	reply      ftstub.Reply
	wantKind   tseprovider.Kind
	wantReason string
}

func outcomeCases() []outcomeCase {
	return []outcomeCase{
		{"transport error", ftstub.Reply{Err: errors.New("dial tcp: no such host")}, tseprovider.KindUnreachable, "ft_transport"},
		{"timeout", ftstub.Reply{Err: fiskaltrust.ErrTimeout}, tseprovider.KindUnreachable, "ft_transport"},
		{"500", ftstub.Reply{Status: 500, Body: ftstub.Problem(500, "server error", "", "")}, tseprovider.KindUnreachable, "ft_http_5xx"},
		{"502", ftstub.Reply{Status: 502}, tseprovider.KindUnreachable, "ft_http_5xx"},
		{"503", ftstub.Reply{Status: 503}, tseprovider.KindUnreachable, "ft_http_5xx"},
		{"401", ftstub.Reply{Status: 401, Body: ftstub.Problem(401, "Unauthorized", "", "")}, tseprovider.KindUnreachable, "ft_auth"},
		{"403", ftstub.Reply{Status: 403}, tseprovider.KindUnreachable, "ft_auth"},
		{"400 structured content errors", ftstub.Reply{Status: 400, Body: ftstub.ProblemErrors(400, "One or more validation errors occurred.", map[string][]string{"cbChargeItems[0].Amount": {"invalid"}, "CbPayItems[1].Description": {"required"}})}, tseprovider.KindCannotSign, "ft_rejected_content"},
		{"400 errors map with one non-content key", ftstub.Reply{Status: 400, Body: ftstub.ProblemErrors(400, "Validation", map[string][]string{"cbChargeItems[0].Amount": {"x"}, "x-operation-id": {"reused"}})}, tseprovider.KindUnreachable, "ft_bad_request"},
		{"400 key without path boundary", ftstub.Reply{Status: 400, Body: ftstub.ProblemErrors(400, "V", map[string][]string{"ChargeItemsCaseUnknownQueue": {"x"}})}, tseprovider.KindUnreachable, "ft_bad_request"},
		{"400 null messages", ftstub.Reply{Status: 400, Body: []byte(`{"title":"V","errors":{"cbChargeItems":null}}`)}, tseprovider.KindUnreachable, "ft_bad_request"},
		{"400 empty messages", ftstub.Reply{Status: 400, Body: ftstub.ProblemErrors(400, "V", map[string][]string{"cbChargeItems": {}})}, tseprovider.KindUnreachable, "ft_bad_request"},
		{"400 bare prefix key and dot path", ftstub.Reply{Status: 400, Body: ftstub.ProblemErrors(400, "V", map[string][]string{"cbChargeItems": {"x"}, "$.cbPayItems.Amount": {"y"}})}, tseprovider.KindCannotSign, "ft_rejected_content"},
		{"400 empty errors map", ftstub.Reply{Status: 400, Body: ftstub.ProblemErrors(400, "Validation", map[string][]string{})}, tseprovider.KindUnreachable, "ft_bad_request"},
		{"400 free text rate limit", ftstub.Reply{Status: 400, Body: ftstub.Problem(400, "Too many requests: amount of calls exceeded", "", "")}, tseprovider.KindUnreachable, "ft_bad_request"},
		{"400 free text op id reuse", ftstub.Reply{Status: 400, Body: ftstub.Problem(400, "Bad", "", "x-operation-id already used with a different body (cbReceiptMoment differs)")}, tseprovider.KindUnreachable, "ft_bad_request"},
		{"400 free text queue not started", ftstub.Reply{Status: 400, Body: ftstub.Problem(400, "Bad", "", "Queue not started; ftReceiptCase initial-operation required, cbChargeItems")}, tseprovider.KindUnreachable, "ft_bad_request"},
		{"400 config", ftstub.Reply{Status: 400, Body: ftstub.Problem(400, "Bad request", "", "header x-cashbox-id is not valid")}, tseprovider.KindUnreachable, "ft_bad_request"},
		{"400 not problem json", ftstub.Reply{Status: 400, Body: []byte("<html>")}, tseprovider.KindUnreachable, "ft_bad_request"},
		{"409", ftstub.Reply{Status: 409}, tseprovider.KindUnreachable, "ft_operation_conflict"},
		{"422", ftstub.Reply{Status: 422}, tseprovider.KindUnreachable, "ft_operation_conflict"},
		{"404 other", ftstub.Reply{Status: 404}, tseprovider.KindUnreachable, "ft_http_other"},
		{"failed mode", ftstub.Reply{Status: 201, Body: ftstub.DEResponse(0x4445_2000_0000_0002)}, tseprovider.KindUnreachable, "ft_failed_mode"},
		{"queue stopped", ftstub.Reply{Status: 201, Body: ftstub.DEResponse(0x4445_2000_0000_0001)}, tseprovider.KindUnreachable, "ft_queue_stopped"},
		{"scu switch", ftstub.Reply{Status: 201, Body: ftstub.DEResponse(0x4445_2000_0000_0100)}, tseprovider.KindUnreachable, "ft_scu_switch"},
		{"not fiscalised E", ftstub.Reply{Status: 201, Body: ftstub.DEResponse(0x4445_2000_EEEE_EEEE)}, tseprovider.KindUnreachable, "ft_not_fiscalised"},
		{"not fiscalised F", ftstub.Reply{Status: 201, Body: ftstub.DEResponse(0x4445_2000_FFFF_FFFF)}, tseprovider.KindUnreachable, "ft_not_fiscalised"},
		{"late signing state", ftstub.Reply{Status: 201, Body: ftstub.DEResponse(0x4445_2000_0000_0008)}, tseprovider.KindUnreachable, "ft_late_signing_state"},
		{"unknown flag", ftstub.Reply{Status: 201, Body: ftstub.DEResponse(0x4445_2000_0001_0000)}, tseprovider.KindUnreachable, "ft_state_unknown"},
		{"evidence missing", ftstub.Reply{Status: 201, Body: ftstub.DEResponseWithout(0, fiskaltrust.SigTypeSignature)}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"evidence unparseable", ftstub.Reply{Status: 201, Body: ftstub.DEResponseWith(fiskaltrust.SigTypeTxNumber, "not-a-number")}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"body not JSON", ftstub.Reply{Status: 201, Body: []byte("garbage")}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"no signatures", ftstub.Reply{Status: 200, Body: ftstub.Receipt(0x4445_2000_0000_0000, nil)}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"empty object 200", ftstub.Reply{Status: 200, Body: []byte(`{}`)}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"null 200", ftstub.Reply{Status: 200, Body: []byte(`null`)}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"ftState absent", ftstub.Reply{Status: 201, Body: ftstub.WithoutField(ftstub.DEResponse(0x4445_2000_0000_0000), "ftState")}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"austrian country", ftstub.Reply{Status: 201, Body: ftstub.DEResponse(0x4154_2000_0000_0000)}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"queue item id absent", ftstub.Reply{Status: 201, Body: ftstub.WithoutField(ftstub.DEResponse(0x4445_2000_0000_0000), "ftQueueItemID")}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"answer for another receipt", ftstub.Reply{Status: 201, Body: ftstub.WithRef(ftstub.DEResponse(0x4445_2000_0000_0000), "OTHER")}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"huge signature", ftstub.Reply{Status: 201, Body: ftstub.DEResponseWith(fiskaltrust.SigTypeSignature, strings.Repeat("A", 5<<20))}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"huge algorithm", ftstub.Reply{Status: 201, Body: ftstub.DEResponseWith(fiskaltrust.SigTypeAlgorithm, strings.Repeat("A", 500))}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"huge serial", ftstub.Reply{Status: 201, Body: ftstub.DEResponseWith(0x4445_2000_0000_0023, strings.Repeat("S", 500))}, tseprovider.KindUnreachable, "ft_evidence_missing"},
		{"too many items", ftstub.Reply{Status: 201, Body: ftstub.DEResponseManyItems(100)}, tseprovider.KindUnreachable, "ft_evidence_missing"},
	}
}

func TestFinish_UnreadSignatureItemsAreIgnoredWhateverTheirSize(t *testing.T) {
	for _, n := range []int{129, 300, 20000} {
		r := newRig()
		r.stub.Next(ftstub.Reply{Status: 201, Body: ftstub.DEResponseWithExtra(0x4445_2000_0000_0014, n)})
		ev, res := r.p.Finish(sale())
		if res.Kind != tseprovider.KindOK || ev.TransactionNumber != 1 {
			t.Errorf("unread %d-byte item: %+v %+v", n, ev, res)
		}
	}
}

func TestFinish_FailureMappingTable(t *testing.T) {
	for _, c := range outcomeCases() {
		t.Run(c.name, func(t *testing.T) {
			r := newRig()
			// a mapping table, not the init flow: the init was "already sent"
			r.st.Set(fiskaltrust.InitSentKey(fiskaltrust.EnvSandbox, testBox), "x")
			r.stub.Next(c.reply)
			ev, res := r.p.Finish(sale())
			if res.Kind != c.wantKind || res.Reason != c.wantReason {
				t.Fatalf("res = %+v, want %s/%s", res, c.wantKind, c.wantReason)
			}
			if ev != (tseprovider.Evidence{}) {
				t.Errorf("non-OK Finish returned evidence %+v", ev)
			}
			if !regexp.MustCompile(`^[a-z0-9_]{1,64}$`).MatchString(res.Reason) {
				t.Errorf("reason %q is not a short code", res.Reason)
			}
			if res.Kind == tseprovider.KindCannotSign && c.wantReason != "ft_rejected_content" {
				t.Errorf("cannot-sign is only for sale content")
			}
		})
	}
}

func TestFinish_NeverCannotSignForNetworkAuthOrDeviceFault(t *testing.T) {
	for _, c := range outcomeCases() {
		if c.wantReason == "ft_rejected_content" {
			continue
		}
		if c.wantKind == tseprovider.KindCannotSign {
			t.Errorf("%s maps to cannot-sign", c.name)
		}
	}
}

func TestFinish_WarningsAndHealthSideEffects(t *testing.T) {
	r := newRig()
	r.stub.Next(ftstub.Reply{Status: 401, Body: ftstub.Problem(401, "Unauthorized", "", "")})
	r.p.Finish(sale())
	r.stub.Next(ftstub.Reply{Status: 401, Body: ftstub.Problem(401, "Unauthorized", "", "")})
	h, res := r.p.Status()
	if h.Usable || !contains(h.Warnings, "credential_rejected") || res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_auth" {
		t.Errorf("after 401: %+v %+v", h, res)
	}
	r2 := newRig()
	r2.stub.Next(ftstub.Reply{Status: 400, Body: ftstub.Problem(400, "Bad request", "", "header x-possystem-id")})
	r2.p.Finish(sale())
	if h, _ := r2.p.Status(); !contains(h.Warnings, "config") {
		t.Errorf("after config 400: %+v", h)
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestFailedMode_FlagSetThenZeroReceiptClearsIt(t *testing.T) {
	r := newRig()
	r.stub.SetFailedMode(true)
	_, res := r.p.Finish(sale())
	if res.Reason != "ft_failed_mode" {
		t.Fatalf("res = %+v", res)
	}
	since, ok := r.st.Get(fiskaltrust.FailedModeKey)
	if !ok || since != "2026-12-03T10:00:00Z" {
		t.Fatalf("flag = %q %v", since, ok)
	}
	if h, _ := r.p.Status(); !contains(h.Warnings, "failed_mode") || h.Usable {
		t.Errorf("status must report failed_mode and not usable: %+v", h)
	}
	// a second failure does not move the "since" time
	r.p.Finish(sale())
	if v, _ := r.st.Get(fiskaltrust.FailedModeKey); v != since {
		t.Errorf("since moved to %q", v)
	}

	res = r.p.ZeroReceipt("ZERO-1", fixedNow)
	if res.Kind != tseprovider.KindOK {
		t.Fatalf("zero receipt = %+v", res)
	}
	if _, ok := r.st.Get(fiskaltrust.FailedModeKey); ok {
		t.Error("flag must be cleared on an ok zero receipt")
	}
	// the sale that hit failed mode keeps its original answer (same operation
	// id replays): it stays unsigned for good (ADR-0056). A new sale signs.
	if _, res := r.p.Finish(sale()); res.Reason != "ft_failed_mode" {
		t.Errorf("replay of the failed sale must not turn into a signature: %+v", res)
	}
	next := sale()
	next.SaleID, next.ReceiptRef = "sale-after", "R-after"
	if _, res := r.p.Finish(next); res.Kind != tseprovider.KindOK {
		t.Errorf("a new sale signs again after recovery: %+v", res)
	}
}

func TestZeroReceipt_RequestShape(t *testing.T) {
	r := newRig()
	r.p.ZeroReceipt("ZERO-1", fixedNow)
	q := r.stub.Requests()
	if len(q) != 1 || !strings.HasSuffix(q[0].URL, "/v2/sign") {
		t.Fatalf("requests = %+v", q)
	}
	m := decodeSign(t, q[0])
	if got := u64(t, m["ftReceiptCase"]); got != 0x4445_2000_0000_2000 {
		t.Errorf("ftReceiptCase = %#x", got)
	}
	for _, k := range []string{"cbChargeItems", "cbPayItems"} {
		a, ok := m[k].([]any)
		if !ok || len(a) != 0 {
			t.Errorf("%s = %v, want empty array (not null)", k, m[k])
		}
	}
	if m["cbReceiptReference"] != "ZERO-1" || m["cbReceiptMoment"] != "2026-12-03T10:00:00Z" {
		t.Errorf("ref/moment = %v/%v", m["cbReceiptReference"], m["cbReceiptMoment"])
	}
}

func TestZeroReceipt_FailuresMapLikeSignAndKeepFlag(t *testing.T) {
	r := newRig()
	r.stub.SetFailedMode(true)
	r.p.Finish(sale())
	r.stub.Next(ftstub.Reply{Err: errors.New("reset")})
	if res := r.p.ZeroReceipt("Z", fixedNow); res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_transport" {
		t.Errorf("transport: %+v", res)
	}
	r.stub.Next(ftstub.Reply{Status: 201, Body: ftstub.WithRef(ftstub.DEResponse(0x4445_2000_0000_0002), "Z2")})
	if res := r.p.ZeroReceipt("Z2", fixedNow); res.Reason != "ft_failed_mode" {
		t.Errorf("still failed: %+v", res)
	}
	// an empty/foreign 200 must not recover the till
	for i, body := range [][]byte{[]byte(`{}`), []byte(`null`), ftstub.DEResponse(0x4445_2000_0000_0000) /* ref R-1, not ours */, ftstub.WithoutField(ftstub.WithRef(ftstub.Receipt(0x4445_2000_0000_0000, nil), "Z3"), "ftQueueItemID")} {
		r.stub.Next(ftstub.Reply{Status: 200, Body: body})
		if res := r.p.ZeroReceipt(fmt.Sprintf("Z3-%d", i), fixedNow); res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_evidence_missing" {
			t.Errorf("body %d: %+v", i, res)
		}
	}
	if _, ok := r.st.Get(fiskaltrust.FailedModeKey); !ok {
		t.Error("flag must stay while fiskaltrust is still in failed mode")
	}
}

func TestEcho_MessageNeverNullAndBodyExact(t *testing.T) {
	r := newRig()
	h, res := r.p.Status()
	if res.Kind != tseprovider.KindOK || !h.Usable || !h.Registered {
		t.Fatalf("status = %+v %+v", h, res)
	}
	q := r.stub.Requests()[0]
	if !strings.HasSuffix(q.URL, "/v2/echo") {
		t.Fatalf("url = %s", q.URL)
	}
	var b map[string]any
	if err := json.Unmarshal(q.Body, &b); err != nil {
		t.Fatal(err)
	}
	msg, ok := b["Message"].(string)
	if !ok || msg == "" {
		t.Fatalf("Message must be a non-empty string, body = %s", q.Body)
	}
	if strings.Contains(string(q.Body), "null") {
		t.Errorf("body has null: %s", q.Body)
	}
}

func TestEcho_ConsecutiveChecksGetDistinctOperationIDs(t *testing.T) {
	r := newRig()
	i := 0
	r.p = fiskaltrust.New(fiskaltrust.Config{Environment: fiskaltrust.EnvSandbox, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken),
		Now: func() time.Time { i++; return fixedNow.Add(time.Duration(i) * time.Second) }}, r.stub)
	r.p.Status()
	r.p.Status()
	q := r.stub.Requests()
	if q[0].Header["x-operation-id"] == q[1].Header["x-operation-id"] {
		t.Error("a health check must not replay a cached echo")
	}
}

func TestEcho_MismatchAndErrors(t *testing.T) {
	r := newRig()
	r.stub.Next(ftstub.Reply{Status: 200, Body: []byte(`{"Message":"something else"}`)})
	if _, res := r.p.Status(); res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_echo_mismatch" {
		t.Errorf("mismatch = %+v", res)
	}
	r.stub.Next(ftstub.Reply{Err: errors.New("x")})
	if h, res := r.p.Status(); res.Reason != "ft_transport" || h.Usable {
		t.Errorf("transport = %+v %+v", h, res)
	}
}

func TestNoCredential_NothingSent(t *testing.T) {
	for name, cfg := range map[string]fiskaltrust.Config{
		"no token": {Environment: fiskaltrust.EnvSandbox, CashBoxID: testBox},
		"no box":   {Environment: fiskaltrust.EnvSandbox, AccessToken: fiskaltrust.NewSecret(testToken)},
	} {
		stub := ftstub.New(testBox, testToken)
		p := fiskaltrust.New(cfg, stub)
		if _, res := p.Finish(sale()); res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_no_credential" {
			t.Errorf("%s: %+v", name, res)
		}
		if _, res := p.Status(); res.Reason != "ft_no_credential" {
			t.Errorf("%s status: %+v", name, res)
		}
		if len(stub.Requests()) != 0 {
			t.Errorf("%s: sent %d requests", name, len(stub.Requests()))
		}
	}
}

func TestProductionEnvironment_NotSupportedAndNothingSent(t *testing.T) {
	for _, env := range []string{fiskaltrust.EnvProduction, "staging", ""} {
		stub := ftstub.New(testBox, testToken)
		p := fiskaltrust.New(fiskaltrust.Config{Environment: env, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken)}, stub)
		ev, res := p.Finish(sale())
		want := "ft_no_possystem_id"
		if env != fiskaltrust.EnvProduction {
			want = "ft_bad_environment"
		}
		if res.Kind != tseprovider.KindNotSupported || res.Reason != want || ev != (tseprovider.Evidence{}) {
			t.Errorf("%q finish: %+v %+v", env, ev, res)
		}
		if _, res := p.Status(); res.Kind != tseprovider.KindNotSupported {
			t.Errorf("%q status: %+v", env, res)
		}
		if res := p.ZeroReceipt("Z", fixedNow); res.Kind != tseprovider.KindNotSupported {
			t.Errorf("%q zero: %+v", env, res)
		}
		if len(stub.Requests()) != 0 {
			t.Errorf("%q: sent a request", env)
		}
		if tseprovider.KindNotSupported.SignStatus() != "unreachable" {
			t.Error("NotSupported must sign nothing")
		}
	}
}

func TestToken_NeverInReasonOrLogs_EvenWhenServerEchoesIt(t *testing.T) {
	cases := outcomeCases()
	// hostile server: every error body and transport error carries the token
	hostile := []ftstub.Reply{
		{Status: 401, Body: ftstub.Problem(401, "bad token "+testToken, "", "x-cashbox-accesstoken: "+testToken)},
		{Status: 400, Body: ftstub.Problem(400, "Bad "+testToken, testToken, "cbChargeItems "+testToken)},
		{Status: 500, Body: ftstub.Problem(500, testToken, "", testToken)},
		{Err: errors.New("proxy rejected " + testToken)},
		{Status: 201, Body: []byte(`{"junk":"` + testToken + `"}`)},
		{Status: 200, Body: []byte(`{"Message":"` + testToken + `"}`)},
	}
	for _, c := range cases {
		hostile = append(hostile, c.reply)
	}
	r := newRig()
	var reasons []string
	for _, h := range hostile {
		r.stub.Next(h)
		_, res := r.p.Finish(sale())
		reasons = append(reasons, res.Reason)
		r.stub.Next(h)
		_, res = r.p.Status()
		reasons = append(reasons, res.Reason)
		r.stub.Next(h)
		reasons = append(reasons, r.p.ZeroReceipt("Z", fixedNow).Reason)
	}
	for _, s := range append(reasons, r.log.lines...) {
		if strings.Contains(s, testToken) || strings.Contains(s, "SECRET") {
			t.Fatalf("token leaked: %q", s)
		}
	}
	if len(r.log.lines) == 0 {
		t.Error("spy saw no log lines: the adapter should log reason codes")
	}
	for _, l := range r.log.lines {
		if strings.Contains(l, "{") {
			t.Errorf("log line looks like a body: %q", l)
		}
	}
}

func TestLateSigningFlagNeverSent(t *testing.T) {
	r := newRig()
	r.stub.Next(ftstub.Reply{Err: errors.New("down")})
	r.p.Finish(sale())
	s := sale()
	s.SaleType = "return"
	r.p.Finish(s)
	r.stub.SetFailedMode(true)
	r.p.Finish(sale())
	r.p.ZeroReceipt("Z", fixedNow)
	n := 0
	for _, q := range r.stub.Requests() {
		if !strings.HasSuffix(q.URL, "/sign") {
			continue
		}
		n++
		v := u64(t, decodeSign(t, q)["ftReceiptCase"])
		if v&lateFlag != 0 {
			t.Errorf("late-signing flag sent: %#x", v)
		}
	}
	if n < 3 {
		t.Fatalf("only %d sign requests", n)
	}
}

func TestCapabilities(t *testing.T) {
	c := newRig().p.Capabilities()
	if !c.NeedsInternet || c.CanSignOffline || c.ExplicitPhases || c.ManagedByUs || c.LocalComponent != "" {
		t.Errorf("caps = %+v", c)
	}
	want := []tseprovider.Op{tseprovider.OpFinish, tseprovider.OpStatus, tseprovider.OpRegister}
	if fmt.Sprint(c.Supports) != fmt.Sprint(want) {
		t.Errorf("supports = %v", c.Supports)
	}
}

func TestContractSuiteOverStub(t *testing.T) {
	providertest.Run(t, func() tseprovider.Provider {
		return fiskaltrust.New(fiskaltrust.Config{Environment: fiskaltrust.EnvSandbox, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken),
			Now: func() time.Time { return fixedNow }}, ftstub.New(testBox, testToken))
	}, providertest.Expect{FinishEvidence: ftstub.WantEvidence(1)})
}

func TestStub_RejectsWrongTokenAndMissingHeaders(t *testing.T) {
	s := ftstub.New(testBox, testToken)
	p := fiskaltrust.New(fiskaltrust.Config{Environment: fiskaltrust.EnvSandbox, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret("wrong")}, s)
	if _, res := p.Finish(sale()); res.Reason != "ft_auth" {
		t.Errorf("wrong token: %+v", res)
	}
}

func TestSwaggerPinned(t *testing.T) {
	b, err := os.ReadFile("testdata/possystem-api-v2.swagger.sha256")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(b)); got != fiskaltrust.SwaggerSHA256 || len(got) != 64 {
		t.Errorf("pin file %q != const %q", got, fiskaltrust.SwaggerSHA256)
	}
	if fiskaltrust.SwaggerSHA256 != "bb29ada64ace832c42eea587be838ecb8e970f8c06353c0300fda6b948fc5d15" {
		t.Error("swagger pin changed: re-derive api.go from the new spec first")
	}
}

// Tester addition (ut-docs#7296): an over-bound QR payload is dropped, never
// truncated, and never blocks the signature (the QR is optional evidence).
func TestFinish_OversizeQRDroppedNotTruncated(t *testing.T) {
	r := newRig()
	r.stub.Next(ftstub.Reply{Status: 201, Body: ftstub.DEResponseWith(fiskaltrust.SigTypeKassenSichV, strings.Repeat("Q", fiscalsign.ReceiptQRMaxBytes+1))})
	ev, res := r.p.Finish(sale())
	if res.Kind != tseprovider.KindOK {
		t.Fatalf("res = %+v", res)
	}
	if ev.QRCodeData != "" {
		t.Errorf("over-bound QR kept (len %d); must be dropped, never truncated", len(ev.QRCodeData))
	}
	if ev.Signature == "" {
		t.Error("signature lost with the dropped QR")
	}
}

// Tester addition: a retried recovery receipt with the same ref reuses its
// operation id (idempotent); a different ref gets a different one.
func TestZeroReceipt_SameRefSameOperationID(t *testing.T) {
	r := newRig()
	r.p.ZeroReceipt("ZERO-1", fixedNow)
	r.p.ZeroReceipt("ZERO-1", fixedNow)
	r.p.ZeroReceipt("ZERO-2", fixedNow)
	q := r.stub.Requests()
	if len(q) != 3 {
		t.Fatalf("requests = %d", len(q))
	}
	if q[0].Header["x-operation-id"] != q[1].Header["x-operation-id"] {
		t.Error("same recovery ref must reuse the operation id")
	}
	if q[0].Header["x-operation-id"] == q[2].Header["x-operation-id"] {
		t.Error("different recovery refs share an operation id")
	}
}

func TestCancelNotSupported(t *testing.T) {
	if res := newRig().p.Cancel("sale-1"); res.Kind != tseprovider.KindNotSupported {
		t.Errorf("cancel = %+v", res)
	}
}

type holder struct { // the likely WP3 shape: unexported fields holding our types by value
	cfg fiskaltrust.Config
	p   fiskaltrust.Provider
	req fiskaltrust.Request
	tok fiskaltrust.Secret
}

func TestSecret_NotPrintableByAnyRoute(t *testing.T) {
	cfg := fiskaltrust.Config{Environment: fiskaltrust.EnvSandbox, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken)}
	p := fiskaltrust.New(cfg, ftstub.New(testBox, testToken))
	req := fiskaltrust.Request{Method: "POST", URL: "u", Token: cfg.AccessToken, Header: map[string]string{"x-operation-id": "op"}}
	h := holder{cfg: cfg, p: *p, req: req, tok: cfg.AccessToken}
	vals := map[string]any{
		"cfg": cfg, "&cfg": &cfg, "p": p, "*p": *p, "secret": cfg.AccessToken, "&secret": &cfg.AccessToken,
		"req": req, "&req": &req, "holder": h, "&holder": &h, "slice": []any{cfg, *p, req}, "map": map[string]any{"k": h},
	}
	for name, v := range vals {
		for _, f := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			out := fmt.Sprintf(f, v)
			if strings.Contains(out, testToken) || strings.Contains(out, "SECRET") || strings.Contains(out, fmt.Sprintf("%x", testToken)) {
				t.Errorf("%s %s leaks: %s", name, f, out)
			}
		}
		if j, err := json.Marshal(v); err == nil && (strings.Contains(string(j), testToken) || strings.Contains(string(j), "SECRET")) {
			t.Errorf("%s json leaks: %s", name, j)
		}
	}
	var buf bytes.Buffer
	lg := log.New(&buf, "", 0)
	lg.Println(cfg, *p, req, h)
	lg.Printf("%v %+v", h, &h)
	if strings.Contains(buf.String(), testToken) || strings.Contains(buf.String(), "SECRET") {
		t.Errorf("log leaks: %s", buf.String())
	}
	if cfg.AccessToken.Reveal() != testToken {
		t.Error("Reveal must return the token for the header")
	}
}

func TestBadCredentialValuesRejectedBeforeSending(t *testing.T) {
	for name, cfg := range map[string]fiskaltrust.Config{
		"crlf in box":      {CashBoxID: "cb\r\nX-Evil: 1", AccessToken: fiskaltrust.NewSecret(testToken)},
		"box not uuid":     {CashBoxID: "not-a-uuid", AccessToken: fiskaltrust.NewSecret(testToken)},
		"token has CRLF":   {CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret("a\r\nX-Evil: 1")},
		"token has space":  {CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret("a b")},
		"token too long":   {CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(strings.Repeat("a", 300))},
		"token non-ascii":  {CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret("tok\u00e9")},
		"possystem not id": {CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken), PosSystemID: "x\ny"},
	} {
		cfg.Environment = fiskaltrust.EnvSandbox
		stub := ftstub.New(testBox, testToken)
		p := fiskaltrust.New(cfg, stub)
		if _, res := p.Finish(sale()); res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_bad_credential" {
			t.Errorf("%s finish: %+v", name, res)
		}
		if _, res := p.Status(); res.Reason != "ft_bad_credential" {
			t.Errorf("%s status: %+v", name, res)
		}
		if len(stub.Requests()) != 0 {
			t.Errorf("%s: sent a request", name)
		}
	}
}
