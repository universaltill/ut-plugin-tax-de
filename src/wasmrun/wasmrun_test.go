// Package wasmrun_test runs the REAL compiled plugin (bin/plugin.wasm)
// through a real wazero runtime — the same engine `universal-till` uses
// (internal/plugins/wasm_runtime.go) — with a minimal stand-in for the
// host functions the till provides.
//
// Why this exists (ut-docs#818): `src/main.go` is `GOOS=wasip1`-only, so
// nothing in it can be unit-tested on the host. Before this, the only
// evidence that this plugin answers an event correctly was a `go build`
// plus an *ad-hoc, uncommitted* wazero run of `tax.rate.ask` (README's
// status table records that run; the harness itself was never kept).
// README's own "next steps" #5 asks for exactly this. So this is the first
// committed proof that the compiled artefact — not the source — dispatches
// `fiscal.sign.ask` and emits the JSON the contract requires.
//
// `tax.rate.ask` itself only got its OWN committed case here later
// (ut-docs#1013 review finding): the ad-hoc run mentioned above was never
// turned into a kept test at the time #818 landed, so for a while this
// package proved `fiscal.sign.ask` alone. `TestTaxRateAsk_*` below closes
// that gap the same way.
//
// WHAT THIS PROVES: the wasm module dispatches on event type, reads its
// settings through the host ABI, issues the fiskaly HTTP calls in the right
// order with the right bodies, parses a real-shaped response, and writes
// exactly the stdout JSON `fiscal-sign-ask.md` v1.1.0 specifies — including
// the failure paths.
//
// WHAT THIS DOES NOT PROVE: the HTTP layer here is a stub, not fiskaly.
// The live fiskaly contract was verified separately on 2026-08-18 (see
// README's status table); deliberately not re-hit here, because a test that
// needs live credentials and a network is a flaky test, and the canned
// bodies below are taken from that verified real response shape. It is also
// not `universal-till`'s real host-function implementations nor a real
// installed-plugin flow through the till UI.
package wasmrun_test

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	"github.com/universaltill/ut-plugin-tax-de/src/auditkey"
)

// Host ABI (docs repo reference/plugin-host-functions.md, mirrored by every
// sibling plugin): data calls return the FULL length of the value — the
// guest retries with a bigger buffer if that exceeds its cap. Negative
// returns are host errors.
const (
	hostErrNotFound = -1
	hostErrDenied   = -2
)

// httpCall is one request the guest made, captured for assertions.
type httpCall struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	BodyB64 string            `json:"body_b64"`
}

// Body decodes the request body. The host ABI carries bodies base64-encoded
// in BOTH directions (`body_b64`), so a stub that used a plain `body` field
// would silently hand the guest an empty body and every assertion below
// would be meaningless.
func (c httpCall) Body() string {
	b, err := base64.StdEncoding.DecodeString(c.BodyB64)
	if err != nil {
		return ""
	}
	return string(b)
}

// stubHost is the fake till: settings, storage, and a scripted HTTP layer.
type stubHost struct {
	mu       sync.Mutex
	settings map[string]string
	storage  map[string][]byte
	logs     []string
	calls    []httpCall
	// respond returns (status, body) for a given request. Nil means a
	// transport failure (the host function returns an error code).
	respond func(c httpCall) (int, string, bool)
	// httpFailCode is what http_request returns when respond says !ok
	// (0 = -2 denied, the historical default of this stub).
	httpFailCode int32
	// credJSON is what fiscal_credential_get hands back (WP3, ut-docs#7296).
	// credCode, when non-zero, is returned instead (-1 nothing stored, -2
	// refused). Both unset = -1, the answer for a shop on today's fiskaly path.
	credJSON string
	credCode int32
	// credReads counts fiscal_credential_get calls.
	credReads int
}

func writeOut(mem api.Memory, dstPtr, dstCap uint32, val []byte) int32 {
	if uint32(len(val)) <= dstCap {
		mem.Write(dstPtr, val)
	}
	return int32(len(val)) // full length either way, per the ABI
}

func readStr(mem api.Memory, ptr, n uint32) string {
	b, _ := mem.Read(ptr, n)
	return string(b)
}

func (h *stubHost) register(ctx context.Context, r wazero.Runtime) error {
	_, err := r.NewHostModuleBuilder("ut").
		NewFunctionBuilder().WithFunc(func(ctx context.Context, m api.Module, ptr, n uint32) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.logs = append(h.logs, readStr(m.Memory(), ptr, n))
	}).Export("log_write").
		NewFunctionBuilder().WithFunc(func(ctx context.Context, m api.Module, kPtr, kLen, dstPtr, dstCap uint32) int32 {
		h.mu.Lock()
		defer h.mu.Unlock()
		v, ok := h.settings[readStr(m.Memory(), kPtr, kLen)]
		if !ok {
			return hostErrNotFound
		}
		return writeOut(m.Memory(), dstPtr, dstCap, []byte(v))
	}).Export("settings_get").
		NewFunctionBuilder().WithFunc(func(ctx context.Context, m api.Module, kPtr, kLen, dstPtr, dstCap uint32) int32 {
		h.mu.Lock()
		defer h.mu.Unlock()
		v, ok := h.storage[readStr(m.Memory(), kPtr, kLen)]
		if !ok {
			return hostErrNotFound
		}
		return writeOut(m.Memory(), dstPtr, dstCap, v)
	}).Export("storage_get").
		NewFunctionBuilder().WithFunc(func(ctx context.Context, m api.Module, kPtr, kLen, vPtr, vLen uint32) int32 {
		h.mu.Lock()
		defer h.mu.Unlock()
		k := readStr(m.Memory(), kPtr, kLen)
		b, _ := m.Memory().Read(vPtr, vLen)
		cp := make([]byte, len(b))
		copy(cp, b)
		if vLen == 0 {
			return -3 // the real host stores a zero-length value as NULL into a NOT NULL column
		}
		h.storage[k] = cp
		return 0
	}).Export("storage_set").
		NewFunctionBuilder().WithFunc(func(ctx context.Context, m api.Module, rPtr, rLen, dstPtr, dstCap uint32) int32 {
		h.mu.Lock()
		defer h.mu.Unlock()
		var req httpCall
		if err := json.Unmarshal([]byte(readStr(m.Memory(), rPtr, rLen)), &req); err != nil {
			return -4 // invalid
		}
		h.calls = append(h.calls, req)
		status, body, ok := h.respond(req)
		if !ok {
			if h.httpFailCode != 0 {
				return h.httpFailCode
			}
			return hostErrDenied
		}
		// Response envelope the guest expects: status + body.
		out, _ := json.Marshal(map[string]any{
			"status":   status,
			"body_b64": base64.StdEncoding.EncodeToString([]byte(body)),
		})
		return writeOut(m.Memory(), dstPtr, dstCap, out)
	}).Export("http_request").
		NewFunctionBuilder().WithFunc(func(ctx context.Context, m api.Module, dstPtr, dstCap uint32) int32 {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.credReads++
		if h.credCode != 0 {
			return h.credCode
		}
		if h.credJSON == "" {
			return hostErrNotFound
		}
		return writeOut(m.Memory(), dstPtr, dstCap, []byte(h.credJSON))
	}).Export("fiscal_credential_get").
		Instantiate(ctx)
	return err
}

var _ = binary.LittleEndian // keep the import honest if the ABI grows

// buildWasm compiles the CURRENT source to wasm, so this test can never
// pass against a stale committed artefact.
func buildWasm(t *testing.T) []byte {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	// Register the guest sources as inputs of THIS test, so `go test`'s
	// result cache invalidates when they change.
	//
	// This is load-bearing, not defensive: the wasm is built by a
	// subprocess, and the go command's cache only tracks files the test
	// process itself opens. Without these reads the harness cached a PASS
	// across an edit that deleted the fiscal.sign.ask dispatch entirely —
	// caught by deliberately mutating main.go and watching this suite
	// wrongly stay green (2026-08-19). A test that cannot notice the code
	// changing is not a test.
	// Walk, don't ReadDir: the first version of this only covered
	// src/*.go, so a mutation to src/fiscalsign or src/fiskalyparse — where
	// the balance check and the evidence parsing actually live — was still
	// cached as a PASS. Caught by the second-round review.
	srcDir := filepath.Join(root, "src")
	err = filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		_, readErr := os.ReadFile(path)
		return readErr
	})
	if err != nil {
		t.Fatalf("registering guest sources as cache inputs: %v", err)
	}

	out := filepath.Join(t.TempDir(), "plugin.wasm")
	cmd := exec.Command("go", "build", "-o", out, "./src")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building wasm: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read wasm: %v", err)
	}
	return b
}

// run executes the compiled plugin with event JSON on stdin and returns
// stdout plus the host stub (for asserting what it did).
func run(t *testing.T, wasm []byte, h *stubHost, event string) (string, *stubHost) {
	t.Helper()
	ctx := context.Background()
	r := wazero.NewRuntime(ctx)
	defer r.Close(ctx)

	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		t.Fatalf("wasi: %v", err)
	}
	if err := h.register(ctx, r); err != nil {
		t.Fatalf("host module: %v", err)
	}

	var stdout, stderr strings.Builder
	cfg := wazero.NewModuleConfig().
		WithStdin(strings.NewReader(event)).
		WithStdout(&stdout).
		WithStderr(&stderr).
		WithStartFunctions("_start")

	// The guest calls os.Exit(0); wazero surfaces that as a sys.ExitError
	// with code 0, which is a normal, successful finish for this plugin.
	if _, err := r.InstantiateWithConfig(ctx, wasm, cfg); err != nil {
		if !strings.Contains(err.Error(), "exit_code(0)") {
			t.Fatalf("run: %v\nstderr: %s", err, stderr.String())
		}
	}
	return stdout.String(), h
}

func configuredHost(respond func(httpCall) (int, string, bool)) *stubHost {
	return &stubHost{
		settings: map[string]string{
			"fiskaly_api_key":    "test-key",
			"fiskaly_api_secret": "test-secret",
			"fiskaly_tss_id":     "tss-123",
			"fiskaly_client_id":  "client-456",
		},
		storage: map[string][]byte{},
		respond: respond,
	}
}

// A real-shaped fiskaly FINISHED response. Field paths match what the
// 2026-08-18 live-sandbox verification actually found (top-level
// `signature.value`, `log.timestamp`) — the shape an earlier version of
// this plugin got WRONG, which is precisely why asserting it here matters.
const finishedResponse = `{
  "number": 4711,
  "state": "FINISHED",
  "tss_serial_number": "TSS-SERIAL-9d5e",
  "time_start": 1755253860,
  "signature": {"value": "MEQCIFakeSignature==", "counter": 12345, "algorithm": "ecdsa-plain-SHA256"},
  "log": {"timestamp": 1755253862, "timestamp_format": "unixTime"},
  "qr_code_data": "V0;UT-TEST-client;Kassenbeleg-V1;Beleg^13.68_0.00_0.00_0.00_0.00^13.68:Unbar;4711;12345;2025-08-15T10:31:00.000Z;2025-08-15T10:31:02.000Z;ecdsa-plain-SHA256;unixTime;MEQCIFakeSignature==;BPubKey="
}`

// finishedResponseNoQR is finishedResponse without fiskaly's qr_code_data.
const finishedResponseNoQR = `{
  "number": 4711,
  "state": "FINISHED",
  "tss_serial_number": "TSS-SERIAL-9d5e",
  "time_start": 1755253860,
  "signature": {"value": "MEQCIFakeSignature==", "counter": 12345, "algorithm": "ecdsa-plain-SHA256"},
  "log": {"timestamp": 1755253862, "timestamp_format": "unixTime"}
}`

func scriptedFiskaly(t *testing.T) func(httpCall) (int, string, bool) {
	t.Helper()
	return func(c httpCall) (int, string, bool) {
		switch {
		case strings.Contains(c.URL, "/auth"):
			return 200, `{"access_token":"tok-abc"}`, true
		case strings.Contains(c.URL, "tx_revision=1"):
			return 200, `{"state":"ACTIVE"}`, true
		case strings.Contains(c.URL, "tx_revision=2"):
			return 200, finishedResponse, true
		}
		t.Errorf("unexpected request: %s %s", c.Method, c.URL)
		return 500, "", true
	}
}

const signAskEvent = `{
  "type": "fiscal.sign.ask",
  "payload": {
    "sale_id": "sale-abc",
    "currency": "EUR",
    "total": 1368,
    "tendered_at": "2026-08-19T10:31:02Z",
    "payments": [{"method": "card", "amount": 1368}],
    "vat_breakdown": [{"rate_bp": 1900, "net": 700, "tax": 133}, {"rate_bp": 700, "net": 500, "tax": 35}]
  }
}`

// THE test this card exists for: core sees a fiscal signer only because the
// compiled plugin answers this event.
func TestFiscalSignAsk_ApprovedCarriesEvidence(t *testing.T) {
	wasm := buildWasm(t)
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), signAskEvent)

	var got struct {
		Status string `json:"status"`
		TSE    *struct {
			Signature string `json:"signature"`
			LogTime   string `json:"log_time"`
		} `json:"tse"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("stdout is not the JSON core expects: %v\nstdout: %q\nlogs: %v", err, out, h.logs)
	}
	if got.Status != "approved" {
		t.Fatalf("status = %q, want approved (logs: %v)", got.Status, h.logs)
	}
	if got.TSE == nil || got.TSE.Signature != "MEQCIFakeSignature==" {
		t.Fatalf("evidence signature not carried through: %+v", got.TSE)
	}
	if got.TSE.LogTime == "" {
		t.Error("log_time missing — the §6 receipt needs it and the response shape provides it")
	}

	// The signing lifecycle actually happened, in order.
	if len(h.calls) != 3 {
		t.Fatalf("want auth + start + finish = 3 calls, got %d: %+v", len(h.calls), h.calls)
	}
	if !strings.Contains(h.calls[1].URL, "tx_revision=1") || !strings.Contains(h.calls[2].URL, "tx_revision=2") {
		t.Errorf("revision order wrong: %s then %s", h.calls[1].URL, h.calls[2].URL)
	}

	// The signed body carries the right money. This is the compliance-
	// bearing assertion: gross per VAT bucket (net+tax) and tip included
	// in the payment total.
	body := h.calls[2].Body()
	for _, want := range []string{`"amount":"8.33"`, `"amount":"5.35"`, `"amount":"13.68"`, `"vat_rate":"NORMAL"`, `"vat_rate":"REDUCED_1"`, `"payment_type":"NON_CASH"`} {
		if !strings.Contains(strings.ReplaceAll(body, " ", ""), strings.ReplaceAll(want, " ", "")) {
			t.Errorf("finish body missing %s\nbody: %s", want, body)
		}
	}
}

// ut-docs#1404: a "return" dispatch must sign distinguishably from a
// "sale" dispatch of the same absolute amount — a signInput.SaleType field
// already existed and signTransaction already branched fiskaly's
// receipt_type on it (RECEIPT vs RECEIPT_0104), but nothing ever populated
// it from the request, so the branch was permanently dead: every dispatch
// signed as RECEIPT regardless of what core sent. This runs the compiled
// plugin twice against otherwise-identical payloads (same money, same VAT
// breakdown, same payment) differing only in sale_type, and asserts the
// two signed request bodies actually differ on receipt_type.
func TestFiscalSignAsk_ReturnSignsWithDistinctReceiptType(t *testing.T) {
	wasm := buildWasm(t)

	saleBody := ""
	{
		h := configuredHost(func(c httpCall) (int, string, bool) {
			if strings.Contains(c.URL, "tx_revision=2") {
				saleBody = c.Body()
			}
			return scriptedFiskaly(t)(c)
		})
		out, h := run(t, wasm, h, signAskEvent)
		if s := statusOf(t, out, h); s != "approved" {
			t.Fatalf("sale dispatch: status = %q, want approved", s)
		}
	}

	returnEvent := strings.Replace(signAskEvent, `"sale_id": "sale-abc",`, `"sale_id": "return-abc", "sale_type": "return",`, 1)
	returnBody := ""
	{
		h := configuredHost(func(c httpCall) (int, string, bool) {
			if strings.Contains(c.URL, "tx_revision=2") {
				returnBody = c.Body()
			}
			return scriptedFiskaly(t)(c)
		})
		out, h := run(t, wasm, h, returnEvent)
		if s := statusOf(t, out, h); s != "approved" {
			t.Fatalf("return dispatch: status = %q, want approved", s)
		}
	}

	if saleBody == "" || returnBody == "" {
		t.Fatalf("did not capture both finish bodies: sale=%q return=%q", saleBody, returnBody)
	}
	if !strings.Contains(saleBody, `"receipt_type":"RECEIPT"`) {
		t.Errorf("sale dispatch: finish body missing receipt_type RECEIPT: %s", saleBody)
	}
	if strings.Contains(saleBody, "RECEIPT_0104") {
		t.Errorf("sale dispatch must not use the return receipt type: %s", saleBody)
	}
	if !strings.Contains(returnBody, `"receipt_type":"RECEIPT_0104"`) {
		t.Errorf("return dispatch: finish body missing receipt_type RECEIPT_0104 — sale_type was not threaded through (the ut-docs#1404 gap): %s", returnBody)
	}
	// Same money, same VAT/payment amounts either side — the only
	// difference this test's two payloads carry is sale_type, so every
	// amount in both signed bodies must be identical.
	for _, want := range []string{`"amount":"8.33"`, `"amount":"5.35"`, `"amount":"13.68"`} {
		if !strings.Contains(saleBody, want) || !strings.Contains(returnBody, want) {
			t.Errorf("both bodies must carry the same amounts (only receipt_type should differ): sale=%s return=%s", saleBody, returnBody)
		}
	}
}

// Failure must be declared, never silently approved — core's whole
// proceed-and-declare surface hangs off this answer.
func TestFiscalSignAsk_UnreachableOnFiskalyFailure(t *testing.T) {
	wasm := buildWasm(t)
	h := configuredHost(func(c httpCall) (int, string, bool) {
		if strings.Contains(c.URL, "/auth") {
			return 200, `{"access_token":"tok"}`, true
		}
		return 503, `{"error":"service unavailable"}`, true
	})
	out, h := run(t, wasm, h, signAskEvent)
	if s := statusOf(t, out, h); s != "unreachable" {
		t.Errorf("status = %q, want unreachable", s)
	}
}

func TestFiscalSignAsk_UnreachableWhenNotConfigured(t *testing.T) {
	wasm := buildWasm(t)
	h := &stubHost{
		settings: map[string]string{"fiskaly_api_key": "", "fiskaly_api_secret": ""},
		storage:  map[string][]byte{},
		respond: func(c httpCall) (int, string, bool) {
			t.Errorf("must not call fiskaly when unconfigured: %s", c.URL)
			return 500, "", true
		},
	}
	out, h := run(t, wasm, h, signAskEvent)
	// Deliberately NOT "not-this-terminal": that means "no opinion" and
	// would let the sale through with no marker at all.
	if s := statusOf(t, out, h); s != "unreachable" {
		t.Errorf("status = %q, want unreachable for an unconfigured signer", s)
	}
	if len(h.calls) != 0 {
		t.Errorf("made %d HTTP calls while unconfigured", len(h.calls))
	}
}

// Fail closed on a malformed request: never sign a guess.
func TestFiscalSignAsk_UnreachableOnMalformedPayload(t *testing.T) {
	wasm := buildWasm(t)
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)),
		`{"type":"fiscal.sign.ask","payload":{"total":100}}`) // no sale_id
	if s := statusOf(t, out, h); s != "unreachable" {
		t.Errorf("status = %q, want unreachable", s)
	}
	if len(h.calls) != 0 {
		t.Errorf("attempted to sign a request with no sale_id (%d calls)", len(h.calls))
	}
}

// Regression guard for the whole point of ut-docs#818: if this hook stops
// being dispatched, core silently sees zero fiscal signers again.
func TestUnrelatedEventProducesNoSignAnswer(t *testing.T) {
	wasm := buildWasm(t)
	out, _ := run(t, wasm, configuredHost(scriptedFiskaly(t)),
		`{"type":"some.other.event","payload":{}}`)
	if strings.Contains(out, "approved") || strings.Contains(out, "unreachable") {
		t.Errorf("answered a fiscal.sign.ask response to an unrelated event: %q", out)
	}
}

func statusOf(t *testing.T, out string, h *stubHost) string {
	t.Helper()
	var got struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("stdout not JSON: %v\nstdout: %q\nlogs: %v", err, out, h.logs)
	}
	return got.Status
}

// A receipt that cannot be made to balance (here the payments fall short of
// total + tip) must never reach fiskaly: the
// plugin answers cannot-sign (contract 1.3.0), not unreachable — it is not
// an outage, and core words the two differently (ut-docs#833).
func TestFiscalSignAsk_RefusesToSignAnUnbalancedReceipt(t *testing.T) {
	wasm := buildWasm(t)
	const unbalanced = `{
	  "type": "fiscal.sign.ask",
	  "payload": {
	    "sale_id": "sale-bad",
	    "currency": "EUR",
	    "total": 1190,
	    "tax_inclusive": true,
	    "payments": [{"method": "card", "amount": 1000, "tip_amount": 100}],
	    "vat_breakdown": [{"rate_bp": 1900, "net": 1190, "tax": 190}]
	  }
	}`
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), unbalanced)
	if s := statusOf(t, out, h); s != "cannot-sign" {
		t.Errorf("status = %q, want cannot-sign for an unbalanced receipt", s)
	}
	if len(h.calls) != 0 {
		t.Errorf("contacted fiskaly %d times for a receipt it should have refused outright", len(h.calls))
	}
}

// Contract 1.11.0 (ut-docs#2571, #2976): a payment's amount always includes
// its tip. A tipped leg whose amount equals the total (the pre-1.11.0
// reader-reported shape) breaks Σamount == total + Σtip, so the compiled
// plugin answers cannot-sign without contacting fiskaly instead of guessing
// the tip sits on top.
func TestFiscalSignAsk_TipOutsideAmountIsCannotSign(t *testing.T) {
	wasm := buildWasm(t)
	const tipOnTop = `{
	  "type": "fiscal.sign.ask",
	  "payload": {
	    "sale_id": "sale-tip-on-top",
	    "currency": "EUR",
	    "total": 1290,
	    "tax_inclusive": true,
	    "payments": [{"method": "card", "amount": 1290, "tip_amount": 110, "tip_recipient": "employee"}],
	    "vat_breakdown": [{"rate_bp": 1900, "net": 1290, "tax": 206}]
	  }
	}`
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), tipOnTop)
	if s := statusOf(t, out, h); s != "cannot-sign" {
		t.Errorf("status = %q, want cannot-sign for a tip outside amount", s)
	}
	if len(h.calls) != 0 {
		t.Errorf("contacted fiskaly %d times for a receipt it should have refused outright", len(h.calls))
	}
}

// ut-docs#833, the card's own example: a €12.90 bill paid €14.00 on the
// card, €1.10 tip to the employee. It now SIGNS: the tip is TrinkgeldAN —
// not the business's turnover — so it sits in the 0%/NULL bucket and the
// Beleg's halves agree (12.90 + 1.10 = 14.00).
func TestFiscalSignAsk_EmployeeTipSignsInNullBucket(t *testing.T) {
	wasm := buildWasm(t)
	const tipped = `{
	  "type": "fiscal.sign.ask",
	  "payload": {
	    "sale_id": "sale-tip",
	    "currency": "EUR",
	    "total": 1290,
	    "tax_inclusive": true,
	    "payments": [{"method": "card", "amount": 1400, "tip_amount": 110, "tip_recipient": "employee"}],
	    "vat_breakdown": [{"rate_bp": 1900, "net": 1290, "tax": 206}]
	  }
	}`
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), tipped)
	if s := statusOf(t, out, h); s != "approved" {
		t.Fatalf("status = %q, want approved (logs: %v)", s, h.logs)
	}
	body := strings.ReplaceAll(h.calls[2].Body(), " ", "")
	for _, want := range []string{
		`{"vat_rate":"NORMAL","amount":"12.90"}`,
		`{"vat_rate":"NULL","amount":"1.10"}`,
		`{"payment_type":"NON_CASH","amount":"14.00"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("finish body missing %s\nbody: %s", want, body)
		}
	}
}

// ut-docs#4232 (contract 1.14.0): a coffee plus a €50 multi-purpose
// voucher, as core now sends it — the voucher in total and voucher_issues,
// not in vat_breakdown. It SIGNS: the voucher is MehrzweckgutscheinKauf
// (not taxable at issue) in the NULL bucket, the coffee in NORMAL, and the
// Beleg's halves agree (2.90 + 50.00 = 52.90).
func TestFiscalSignAsk_MultiPurposeVoucherSignsInNullBucket(t *testing.T) {
	wasm := buildWasm(t)
	const voucherSale = `{
	  "type": "fiscal.sign.ask",
	  "payload": {
	    "sale_id": "sale-voucher",
	    "currency": "EUR",
	    "total": 5290,
	    "tax_inclusive": true,
	    "payments": [{"method": "cash", "amount": 5290, "tip_amount": 0}],
	    "vat_breakdown": [{"rate_bp": 1900, "net": 290, "tax": 46}],
	    "voucher_issues": [{"purpose": "multi_purpose", "amount": 5000, "rate_bp": 0}]
	  }
	}`
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), voucherSale)
	if s := statusOf(t, out, h); s != "approved" {
		t.Fatalf("status = %q, want approved (logs: %v)", s, h.logs)
	}
	body := strings.ReplaceAll(h.calls[2].Body(), " ", "")
	for _, want := range []string{
		`{"vat_rate":"NORMAL","amount":"2.90"}`,
		`{"vat_rate":"NULL","amount":"50.00"}`,
		`{"payment_type":"CASH","amount":"52.90"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("finish body missing %s\nbody: %s", want, body)
		}
	}
}

// ADR-0136 Decision 7 (ut-docs#3309): a tip the business keeps, with the
// merchant's stored setting still at the legacy "refuse" value — no longer
// a treatment, read as proportional with no migration. The plugin signs
// (never answers cannot-sign): on a single 19% sale the whole business tip
// lands on NORMAL (12.90 + 1.10), never in NULL.
func TestFiscalSignAsk_LegacyBusinessTipRefuseSettingSignsProportionally(t *testing.T) {
	wasm := buildWasm(t)
	host := configuredHost(scriptedFiskaly(t))
	host.settings["tip_business_vat_treatment"] = "refuse"
	const tipped = `{
	  "type": "fiscal.sign.ask",
	  "payload": {
	    "sale_id": "sale-tip-ag",
	    "currency": "EUR",
	    "total": 1290,
	    "tax_inclusive": true,
	    "payments": [{"method": "card", "amount": 1400, "tip_amount": 110, "tip_recipient": "business"}],
	    "vat_breakdown": [{"rate_bp": 1900, "net": 1290, "tax": 206}]
	  }
	}`
	out, h := run(t, wasm, host, tipped)
	if s := statusOf(t, out, h); s != "approved" {
		t.Fatalf("status = %q, want approved — a legacy refuse setting must sign proportionally (logs: %v)", s, h.logs)
	}
	body := strings.ReplaceAll(h.calls[2].Body(), " ", "")
	for _, want := range []string{
		`{"vat_rate":"NORMAL","amount":"14.00"}`,
		`{"payment_type":"NON_CASH","amount":"14.00"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("finish body missing %s\nbody: %s", want, body)
		}
	}
	if strings.Contains(body, `"vat_rate":"NULL"`) {
		t.Errorf("a business tip is turnover, never in NULL\nbody: %s", body)
	}
}

// A whole-bill discount on a mixed-rate sale now signs, split by gross:
// €12.00 @19% + €8.00 @7%, €2.00 off → 10.80 / 7.20, paid 18.00.
func TestFiscalSignAsk_SaleDiscountSignsApportioned(t *testing.T) {
	wasm := buildWasm(t)
	const discounted = `{
	  "type": "fiscal.sign.ask",
	  "payload": {
	    "sale_id": "sale-disc",
	    "currency": "EUR",
	    "total": 1800,
	    "tax_inclusive": true,
	    "sale_discount": 200,
	    "payments": [{"method": "cash", "amount": 1800}],
	    "vat_breakdown": [{"rate_bp": 700, "net": 800, "tax": 52}, {"rate_bp": 1900, "net": 1200, "tax": 192}]
	  }
	}`
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), discounted)
	if s := statusOf(t, out, h); s != "approved" {
		t.Fatalf("status = %q, want approved (logs: %v)", s, h.logs)
	}
	body := strings.ReplaceAll(h.calls[2].Body(), " ", "")
	for _, want := range []string{
		`{"vat_rate":"NORMAL","amount":"10.80"}`,
		`{"vat_rate":"REDUCED_1","amount":"7.20"}`,
		`{"payment_type":"CASH","amount":"18.00"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("finish body missing %s\nbody: %s", want, body)
		}
	}
}

// Contract 1.16.0 (ut-docs#4300): the band's charge part comes out before
// the discount is split. The payload is buildFiscalSignPayload's output for
// 10.00 @19% + 4.26 @7% (inclusive), a 1.00 service charge and 1.00 off;
// the signed split is core's VATBandsForSale for that sale (9.97 / 4.29),
// where weighting by the payload's gross gave 9.98 / 4.28.
func TestFiscalSignAsk_DiscountWithServiceChargeSignsCoreSplit(t *testing.T) {
	wasm := buildWasm(t)
	const charged = `{
	  "type": "fiscal.sign.ask",
	  "payload": {
	    "sale_id": "sale-disc-charge",
	    "currency": "EUR",
	    "total": 1426,
	    "tax_inclusive": true,
	    "sale_discount": 100,
	    "service_charge": 100,
	    "payments": [{"method": "cash", "amount": 1426}],
	    "vat_breakdown": [
	      {"rate_bp": 700, "net": 458, "tax": 30, "service_charge_net": 32, "service_charge_tax": 2},
	      {"rate_bp": 1900, "net": 1068, "tax": 171, "service_charge_net": 68, "service_charge_tax": 11}
	    ]
	  }
	}`
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), charged)
	if s := statusOf(t, out, h); s != "approved" {
		t.Fatalf("status = %q, want approved (logs: %v)", s, h.logs)
	}
	body := strings.ReplaceAll(h.calls[2].Body(), " ", "")
	for _, want := range []string{
		`{"vat_rate":"NORMAL","amount":"9.97"}`,
		`{"vat_rate":"REDUCED_1","amount":"4.29"}`,
		`{"payment_type":"CASH","amount":"14.26"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("finish body missing %s\nbody: %s", want, body)
		}
	}
}

// The evidence core renders on a §6 receipt must be complete and correctly
// formatted — a raw Unix epoch would print as "TSE transaction end:
// 1755253862" to a customer and a tax auditor.
func TestFiscalSignAsk_EvidenceIsCompleteAndRFC3339(t *testing.T) {
	wasm := buildWasm(t)
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), signAskEvent)
	var got struct {
		TSE *struct {
			TransactionNumber  int64  `json:"transaction_number"`
			SignatureCounter   int64  `json:"signature_counter"`
			SerialNumber       string `json:"serial_number"`
			StartTime          string `json:"start_time"`
			LogTime            string `json:"log_time"`
			Signature          string `json:"signature"`
			SignatureAlgorithm string `json:"signature_algorithm"`
		} `json:"tse"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("stdout: %v (%q) logs=%v", err, out, h.logs)
	}
	if got.TSE == nil {
		t.Fatal("no evidence on the approved response")
	}
	if got.TSE.TransactionNumber != 4711 || got.TSE.SignatureCounter != 12345 {
		t.Errorf("transaction_number/signature_counter = %d/%d, want 4711/12345", got.TSE.TransactionNumber, got.TSE.SignatureCounter)
	}
	if got.TSE.SerialNumber != "TSS-SERIAL-9d5e" {
		t.Errorf("serial_number = %q", got.TSE.SerialNumber)
	}
	if got.TSE.SignatureAlgorithm != "ecdsa-plain-SHA256" {
		t.Errorf("signature_algorithm = %q", got.TSE.SignatureAlgorithm)
	}
	for name, v := range map[string]string{"log_time": got.TSE.LogTime, "start_time": got.TSE.StartTime} {
		if !strings.Contains(v, "T") || !strings.HasSuffix(v, "Z") {
			t.Errorf("%s = %q — must be RFC3339, never a raw epoch", name, v)
		}
	}
}

// An ordinary German sale: tax-INCLUSIVE pricing, no tip, no discount. It
// must sign. Core puts the gross in vat_breakdown[].net and the contained
// tax in .tax for this convention, and the payload has no flag saying so —
// an earlier version of the balance check read it as tax-exclusive, which
// would have refused to sign every real sale in a German shop.
func TestFiscalSignAsk_OrdinaryTaxInclusiveGermanSaleSigns(t *testing.T) {
	wasm := buildWasm(t)
	const inclusive = `{
	  "type": "fiscal.sign.ask",
	  "payload": {
	    "sale_id": "sale-de-1",
	    "currency": "EUR",
	    "total": 1368,
	    "payments": [{"method": "cash", "amount": 1368}],
	    "vat_breakdown": [
	      {"rate_bp": 1900, "net": 833, "tax": 133},
	      {"rate_bp": 700,  "net": 535, "tax": 35}
	    ]
	  }
	}`
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), inclusive)
	if s := statusOf(t, out, h); s != "approved" {
		t.Fatalf("status = %q, want approved — this is a plain German sale (logs: %v)", s, h.logs)
	}
	body := strings.ReplaceAll(h.calls[2].Body(), " ", "")
	// Gross per rate is net as-is here, NOT net+tax: 8.33 and 5.35,
	// summing to the 13.68 actually paid.
	for _, want := range []string{`"amount":"8.33"`, `"amount":"5.35"`, `"amount":"13.68"`} {
		if !strings.Contains(body, want) {
			t.Errorf("finish body missing %s\nbody: %s", want, body)
		}
	}
	if strings.Contains(body, `"amount":"9.66"`) || strings.Contains(body, `"amount":"5.70"`) {
		t.Error("tax double-counted — net+tax was used where net is already gross")
	}
}

// TestTaxRateAsk_TakeawayOverrideAnswersReducedRate is this repo's first
// COMMITTED wasm-level proof for "tax.rate.ask" (ut-docs#1013 review
// finding): before this, the only evidence the compiled plugin dispatched
// this event and wired taxRateAskPayload's fields onto taxrate.Resolve in
// the right order was an ad-hoc, uncommitted wazero run (see this file's
// package doc comment, and README's status table). taxrate.Resolve takes
// three same-typed strings (orderType, taxCodeID) plus a func — a mistake
// swapping the first two at the call site in main.go would pass every test
// in both the taxrate and pos packages (neither can see main.go's call
// site) while being wrong for every real till. This test is the one place
// that can catch it: it drives the REAL compiled main.go, not a mock of it.
func TestTaxRateAsk_TakeawayOverrideAnswersReducedRate(t *testing.T) {
	wasm := buildWasm(t)
	h := &stubHost{
		settings: map[string]string{
			"takeaway_rate_overrides": `{"tax-milk-drink":700}`,
		},
		storage: map[string][]byte{},
	}
	const ask = `{
	  "type": "tax.rate.ask",
	  "payload": {"item_id": "item-cappuccino", "tax_code_id": "tax-milk-drink", "tax_rate_bp": 1900, "order_type": "takeaway"}
	}`
	out, _ := run(t, wasm, h, ask)
	var got struct {
		RateBP int `json:"rate_bp"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("stdout not the {\"rate_bp\":N} shape the tax.rate.ask contract requires: %v\nstdout: %q\nlogs: %v", err, out, h.logs)
	}
	if got.RateBP != 700 {
		t.Fatalf("rate_bp = %d, want 700 (the configured takeaway override) — a swapped argument order at the main.go call site would produce a different wrong answer here without failing any other test", got.RateBP)
	}
}

// TestTaxRateAsk_DineInAnswersNothing pins the dine-in short-circuit at the
// compiled-plugin level too (taxrate_test.go's
// TestResolve_DineInNeverConsultsOverrides pins it at the Resolve level;
// this is the same guarantee one layer up, through the real wasip1 binary
// and its real host settings_get call).
func TestTaxRateAsk_DineInAnswersNothing(t *testing.T) {
	wasm := buildWasm(t)
	h := &stubHost{
		settings: map[string]string{
			"takeaway_rate_overrides": `{"tax-milk-drink":700}`,
		},
		storage: map[string][]byte{},
	}
	const ask = `{
	  "type": "tax.rate.ask",
	  "payload": {"item_id": "item-cappuccino", "tax_code_id": "tax-milk-drink", "tax_rate_bp": 1900, "order_type": ""}
	}`
	out, _ := run(t, wasm, h, ask)
	if strings.TrimSpace(out) != "" {
		t.Fatalf("dine-in produced an answer, want no opinion (empty stdout): %q", out)
	}
}

// TestRecordResult_UsesBoundedRingKey is the wasm-level proof for
// ut-docs#1299: before this card, recordResult (main.go) keyed plugin
// storage as "tse_result:"+sale_id directly -- one NEW key per distinct
// sale id, forever. This test drives the REAL compiled plugin.wasm
// through a handful of distinct sales and asserts every resulting
// tse_result:* storage key matches the bounded auditkey.TSEResultKey
// format ("tse_result:NNN", NNN < auditkey.RingSize) and that NONE of
// them is the literal old-style "tse_result:<sale_id>".
//
// If recordResult were reverted to the pre-fix keying, this test fails
// immediately and unambiguously on the very first sale: the stored key
// would be the literal "tse_result:<sale_id>" (not <RingSize>-bounded),
// which the old-style check below catches directly -- this is not a
// tautology dressed as a test, it genuinely distinguishes the fixed
// behavior from the broken one it replaced.
//
// The exhaustive claim -- that storage from this source can NEVER exceed
// RingSize keys no matter how many distinct sales a till processes over
// its lifetime -- is proven separately and far more cheaply by
// src/auditkey's own TestTSEResultKey_BoundedRegardlessOfVolume (50,000
// synthetic sale ids, pure Go, no wazero, ~10ms), which exercises the
// exact same function main.go's recordResult calls. Re-running that
// scale through a real wazero instantiation per sale here would cost
// several minutes for no additional assurance -- what THIS test adds
// that the pure-unit one cannot is proof that the compiled artifact
// actually wires main.go's recordResult through auditkey.TSEResultKey at
// all, not just that the function is correct in isolation.
func TestRecordResult_UsesBoundedRingKey(t *testing.T) {
	wasm := buildWasm(t)
	h := configuredHost(scriptedFiskaly(t))
	keyPattern := regexp.MustCompile(`^tse_result:\d{3}$`)

	saleIDs := []string{"sale-ring-a", "sale-ring-b", "sale-ring-c", "sale-ring-d", "sale-ring-e"}
	for _, saleID := range saleIDs {
		event := fmt.Sprintf(`{
		  "type": "fiscal.sign.ask",
		  "payload": {
		    "sale_id": %q,
		    "currency": "EUR",
		    "total": 1368,
		    "payments": [{"method": "card", "amount": 1368}],
		    "vat_breakdown": [{"rate_bp": 1900, "net": 700, "tax": 133}, {"rate_bp": 700, "net": 500, "tax": 35}]
		  }
		}`, saleID)
		out, hh := run(t, wasm, h, event)
		if s := statusOf(t, out, hh); s != "approved" {
			t.Fatalf("sale %s: status = %q, want approved (logs: %v)", saleID, s, hh.logs)
		}

		// The literal old-style key must never appear -- if it does, this
		// sale bypassed the ring entirely and recordResult regressed to
		// the pre-fix per-sale-id keying.
		if _, ok := h.storage["tse_result:"+saleID]; ok {
			t.Fatalf("found old-style unbounded key %q in storage -- recordResult is no longer using auditkey.TSEResultKey", "tse_result:"+saleID)
		}

		wantKey := auditkey.TSEResultKey(saleID)
		if _, ok := h.storage[wantKey]; !ok {
			t.Fatalf("sale %s: expected key %q (auditkey.TSEResultKey's own answer for this sale id) not found in storage; keys present: %v", saleID, wantKey, keysOf(h.storage))
		}
	}

	for k := range h.storage {
		if strings.HasPrefix(k, "tse_result:") && !keyPattern.MatchString(k) {
			t.Errorf("tse_result key %q does not match the bounded-ring format tse_result:NNN", k)
		}
	}
}

func keysOf(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// ut-docs#2880: the compiled plugin passes fiskaly's qr_code_data through
// VERBATIM as the contract 1.10.0 receipt.qr_payload — core renders the QR
// from it and no longer invents one.
func TestFiscalSignAsk_ReceiptQRPayloadIsFiskalyQRCodeDataVerbatim(t *testing.T) {
	wasm := buildWasm(t)
	out, h := run(t, wasm, configuredHost(scriptedFiskaly(t)), signAskEvent)
	var got struct {
		Status  string `json:"status"`
		Receipt *struct {
			QRPayload string `json:"qr_payload"`
		} `json:"receipt"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("stdout: %v (%q) logs=%v", err, out, h.logs)
	}
	var fixture struct {
		QR string `json:"qr_code_data"`
	}
	if err := json.Unmarshal([]byte(finishedResponse), &fixture); err != nil {
		t.Fatal(err)
	}
	if got.Status != "approved" || got.Receipt == nil || got.Receipt.QRPayload != fixture.QR {
		t.Fatalf("want approved with receipt.qr_payload = fiskaly's qr_code_data verbatim, got %q (logs: %v)", out, h.logs)
	}
}

// No qr_code_data from fiskaly → no receipt object (never a placeholder);
// the sale is still approved with its TSE evidence.
func TestFiscalSignAsk_NoQRCodeDataMeansNoReceiptObject(t *testing.T) {
	wasm := buildWasm(t)
	respond := func(c httpCall) (int, string, bool) {
		switch {
		case strings.Contains(c.URL, "/auth"):
			return 200, `{"access_token":"tok-abc"}`, true
		case strings.Contains(c.URL, "tx_revision=1"):
			return 200, `{"state":"ACTIVE"}`, true
		case strings.Contains(c.URL, "tx_revision=2"):
			return 200, finishedResponseNoQR, true
		}
		t.Errorf("unexpected request: %s %s", c.Method, c.URL)
		return 500, "", true
	}
	out, h := run(t, wasm, configuredHost(respond), signAskEvent)
	var got map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("stdout: %v (%q) logs=%v", err, out, h.logs)
	}
	if got["status"] != "approved" || got["tse"] == nil {
		t.Fatalf("want approved with tse evidence, got %q", out)
	}
	if _, present := got["receipt"]; present {
		t.Fatalf("no qr_code_data must mean no receipt object, got %q", out)
	}
}

// coreChargePolicyAskResponse mirrors universal-till's
// internal/pages/charge_hook.go chargePolicyAskResponse field-for-field
// (ut-docs#974). Decoded with DisallowUnknownFields below, so a misspelled
// key in this plugin's answer — which core's lenient json.Unmarshal would
// silently drop, falling back to its default without a trace — fails here
// instead.
type coreChargePolicyAskResponse struct {
	ServiceChargePermitted     *bool           `json:"service_charge_permitted"`
	ServiceChargeDefaultRateBP int             `json:"service_charge_default_rate_bp"`
	ServiceChargeTaxBasisBP    int             `json:"service_charge_tax_basis_bp"`
	TipDefaultRecipient        string          `json:"tip_default_recipient"`
	FiscalBusinessCase         string          `json:"fiscal_business_case"`
	Charges                    json.RawMessage `json:"charges"`
}

// TestChargePolicyAsk_AnswersGermanPolicy drives the REAL compiled plugin
// with core's charge.policy.ask event (ADR-0061; its payload is
// deliberately empty — a whole-store ask) and asserts the answer core will
// parse: service charge permitted, no default rate (merchant opts in),
// taxed at the underlying supply's own §12 UStG rates (basis 0 = apportion),
// tips default to the employee, DSFinV-K business case TrinkgeldAN.
func TestChargePolicyAsk_AnswersGermanPolicy(t *testing.T) {
	wasm := buildWasm(t)
	h := &stubHost{settings: map[string]string{}, storage: map[string][]byte{}}
	out, _ := run(t, wasm, h, `{"type":"charge.policy.ask","payload":{}}`)

	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(out)))
	dec.DisallowUnknownFields()
	var got coreChargePolicyAskResponse
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("stdout is not core's chargePolicyAskResponse shape: %v\nstdout: %q\nlogs: %v", err, out, h.logs)
	}
	if got.ServiceChargePermitted == nil || !*got.ServiceChargePermitted {
		t.Errorf("service_charge_permitted = %v, want explicit true (a service charge is lawful in DE)", got.ServiceChargePermitted)
	}
	if got.ServiceChargeDefaultRateBP != 0 {
		t.Errorf("service_charge_default_rate_bp = %d, want 0 (off by default in DE)", got.ServiceChargeDefaultRateBP)
	}
	if got.ServiceChargeTaxBasisBP != 0 {
		t.Errorf("service_charge_tax_basis_bp = %d, want 0 (apportion at the lines' own rates — a flat rate would mis-tax a mixed 7%%/19%% bill)", got.ServiceChargeTaxBasisBP)
	}
	if got.TipDefaultRecipient != "employee" {
		t.Errorf("tip_default_recipient = %q, want employee", got.TipDefaultRecipient)
	}
	if got.FiscalBusinessCase != "TrinkgeldAN" {
		t.Errorf("fiscal_business_case = %q, want TrinkgeldAN", got.FiscalBusinessCase)
	}
	if len(got.Charges) != 0 {
		t.Errorf("charges = %s, want absent (core applies each item verbatim to every sale)", got.Charges)
	}
	if len(h.calls) != 0 {
		t.Errorf("charge.policy.ask made %d HTTP calls; it is a pure, offline answer", len(h.calls))
	}
}

// TestManifestSubscribesChargePolicyAsk: core only dispatches an event to a
// plugin whose manifest.json hooks[] declares it, so a handler in main.go
// without this entry is dead code that every other test here would still
// pass — the same failure shape as this repo's sale_type field that "existed
// … but nothing populated it" (CLAUDE.md).
func TestManifestSubscribesChargePolicyAsk(t *testing.T) {
	b, err := os.ReadFile("../../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Hooks []struct {
			Event string `json:"event"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, h := range m.Hooks {
		if h.Event == "charge.policy.ask" {
			return
		}
	}
	t.Fatal("manifest.json hooks[] does not declare charge.policy.ask — core would never ask this plugin")
}
