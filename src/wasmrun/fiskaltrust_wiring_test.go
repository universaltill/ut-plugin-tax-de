package wasmrun_test

// WP3 of ut-docs#7296 (epic #7812): the compiled plugin selects the
// fiskaltrust adapter when core's fiscal_credential_get hands back a
// fiskaltrust record, answers fiscal.provider.status.ask, and keeps today's
// fiskaly path byte-identical otherwise. Germany is shadow/test only
// (ADR-0040): nothing here is a compliance claim. All values are
// placeholders; the HTTP layer is the swagger-derived ftstub, never a network.

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust/ftstub"
)

const (
	ftBox   = "11111111-2222-4333-8444-555555555555"
	ftToken = "tok-SECRET-do-not-leak-123"
)

func ftRecord(env string) string {
	return `{"kind":"cloud_account","provider":"fiskaltrust","account_id":"` + ftBox +
		`","access_token":"` + ftToken + `","environment":"` + env + `"}`
}

// ftHost is a host whose http_request is the ftstub; it never has fiskaly
// settings, so a fiskaly call would be an unconfigured failure.
func ftHost(stub *ftstub.Stub, cred string) *stubHost {
	h := &stubHost{settings: map[string]string{}, storage: map[string][]byte{}, credJSON: cred}
	h.respond = func(c httpCall) (int, string, bool) {
		hdr := c.Headers
		r, err := stub.Do(fiskaltrust.Request{
			Method: c.Method, URL: c.URL, Header: hdr,
			Token: fiskaltrust.NewSecret(hdr[fiskaltrust.HeaderAccessToken]), Body: []byte(c.Body()),
		})
		if err != nil {
			return 0, "", false
		}
		return r.Status, string(r.Body), true
	}
	return h
}

// logsAndStorage is everything the guest put where a secret must never go.
func logsAndStorage(h *stubHost) string {
	var sb strings.Builder
	sb.WriteString(strings.Join(h.logs, "\n"))
	for k, v := range h.storage {
		sb.WriteString("\n" + k + "=" + string(v))
	}
	return sb.String()
}

func decodeAnswer(t *testing.T, out string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &m); err != nil {
		t.Fatalf("answer is not JSON: %v\n%q", err, out)
	}
	return m
}

const statusTest = `{"type":"fiscal.provider.status.ask","payload":{"op":"test"}}`
const statusRecover = `{"type":"fiscal.provider.status.ask","payload":{"op":"recover"}}`

// The fiskaly path is byte-identical when the host has no record (-1) or
// refuses (-2): the same stdout, the same HTTP calls as before WP3.
func TestWP3_NoCredentialKeepsFiskalyPathByteIdentical(t *testing.T) {
	wasm := buildWasm(t)
	base, hb := run(t, wasm, configuredHost(scriptedFiskaly(t)), signAskEvent)
	for name, code := range map[string]int32{"nothing_stored_-1": 0, "refused_-2": -2} {
		h := configuredHost(scriptedFiskaly(t))
		h.credCode = code
		out, h := run(t, wasm, h, signAskEvent)
		if out != base {
			t.Errorf("%s: stdout differs from the pre-WP3 answer:\n got %q\nwant %q", name, out, base)
		}
		if len(h.calls) != len(hb.calls) {
			t.Fatalf("%s: %d calls, want %d", name, len(h.calls), len(hb.calls))
		}
		for i := range h.calls {
			if h.calls[i].URL != hb.calls[i].URL || h.calls[i].Body() != hb.calls[i].Body() {
				t.Errorf("%s: call %d differs", name, i)
			}
		}
		for _, c := range h.calls {
			if strings.Contains(c.URL, "fiskaltrust") {
				t.Errorf("%s: fiskaltrust host called", name)
			}
		}
	}
}

// A record for another provider is not fiskaltrust: still the fiskaly path.
func TestWP3_OtherProviderRecordKeepsFiskalyPath(t *testing.T) {
	wasm := buildWasm(t)
	h := configuredHost(scriptedFiskaly(t))
	h.credJSON = `{"kind":"cloud_account","provider":"fiskaly_managed","account_id":"x","access_token":"y","environment":"sandbox"}`
	out, h := run(t, wasm, h, signAskEvent)
	if !strings.Contains(out, `"approved"`) {
		t.Fatalf("fiskaly path not taken: %q", out)
	}
	if !strings.Contains(h.calls[0].URL, "fiskaly.com") {
		t.Errorf("first call %s", h.calls[0].URL)
	}
}

func TestWP3_FiskaltrustSignApprovedAndSecretNeverLeaks(t *testing.T) {
	wasm := buildWasm(t)
	stub := ftstub.New(ftBox, ftToken)
	out, h := run(t, wasm, ftHost(stub, ftRecord("sandbox")), signAskEvent)
	got := decodeAnswer(t, out)
	if got["status"] != "approved" {
		t.Fatalf("status = %v\nout %q\nlogs %v", got["status"], out, h.logs)
	}
	tse, _ := got["tse"].(map[string]any)
	if tse == nil || !strings.Contains(tse["signature"].(string), ftstub.Marker) {
		t.Errorf("evidence not from the fiskaltrust adapter: %v", got["tse"])
	}
	reqs := stub.Requests()
	if len(reqs) != 1 || !strings.HasSuffix(reqs[0].URL, "/sign") || !strings.HasPrefix(reqs[0].URL, fiskaltrust.SandboxBaseURL) {
		t.Fatalf("requests = %+v", reqs)
	}
	if reqs[0].Header[fiskaltrust.HeaderCashBoxID] != ftBox {
		t.Errorf("cashbox header missing")
	}
	var body struct {
		Moment string `json:"cbReceiptMoment"`
		Ref    string `json:"cbReceiptReference"`
	}
	if json.Unmarshal(reqs[0].Body, &body) != nil || body.Moment != "2026-08-19T10:31:02Z" || body.Ref != "sale-abc" {
		t.Errorf("moment/ref not taken from the sale: %+v", body)
	}
	if h.credReads != 1 {
		t.Errorf("fiscal_credential_get called %d times, want once per dispatch", h.credReads)
	}
	for _, leak := range []string{ftToken} {
		if strings.Contains(out, leak) || strings.Contains(logsAndStorage(h), leak) {
			t.Errorf("secret %q leaked into stdout, log_write or storage_set", leak)
		}
	}
	for _, c := range h.calls {
		if strings.Contains(c.URL, "fiskaly.com") {
			t.Errorf("fiskaly host called on the fiskaltrust path: %s", c.URL)
		}
	}
}

// ut-docs#8926: the article lines of the core reach the provider, and lines
// that do not add up never stop the signature.
func TestWP3_FiskaltrustSignSendsTheArticleLines(t *testing.T) {
	wasm := buildWasm(t)
	ask := func(amount string) string {
		return `{"type":"fiscal.sign.ask","payload":{"sale_id":"sale-lines","currency":"EUR","total":960,"tax_inclusive":true,
			"tendered_at":"2026-08-19T10:31:02Z","payments":[{"method":"cash","amount":960}],
			"vat_breakdown":[{"rate_bp":1900,"net":960,"tax":153}],
			"lines":[{"number":"CAP-1","barcode":"","name":"Cappuccino","quantity":2,"unit_price":480,"discount":0,"amount":` + amount + `,"tax":153,"rate_bp":1900}]}}`
	}
	for amount, want := range map[string]string{"960": "Cappuccino", "970": "Sale VAT 19%"} {
		stub := ftstub.New(ftBox, ftToken)
		out, h := run(t, wasm, ftHost(stub, ftRecord("sandbox")), ask(amount))
		if decodeAnswer(t, out)["status"] != "approved" {
			t.Fatalf("%s: %q, logs %v", amount, out, h.logs)
		}
		var body struct {
			Items []struct{ Description string } `json:"cbChargeItems"`
		}
		if err := json.Unmarshal(stub.Requests()[0].Body, &body); err != nil || len(body.Items) != 1 || body.Items[0].Description != want {
			t.Errorf("line amount %s: items %+v (%v), want %q", amount, body.Items, err, want)
		}
		if strings.Contains(strings.Join(h.logs, " "), "Cappuccino") {
			t.Error("an article name is in the log")
		}
	}
}

func TestWP3_FiskaltrustSignFailuresAnswerUnreachable(t *testing.T) {
	wasm := buildWasm(t)
	cases := map[string]func(*stubHost){
		"transport_-3": func(h *stubHost) {
			h.respond = func(httpCall) (int, string, bool) { return 0, "", false }
			h.httpFailCode = -3
		},
		"denied_-2": func(h *stubHost) { h.respond = func(httpCall) (int, string, bool) { return 0, "", false } },
		"http_401":  func(h *stubHost) { h.respond = func(httpCall) (int, string, bool) { return 401, `{}`, true } },
		"http_503":  func(h *stubHost) { h.respond = func(httpCall) (int, string, bool) { return 503, ``, true } },
	}
	for name, mod := range cases {
		h := ftHost(ftstub.New(ftBox, ftToken), ftRecord("sandbox"))
		mod(h)
		out, h := run(t, wasm, h, signAskEvent)
		if got := decodeAnswer(t, out); got["status"] != "unreachable" {
			t.Errorf("%s: status = %v, want unreachable (%q)", name, got["status"], out)
		}
		if strings.Contains(logsAndStorage(h), ftToken) {
			t.Errorf("%s: token leaked", name)
		}
	}
}

// A live account signs at the production address with our production id
// (ut-docs#8921). The stub answers; nothing leaves this test.
func TestFiskaltrustProductionSigns(t *testing.T) {
	wasm := buildWasm(t)
	stub := ftstub.New(ftBox, ftToken)
	out, _ := run(t, wasm, ftHost(stub, ftRecord("production")), signAskEvent)
	if got := decodeAnswer(t, out); got["status"] != "approved" {
		t.Errorf("answer %q", out)
	}
	onlyProduction(t, stub)
}

func onlyProduction(t *testing.T, stub *ftstub.Stub) {
	t.Helper()
	if len(stub.Requests()) == 0 {
		t.Error("no request")
	}
	for _, r := range stub.Requests() {
		if !strings.HasPrefix(r.URL, "https://"+fiskaltrust.ProductionHost+"/") || r.Header[fiskaltrust.HeaderPosSystemID] != fiskaltrust.ProductionPosSystemID {
			t.Errorf("request to %s with the PosSystemId %q", r.URL, r.Header[fiskaltrust.HeaderPosSystemID])
		}
	}
}

// A return that takes back the sale of a voucher would show as a redemption in
// the export: nothing is sent, also when it has no lines.
func TestFiskaltrustNoReturnOfASoldVoucher(t *testing.T) {
	wasm := buildWasm(t)
	for _, env := range []string{"sandbox", "production"} {
		stub := ftstub.New(ftBox, ftToken)
		ev := `{"type":"fiscal.sign.ask","payload":{"sale_id":"r1","sale_type":"return","currency":"EUR","total":1000,"tendered_at":"2026-08-19T10:31:02Z",
	"payments":[{"method":"cash","amount":1000}],"vat_breakdown":[],"voucher_issues":[{"purpose":"multi_purpose","amount":1000}]}}`
		out, _ := run(t, wasm, ftHost(stub, ftRecord(env)), ev)
		if got := decodeAnswer(t, out); got["status"] != "cannot-sign" || len(stub.Requests()) != 0 {
			t.Errorf("%s: %q, %d requests", env, out, len(stub.Requests()))
		}
	}
}

// A tip that the business keeps is in no sandbox export yet, so production
// gets none. A tip to the staff is proven and goes out.
func TestFiskaltrustBusinessTipStaysInTheSandbox(t *testing.T) {
	wasm := buildWasm(t)
	for _, c := range []struct {
		env, recipient, want string
	}{{"production", "business", "cannot-sign"}, {"production", "employee", "approved"}, {"sandbox", "business", "approved"}} {
		stub := ftstub.New(ftBox, ftToken)
		ev := `{"type":"fiscal.sign.ask","payload":{"sale_id":"s1","currency":"EUR","total":1190,"tendered_at":"2026-08-19T10:31:02Z",
	"payments":[{"method":"card","amount":1290,"tip_amount":100,"tip_recipient":"` + c.recipient + `"}],"vat_breakdown":[{"rate_bp":1900,"net":1000,"tax":190}]}}`
		out, _ := run(t, wasm, ftHost(stub, ftRecord(c.env)), ev)
		if got := decodeAnswer(t, out); got["status"] != c.want || (len(stub.Requests()) > 0) != (c.want == "approved") {
			t.Errorf("%+v: %q, %d requests", c, out, len(stub.Requests()))
		}
	}
}

// An unbalanced receipt is refused before anything is sent, as on the fiskaly path.
func TestWP3_FiskaltrustRefusesUnbalancedReceipt(t *testing.T) {
	wasm := buildWasm(t)
	stub := ftstub.New(ftBox, ftToken)
	ev := `{"type":"fiscal.sign.ask","payload":{"sale_id":"s1","currency":"EUR","total":1000,"tendered_at":"2026-08-19T10:31:02Z",
	"payments":[{"method":"card","amount":900}],"vat_breakdown":[{"rate_bp":1900,"net":1000,"tax":0}]}}`
	out, _ := run(t, wasm, ftHost(stub, ftRecord("sandbox")), ev)
	if got := decodeAnswer(t, out); got["status"] != "cannot-sign" {
		t.Errorf("status = %v, want cannot-sign (%q)", got["status"], out)
	}
	if len(stub.Requests()) != 0 {
		t.Errorf("a request was sent for a refused receipt")
	}
}

func TestWP3_StatusTestOK(t *testing.T) {
	wasm := buildWasm(t)
	stub := ftstub.New(ftBox, ftToken)
	out, h := run(t, wasm, ftHost(stub, ftRecord("sandbox")), statusTest)
	got := decodeAnswer(t, out)
	if got["status"] != "ok" {
		t.Fatalf("answer %q", out)
	}
	if got["host"] != "possystem-api-sandbox.fiskaltrust.eu" {
		t.Errorf("host = %v", got["host"])
	}
	if envs, _ := got["environments"].([]any); len(envs) != 2 || envs[0] != "sandbox" || envs[1] != "production" {
		t.Errorf("environments = %v, want both", got["environments"])
	}
	if got["http_status"] != float64(200) {
		t.Errorf("http_status = %v", got["http_status"])
	}
	if fm, _ := got["failed_mode"].(bool); fm {
		t.Errorf("failed_mode true on a healthy box")
	}
	if strings.Contains(out, ftToken) || strings.Contains(logsAndStorage(h), ftToken) {
		t.Errorf("token leaked")
	}
	// Save + Test of a fresh queue: the echo, then the one initial-operation receipt.
	r := stub.Requests()
	if len(r) != 2 || !strings.HasSuffix(r[0].URL, "/echo") || !strings.HasSuffix(r[1].URL, "/sign") {
		t.Fatalf("requests %+v", r)
	}
	if got["queue_state"] != "initial_operation_sent" {
		t.Errorf("queue_state = %v", got["queue_state"])
	}
	if _, ok := h.storage[fiskaltrust.InitSentKey(fiskaltrust.EnvSandbox, ftBox)]; !ok {
		t.Errorf("init_sent not stored: %v", h.storage)
	}
	// a second Test sends only the echo
	before := len(stub.Requests())
	out, _ = run(t, wasm, h, statusTest)
	if n := len(stub.Requests()) - before; n != 1 {
		t.Errorf("second test sent %d requests, want 1 (echo only)", n)
	}
	if got := decodeAnswer(t, out); got["queue_state"] != "initial_operation_sent" {
		t.Errorf("second queue_state = %v", got["queue_state"])
	}
}

// An out-of-service sandbox queue: the sale is signed through the compiled
// plugin after one init + one re-send; a second sale does not init again.
func TestWP3_OutOfServiceQueueInitThenSaleSigned(t *testing.T) {
	wasm := buildWasm(t)
	stub := ftstub.New(ftBox, ftToken)
	stub.SetOutOfService(true)
	out, h := run(t, wasm, ftHost(stub, ftRecord("sandbox")), signAskEvent)
	if got := decodeAnswer(t, out); got["status"] != "approved" {
		t.Fatalf("answer %q", out)
	}
	if n := len(stub.Requests()); n != 3 {
		t.Errorf("requests = %d, want sale+init+sale", n)
	}
	before := len(stub.Requests())
	out, h = run(t, wasm, h, strings.Replace(signAskEvent, "sale-abc", "sale-def", 1))
	if got := decodeAnswer(t, out); got["status"] != "approved" {
		t.Errorf("second answer %q", out)
	}
	if n := len(stub.Requests()) - before; n != 1 {
		t.Errorf("second sale sent %d requests, want 1", n)
	}
	if strings.Contains(out, ftToken) || strings.Contains(logsAndStorage(h), ftToken) {
		t.Errorf("token leaked")
	}
}

// Init that does not heal: the test reports out_of_service, no loop.
func TestWP3_StatusTestOutOfServiceNotHealed(t *testing.T) {
	wasm := buildWasm(t)
	stub := ftstub.New(ftBox, ftToken)
	stub.SetOutOfService(true)
	stub.SetInitDoesNotHeal(true)
	out, _ := run(t, wasm, ftHost(stub, ftRecord("sandbox")), statusTest)
	got := decodeAnswer(t, out)
	if got["status"] != "ok" || got["queue_state"] != "out_of_service" || got["queue_reason"] != "ft_queue_stopped" {
		t.Errorf("answer %q", out)
	}
	if n := len(stub.Requests()); n != 2 {
		t.Errorf("requests = %d, want echo+init", n)
	}
}

func TestWP3_StatusTestSteps(t *testing.T) {
	wasm := buildWasm(t)
	type tc struct {
		name, step string
		httpStatus float64
		setup      func(*stubHost)
	}
	deny := func(h *stubHost) { h.respond = func(httpCall) (int, string, bool) { return 0, "", false } }
	cases := []tc{
		{"no_credential", "no_credential", 0, func(h *stubHost) { h.credJSON, h.credCode = "", 0 }},
		{"not_permitted_credential_refused", "not_permitted", 0, func(h *stubHost) { h.credCode = -2 }},
		{"not_permitted_http_denied", "not_permitted", 0, deny},
		{"transport", "transport", 0, func(h *stubHost) { deny(h); h.httpFailCode = -3 }},
		{"auth", "auth", 401, func(h *stubHost) { h.respond = func(httpCall) (int, string, bool) { return 401, `{}`, true } }},
		{"http_status_5xx", "http_status", 503, func(h *stubHost) { h.respond = func(httpCall) (int, string, bool) { return 503, ``, true } }},
		{"parse_echo_mismatch", "parse", 200, func(h *stubHost) {
			h.respond = func(httpCall) (int, string, bool) { return 200, `{"Message":"other"}`, true }
		}},
		{"parse_not_json", "parse", 200, func(h *stubHost) { h.respond = func(httpCall) (int, string, bool) { return 200, `<html>`, true } }},
	}
	for _, c := range cases {
		h := ftHost(ftstub.New(ftBox, ftToken), ftRecord("sandbox"))
		c.setup(h)
		out, h := run(t, wasm, h, statusTest)
		got := decodeAnswer(t, out)
		if got["status"] != "failed" || got["step"] != c.step {
			t.Errorf("%s: answer %q, want failed/%s", c.name, out, c.step)
		}
		if c.httpStatus != 0 && got["http_status"] != c.httpStatus {
			t.Errorf("%s: http_status = %v, want %v", c.name, got["http_status"], c.httpStatus)
		}
		if envs, _ := got["environments"].([]any); len(envs) != 2 || envs[0] != "sandbox" || envs[1] != "production" {
			t.Errorf("%s: environments = %v", c.name, got["environments"])
		}
		if strings.Contains(out, ftToken) || strings.Contains(logsAndStorage(h), ftToken) {
			t.Errorf("%s: token leaked", c.name)
		}
	}
}

// The status ask with the fiskaly path active (no fiskaltrust record) is a
// plain failure, never a call.
func TestWP3_StatusWithoutFiskaltrustRecordMakesNoHTTPCall(t *testing.T) {
	wasm := buildWasm(t)
	h := configuredHost(scriptedFiskaly(t))
	out, h := run(t, wasm, h, statusTest)
	if got := decodeAnswer(t, out); got["status"] != "failed" || got["step"] != "no_credential" {
		t.Errorf("answer %q", out)
	}
	if len(h.calls) != 0 {
		t.Errorf("%d HTTP calls", len(h.calls))
	}
}

func TestWP3_StatusUnknownOpIsRefused(t *testing.T) {
	wasm := buildWasm(t)
	stub := ftstub.New(ftBox, ftToken)
	out, _ := run(t, wasm, ftHost(stub, ftRecord("sandbox")),
		`{"type":"fiscal.provider.status.ask","payload":{"op":"wipe"}}`)
	if got := decodeAnswer(t, out); got["status"] != "failed" || got["step"] != "parse" {
		t.Errorf("answer %q", out)
	}
	if len(stub.Requests()) != 0 {
		t.Errorf("request sent for an unknown op")
	}
}

// Failed mode: a sign sets the non-secret flag, the test reports it, recover
// sends the zero receipt and clears it, the next test reports it cleared.
func TestWP3_FailedModeThenRecover(t *testing.T) {
	wasm := buildWasm(t)
	stub := ftstub.New(ftBox, ftToken)
	stub.SetFailedMode(true)
	h := ftHost(stub, ftRecord("sandbox"))

	out, h := run(t, wasm, h, signAskEvent)
	if got := decodeAnswer(t, out); got["status"] != "unreachable" {
		t.Fatalf("failed-mode sign = %q, want unreachable", out)
	}
	if _, ok := h.storage[fiskaltrust.FailedModeKey]; !ok {
		t.Fatalf("failed-mode flag not stored; storage %v", h.storage)
	}

	out, h = run(t, wasm, h, statusTest)
	if got := decodeAnswer(t, out); got["status"] != "ok" || got["failed_mode"] != true {
		t.Errorf("test during failed mode = %q, want ok + failed_mode:true", out)
	}

	before := len(stub.Requests())
	out, h = run(t, wasm, h, statusRecover)
	got := decodeAnswer(t, out)
	if got["status"] != "ok" || got["failed_mode"] == true {
		t.Errorf("recover = %q", out)
	}
	reqs := stub.Requests()[before:]
	if len(reqs) != 1 || !strings.HasSuffix(reqs[0].URL, "/sign") {
		t.Fatalf("recover requests %+v", reqs)
	}
	var zero struct {
		Case  uint64 `json:"ftReceiptCase"`
		Items []any  `json:"cbChargeItems"`
	}
	_ = json.Unmarshal(reqs[0].Body, &zero)
	if zero.Case != fiskaltrust.ReceiptCaseZero || len(zero.Items) != 0 {
		t.Errorf("not a zero receipt: %s", reqs[0].Body)
	}
	if v, ok := h.storage[fiskaltrust.FailedModeKey]; ok && len(v) > 0 && string(v) != "cleared" {
		t.Errorf("flag not cleared: %q", v)
	}
	out, h = run(t, wasm, h, statusTest)
	if got := decodeAnswer(t, out); got["failed_mode"] == true {
		t.Errorf("failed_mode still reported after recover: %q", out)
	}
	if strings.Contains(logsAndStorage(h), ftToken) {
		t.Errorf("token leaked")
	}
}

func TestWP3_RecoverFailureKeepsFlagAndNamesStep(t *testing.T) {
	wasm := buildWasm(t)
	h := ftHost(ftstub.New(ftBox, ftToken), ftRecord("sandbox"))
	h.storage[fiskaltrust.FailedModeKey] = []byte("2026-12-03T10:00:00Z")
	h.respond = func(httpCall) (int, string, bool) { return 503, ``, true }
	out, h := run(t, wasm, h, statusRecover)
	got := decodeAnswer(t, out)
	if got["status"] != "failed" || got["step"] != "http_status" || got["failed_mode"] != true {
		t.Errorf("answer %q", out)
	}
	if len(h.storage[fiskaltrust.FailedModeKey]) == 0 {
		t.Errorf("flag cleared by a failed recovery")
	}
}

func TestWP3_ManifestWiring(t *testing.T) {
	b, err := os.ReadFile("../../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		MinPOS      string   `json:"min_pos_version"`
		Permissions []string `json:"permissions"`
		Hooks       []struct {
			Event string `json:"event"`
		} `json:"hooks"`
		ProviderPermissions any `json:"provider_permissions"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	// 0.37.1 is the first core that knows provider_permissions (ut-docs#7838).
	// An older core re-marshals the signed manifest through a struct without
	// the field, so the marketplace signature fails there: it refuses this
	// release and keeps the version it has. ut-cloud refuses the upload when
	// the field is used below this minimum.
	// Since 0.16.6 the minimum is higher: 0.47.0, the till release that
	// charges the takeaway rate of a tax code (coordinator, 2026-12-26).
	// Since 0.20.0 it is 0.47.0, the first core that opens the production host
	// only for a live shop with the switch on (ut-docs#8920).
	// Since 0.22.0 it is 0.48.0, the first core that opens the hosts of the
	// export files (ut-docs#8977).
	if m.MinPOS != "0.48.0" {
		t.Errorf("min_pos_version = %s, want 0.48.0", m.MinPOS)
	}
	hasHook, hasPerm := false, false
	for _, h := range m.Hooks {
		hasHook = hasHook || h.Event == "fiscal.provider.status.ask"
	}
	for _, p := range m.Permissions {
		hasPerm = hasPerm || p == "fiscal:credential"
		// ut-docs#7838: the fiskaltrust grant is provider-scoped only, never a plain permission.
		if strings.Contains(p, "fiskaltrust") {
			t.Errorf("permission %q: fiskaltrust grants belong in provider_permissions only", p)
		}
	}
	if !hasHook || !hasPerm {
		t.Errorf("manifest needs hook fiscal.provider.status.ask (%v) and permission fiscal:credential (%v)", hasHook, hasPerm)
	}
	if m.ProviderPermissions == nil {
		t.Errorf("provider_permissions missing (ut-docs#7838); the exact grant is pinned in fiskaltrust/manifest_grant_test.go")
	}
}

// Tester WP3 sweep: the token must be absent from stdout, log_write and
// storage_set on EVERY new path, including when the cloud echoes the token
// back in an error body (a hostile/buggy server must not make the guest copy it).
func TestWP3_TokenNeverLeaksOnAnyPath(t *testing.T) {
	wasm := buildWasm(t)
	echo := func(status int) func(httpCall) (int, string, bool) {
		return func(c httpCall) (int, string, bool) {
			return status, `{"error":"bad token ` + ftToken + `","echo":"` + c.Headers[fiskaltrust.HeaderAccessToken] + `"}`, true
		}
	}
	unbalanced := `{"type":"fiscal.sign.ask","payload":{"sale_id":"s1","currency":"EUR","total":1000,"tendered_at":"2026-08-19T10:31:02Z",
	"payments":[{"method":"card","amount":900}],"vat_breakdown":[{"rate_bp":1900,"net":1000,"tax":0}]}}`
	cases := []struct {
		name, event, env string
		mod              func(*stubHost)
	}{
		{"sign_ok", signAskEvent, "sandbox", nil},
		{"sign_production", signAskEvent, "production", nil},
		{"sign_unbalanced", unbalanced, "sandbox", nil},
		{"sign_401_echo", signAskEvent, "sandbox", func(h *stubHost) { h.respond = echo(401) }},
		{"sign_500_echo", signAskEvent, "sandbox", func(h *stubHost) { h.respond = echo(500) }},
		{"sign_422_echo", signAskEvent, "sandbox", func(h *stubHost) { h.respond = echo(422) }},
		{"test_ok", statusTest, "sandbox", nil},
		{"test_401_echo", statusTest, "sandbox", func(h *stubHost) { h.respond = echo(401) }},
		{"test_503_echo", statusTest, "sandbox", func(h *stubHost) { h.respond = echo(503) }},
		{"recover_ok", statusRecover, "sandbox", nil},
		{"recover_500_echo", statusRecover, "sandbox", func(h *stubHost) { h.respond = echo(500) }},
		{"unknown_op", `{"type":"fiscal.provider.status.ask","payload":{"op":"` + ftToken + `"}}`, "sandbox", nil},
	}
	for _, c := range cases {
		h := ftHost(ftstub.New(ftBox, ftToken), ftRecord(c.env))
		if c.mod != nil {
			c.mod(h)
		}
		out, h := run(t, wasm, h, c.event)
		if strings.Contains(out, ftToken) || strings.Contains(logsAndStorage(h), ftToken) {
			t.Errorf("%s: token reached stdout/log_write/storage_set\nstdout %q\nlogs+storage %q", c.name, out, logsAndStorage(h))
		}
	}
}

// Negative probe: the leak detector used above does fire when a secret IS
// present in logs or storage (otherwise the sweep above would be vacuous).
func TestWP3_LeakDetectorProbe(t *testing.T) {
	h := &stubHost{storage: map[string][]byte{"k": []byte("x" + ftToken)}}
	if !strings.Contains(logsAndStorage(h), ftToken) {
		t.Fatal("detector misses a token in storage")
	}
	h = &stubHost{logs: []string{"msg " + ftToken}}
	if !strings.Contains(logsAndStorage(h), ftToken) {
		t.Fatal("detector misses a token in logs")
	}
}

// ut-docs#8927: core hands over a closed day and a cash movement; the answer
// says only whether it is recorded.
func TestWP3_FiskaltrustRecordAsk(t *testing.T) {
	const closed = `{"type":"fiscal.record.ask","payload":{"record_id":"z-1","kind":"day_close","at":"2026-12-03T21:00:00Z"}}`
	const cash = `{"type":"fiscal.record.ask","payload":{"record_id":"m-1","kind":"cash_movement","movement":"skim","at":"2026-12-03T12:00:00Z","amount_minor":-5000}}`
	const deposit = `{"type":"fiscal.record.ask","payload":{"record_id":"m-2","kind":"cash_movement","movement":"deposit_refund","at":"2026-12-03T12:00:00Z","amount_minor":-25,"tax_rate_bp":700}}`
	wasm := buildWasm(t)
	for ev, want := range map[string]uint64{closed: 0x4445_2000_0000_2011, cash: 0x4445_2000_0000_0002, deposit: 0x4445_2000_0000_0001} {
		stub := ftstub.New(ftBox, ftToken)
		out, h := run(t, wasm, ftHost(stub, ftRecord("sandbox")), ev)
		if got := decodeAnswer(t, out); got["status"] != "recorded" {
			t.Fatalf("answer %q, logs %v", out, h.logs)
		} else if l, _ := got["receipts"].([]any); len(l) != 1 {
			t.Errorf("no signed receipt handed over: %q", out)
		}
		var body struct {
			Case uint64 `json:"ftReceiptCase"`
		}
		if reqs := stub.Requests(); len(reqs) != 1 || json.Unmarshal(reqs[0].Body, &body) != nil || body.Case != want {
			t.Errorf("requests %+v", reqs)
		}
		if strings.Contains(out+logsAndStorage(h), ftToken) {
			t.Error("token leaked")
		}
	}
	h := ftHost(ftstub.New(ftBox, ftToken), ftRecord("sandbox"))
	h.respond = func(httpCall) (int, string, bool) { return 503, ``, true }
	if out, _ := run(t, wasm, h, closed); decodeAnswer(t, out)["status"] != "unreachable" {
		t.Errorf("an outage answered %q", out)
	}
	for _, ev := range []string{closed, cash} {
		stub := ftstub.New(ftBox, ftToken)
		if out, _ := run(t, wasm, ftHost(stub, ftRecord("production")), ev); decodeAnswer(t, out)["status"] != "recorded" {
			t.Errorf("production answered %q", out)
		}
		onlyProduction(t, stub)
	}
	if out, h := run(t, wasm, ftHost(ftstub.New(ftBox, ftToken), ftRecord("production")), deposit); decodeAnswer(t, out)["status"] == "recorded" || len(h.calls) != 0 {
		t.Errorf("deposit refund in production: %q with %d calls", out, len(h.calls))
	}
	if out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), closed); decodeAnswer(t, out)["status"] != "not-supported" || len(h.calls) != 0 {
		t.Errorf("no fiskaltrust account: %q", out)
	}
}

// Contract 1.31.0 (ut-docs#8977): the plugin says how an export file is
// downloaded and calls nothing itself. The token is in the answer, which the
// till needs, and nowhere else.
func TestFiskaltrustExportAsk(t *testing.T) {
	const ask = `{"type":"fiscal.export.ask","payload":{"export":"closing","from":"2026-12-26T21:00:00Z","to":"2026-12-27T21:00:00Z"}}`
	wasm := buildWasm(t)
	for env, host := range map[string]string{"sandbox": "https://cloudcashbox-sandbox.fiskaltrust.de/", "production": "https://cloudcashbox.fiskaltrust.de/"} {
		out, h := run(t, wasm, ftHost(ftstub.New(ftBox, ftToken), ftRecord(env)), ask)
		got := decodeAnswer(t, out)
		req, _ := got["request"].(map[string]any)
		head, _ := req["headers"].(map[string]any)
		url, _ := req["url"].(string)
		if got["status"] != "ready" || req["method"] != "POST" || !strings.HasPrefix(url, host) || head["cashboxid"] != ftBox || head["accesstoken"] != ftToken {
			t.Errorf("%s: wrong answer (status %v, url %s)", env, got["status"], url)
		}
		if len(h.calls) != 0 || strings.Contains(url+logsAndStorage(h), ftToken) {
			t.Errorf("%s: %d calls, or the token leaked", env, len(h.calls))
		}
	}
	if out, h := run(t, wasm, ftHost(ftstub.New(ftBox, ftToken), ftRecord("sandbox")), strings.Replace(ask, "closing", "other", 1)); decodeAnswer(t, out)["status"] != "not-supported" || len(h.calls) != 0 {
		t.Errorf("unknown export: %q", out)
	}
	if out, _ := run(t, wasm, configuredHost(scriptedFiskaly(t)), ask); decodeAnswer(t, out)["status"] != "not-supported" {
		t.Errorf("no fiskaltrust account: %q", out)
	}
}

// Contract 1.30.0: the till asks for the answer to a cash movement it sent
// before, in production too (ADR-0056 amendment 2, accepted 2026-12-29).
func TestFiskaltrustRecordAsk_CashMovementAgain(t *testing.T) {
	const ev = `{"type":"fiscal.record.ask","payload":{"record_id":"m-1","kind":"cash_movement_ask","movement":"skim","at":"2026-12-03T12:00:00Z","amount_minor":-5000}}`
	wasm := buildWasm(t)
	for reply, want := range map[string]string{
		"": "recorded",
		`{"title":"Error","status":400,"detail":"\" Empty response from Middleware.\""}`: "not-found",
		`{"title":"Error","status":400,"detail":"other"}`:                                "unreachable",
	} {
		stub := ftstub.New(ftBox, ftToken)
		if reply != "" {
			stub.Next(ftstub.Reply{Status: 400, Body: []byte(reply)})
		}
		out, h := run(t, wasm, ftHost(stub, ftRecord("sandbox")), ev)
		if decodeAnswer(t, out)["status"] != want {
			t.Errorf("%s: %q, logs %v", reply, out, h.logs)
		}
		var body struct {
			Case uint64 `json:"ftReceiptCase"`
		}
		if reqs := stub.Requests(); len(reqs) != 1 || json.Unmarshal(reqs[0].Body, &body) != nil || body.Case != 0x4445_2000_8000_0002 {
			t.Errorf("requests %+v", reqs)
		}
	}
	// Production sends the same question: the flag for a stored answer, the same
	// reference, and an operation id that a first sending never had.
	stub := ftstub.New(ftBox, ftToken)
	h := ftHost(stub, ftRecord("production"))
	send := strings.Replace(ev, "cash_movement_ask", "cash_movement", 1)
	for i, e := range []string{send, ev} {
		if out, _ := run(t, wasm, h, e); decodeAnswer(t, out)["status"] != "recorded" {
			t.Errorf("production %d: %q", i, out)
		}
	}
	reqs := stub.Requests()
	if len(reqs) != 2 {
		t.Fatalf("production: %d requests, want 2", len(reqs))
	}
	var sent, asked struct {
		Case uint64 `json:"ftReceiptCase"`
		Ref  string `json:"cbReceiptReference"`
	}
	if json.Unmarshal(reqs[0].Body, &sent) != nil || json.Unmarshal(reqs[1].Body, &asked) != nil ||
		sent.Case != 0x4445_2000_0000_0002 || asked.Case != sent.Case|0x8000_0000 || sent.Ref == "" || asked.Ref != sent.Ref {
		t.Errorf("production: sent %+v, asked %+v", sent, asked)
	}
	if a, b := reqs[0].Header["x-operation-id"], reqs[1].Header["x-operation-id"]; a == "" || a == b {
		t.Errorf("production: operation ids %q and %q", a, b)
	}
}

// Contract 1.29.0: a sale of an outage, and the cancellation of a sale that was
// signed but not stored. Nothing of it goes to production yet (ADR-0056 and
// ADR-0044, amendments of 2026-12-27).
func TestFiskaltrustRecordAsk_EarlierSale(t *testing.T) {
	const signed = `{"sale_id":"s-1","sale_type":"sale","currency":"EUR","total":120,"tendered_at":"2026-12-03T12:00:00Z","payments":[{"method":"cash","amount":120,"tip_amount":0}],"vat_breakdown":[{"rate_bp":1900,"net":120,"tax":19}],"tax_inclusive":true}`
	ask := func(kind string) string {
		return `{"type":"fiscal.record.ask","payload":{"record_id":"s-1","kind":"` + kind + `","at":"2026-12-03T12:05:00Z","sale":` + signed + `}}`
	}
	wasm := buildWasm(t)
	stub := ftstub.New(ftBox, ftToken)
	for _, c := range []struct {
		event, want string
		receipt     uint64
	}{
		{ask("late_sale"), "recorded", 0x4445_2000_0001_0001},
		{ask("late_sale"), "recorded", 0x4445_2000_0001_0001},
		{`{"type":"fiscal.sign.ask","payload":` + signed + `}`, "unreachable", 0x4445_2000_0000_0001}, // the id is taken
		{ask("sale_cancel"), "recorded", 0x4445_2000_0004_0001},
	} {
		out, h := run(t, wasm, ftHost(stub, ftRecord("sandbox")), c.event)
		if got := decodeAnswer(t, out); got["status"] != c.want {
			t.Errorf("%s: %q, logs %v", c.event[:60], out, h.logs)
		}
		var body struct {
			Case uint64 `json:"ftReceiptCase"`
		}
		reqs := stub.Requests()
		if len(reqs) == 0 || json.Unmarshal(reqs[len(reqs)-1].Body, &body) != nil || body.Case != c.receipt {
			t.Errorf("case %x, want %x", body.Case, c.receipt)
		}
	}
	stub = ftstub.New(ftBox, ftToken)
	run(t, wasm, ftHost(stub, ftRecord("sandbox")), `{"type":"fiscal.sign.ask","payload":`+signed+`}`)
	if out, _ := run(t, wasm, ftHost(stub, ftRecord("sandbox")), ask("late_sale")); decodeAnswer(t, out)["status"] != "already-known" {
		t.Errorf("a sale that did arrive: %q", out)
	}
	for _, kind := range []string{"late_sale", "sale_cancel"} {
		out, h := run(t, wasm, ftHost(ftstub.New(ftBox, ftToken), ftRecord("production")), ask(kind))
		if decodeAnswer(t, out)["status"] != "not-supported" || len(h.calls) != 0 {
			t.Errorf("%s in production: %q, %d calls", kind, out, len(h.calls))
		}
	}
}

// Op start (contract 1.23.0): one start receipt for a queue that never ran,
// none for one that runs. In production only op start sends it.
func TestStatusAsk_Start(t *testing.T) {
	wasm := buildWasm(t)
	ask := strings.Replace(statusTest, `"test"`, `"start"`, 1)
	starts := func(s *ftstub.Stub) (n int) {
		for _, r := range s.Requests() {
			if strings.Contains(string(r.Body), strconv.FormatUint(fiskaltrust.ReceiptCaseInitialOperation, 10)) {
				n++
			}
		}
		return n
	}
	for _, stopped := range []bool{true, false} {
		stub := ftstub.New(ftBox, ftToken)
		stub.SetOutOfService(stopped)
		out, h := run(t, wasm, ftHost(stub, ftRecord("sandbox")), ask)
		want := 0
		if stopped {
			want = 1
		}
		if got := decodeAnswer(t, out); got["status"] != "ok" || starts(stub) != want {
			t.Errorf("stopped=%v: %q, %d start receipts, want %d", stopped, out, starts(stub), want)
		}
		if strings.Contains(out+logsAndStorage(h), ftToken) {
			t.Error("token leaked")
		}
	}
	for event, want := range map[string]int{ask: 1, statusTest: 0, statusRecover: 0, signAskEvent: 0} {
		stub := ftstub.New(ftBox, ftToken)
		stub.SetOutOfService(true)
		if out, _ := run(t, wasm, ftHost(stub, ftRecord("production")), event); starts(stub) != want {
			t.Errorf("production, %s: %q, %d start receipts, want %d", event, out, starts(stub), want)
		}
		onlyProduction(t, stub)
	}
}

// Contract 1.32.0 (ut-docs#9086): orders and cleared baskets, and the order
// that a sale pays. Production answers "not-supported" and calls nobody.
func TestFiskaltrustRecordAsk_OrdersAndClearedBaskets(t *testing.T) {
	const ev = `{"type":"fiscal.record.ask","payload":{"record_id":"o-2","kind":"KIND","at":"2026-12-03T12:00:00Z","order_id":"hold-1","previous_record_id":"o-1","currency":"EUR","tax_inclusive":true,"started_at":"2026-12-03T11:58:00Z","lines":[{"name":"Tea","quantity":-1,"unit_price":120,"amount":-120,"rate_bp":1900,"unit":"each"}]}}`
	wasm := buildWasm(t)
	for kind, want := range map[string]uint64{"order": 0x4445_2000_0000_3004, "order_ask": 0x4445_2000_8000_3004, "sale_abort": 0x4445_2040_0000_3004, "sale_abort_ask": 0x4445_2040_8000_3004} {
		stub := ftstub.New(ftBox, ftToken)
		out, h := run(t, wasm, ftHost(stub, ftRecord("sandbox")), strings.Replace(ev, "KIND", kind, 1))
		if got := decodeAnswer(t, out); got["status"] != "recorded" || got["receipts"] == nil {
			t.Fatalf("%s: %q, logs %v", kind, out, h.logs)
		}
		var body struct {
			Case  uint64 `json:"ftReceiptCase"`
			Prev  string `json:"cbPreviousReceiptReference"`
			Lines []struct {
				Amount json.Number
				Moment string
			} `json:"cbChargeItems"`
		}
		if reqs := stub.Requests(); len(reqs) != 1 || json.Unmarshal(reqs[0].Body, &body) != nil || body.Case != want || body.Prev != "o-1" ||
			len(body.Lines) != 1 || body.Lines[0].Amount != "-1.20" || body.Lines[0].Moment != "2026-12-03T11:58:00Z" {
			t.Errorf("%s: %+v", kind, body)
		}
		if out, h := run(t, wasm, ftHost(ftstub.New(ftBox, ftToken), ftRecord("production")), strings.Replace(ev, "KIND", kind, 1)); decodeAnswer(t, out)["status"] != "not-supported" || len(h.calls) != 0 {
			t.Errorf("%s in production: %q, %d calls", kind, out, len(h.calls))
		}
	}
	if out, h := run(t, wasm, ftHost(ftstub.New(ftBox, ftToken), ftRecord("sandbox")), strings.NewReplacer("KIND", "order", `"name":"Tea",`, "").Replace(ev)); decodeAnswer(t, out)["status"] != "not-supported" || len(h.calls) != 0 {
		t.Errorf("a line without a name: %q", out)
	}
	stub := ftstub.New(ftBox, ftToken)
	run(t, wasm, ftHost(stub, ftRecord("sandbox")), `{"type":"fiscal.sign.ask","payload":{"sale_id":"s-1","order_record_id":"o-1","sale_type":"sale","currency":"EUR","total":120,"tendered_at":"2026-12-03T12:00:00Z","payments":[{"method":"cash","amount":120,"tip_amount":0}],"vat_breakdown":[{"rate_bp":1900,"net":120,"tax":19}],"tax_inclusive":true}}`)
	if reqs := stub.Requests(); len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), `"cbPreviousReceiptReference":"o-1"`) {
		t.Errorf("the sale does not name its order")
	}
}
