//go:build wasip1

package main

// fiskaltrust wiring (ut-docs#7296, epic #7812, WP3): provider selection at
// fiscal.sign.ask, the http_request-backed Doer and the
// fiscal.provider.status.ask handler (ops test, recover and start).
// Sandbox and, since v0.20.0, production; which shop signs for real is the
// till's decision (ADR-0226). Nothing here is a compliance claim.
//
// Credential rules (plugin-host-functions.md, Fiscal provider credential):
// the record is read once per dispatch with fiscal_credential_get and kept in
// memory for that dispatch only. The access token is NEVER passed to
// log_write, storage_set or any answer; the adapter's own logger prints
// reason codes only.
//
// NET GRANT (ut-docs#7838, ADR-0226 amendment H1): manifest.json grants the
// two fiskaltrust hosts only as provider_permissions.fiskaltrust, never as a
// plain net: permission. The grant is provider-scoped: core counts each host
// only while fiskaltrust is the selected provider in that host's environment,
// the production host only for a live shop with the switch on, and only since
// core 0.47.0 (min_pos_version). A core older than
// 0.37.1 does not know the field: it refuses the marketplace-signed release
// (its signature check re-marshals the manifest without the field) and keeps
// the plugin version it has. Only an unsigned
// developer build loads there: the field is ignored, http_request refuses
// the sandbox host (-2) and Test / sign answer not_permitted / unreachable.
// A test pins the grant.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
)

// Host function added with the core release that carries WP2 (0.36.8):
// buffer ABI, -1 nothing stored, -2 refused. A core that predates it cannot
// instantiate this build (wazero missing import; ut-docs#3288): the import
// needs core >= 0.36.8 (manifest min_pos_version: 0.37.1 since v0.16.0 for
// provider_permissions, 0.47.0 since v0.16.6 for the takeaway rate).
//
//go:wasmimport ut fiscal_credential_get
func fiscalCredentialGet(dstPtr, dstCap uint32) int32

const providerFiskaltrust = "fiskaltrust"

// cloudCredential is the record fiscal_credential_get returns. Its String
// forms never print the token.
type cloudCredential struct {
	Kind        string `json:"kind"`
	Provider    string `json:"provider"`
	AccountID   string `json:"account_id"`
	AccessToken string `json:"access_token"`
	Environment string `json:"environment"`
}

func (cloudCredential) String() string   { return "cloudCredential{[redacted]}" }
func (cloudCredential) GoString() string { return "cloudCredential{[redacted]}" }

// readCloudCredential asks core for the record. code is the host code when
// negative (-1 nothing stored, -2 refused, other = internal), else 0.
func readCloudCredential() (rec cloudCredential, code int32) {
	raw, c := callBuf(fiscalCredentialGet)
	if c < 0 {
		return cloudCredential{}, c
	}
	if json.Unmarshal(raw, &rec) != nil {
		return cloudCredential{}, -3
	}
	return rec, 0
}

// ftDoer performs the adapter's HTTP calls through http_request. It records
// the last host code/status so the status ask can tell a denied grant (-2)
// from a transport failure (-3). It never logs a header or body.
type ftDoer struct {
	lastCode   int32
	lastStatus int
}

var errFTTransport = errors.New("fiskaltrust: host call failed")

func (d *ftDoer) Do(r fiskaltrust.Request) (fiskaltrust.Response, error) {
	d.lastCode, d.lastStatus = 0, 0
	reqJSON, _ := json.Marshal(map[string]any{
		"method":   r.Method,
		"url":      r.URL,
		"headers":  r.Header,
		"body_b64": base64.StdEncoding.EncodeToString(r.Body),
	})
	respBuf, code := callBuf(func(dp, dc uint32) int32 {
		rp, rl := ptrOf(reqJSON)
		return httpRequest(rp, rl, dp, dc)
	})
	if code < 0 {
		d.lastCode = code
		return fiskaltrust.Response{}, errFTTransport
	}
	var resp struct {
		Status  int    `json:"status"`
		BodyB64 string `json:"body_b64"`
	}
	if json.Unmarshal(respBuf, &resp) != nil {
		d.lastCode = -3
		return fiskaltrust.Response{}, errFTTransport
	}
	body, _ := base64.StdEncoding.DecodeString(resp.BodyB64)
	d.lastStatus = resp.Status
	return fiskaltrust.Response{Status: resp.Status, Body: body}, nil
}

// ftStore keeps the NON-secret failed-mode flag in plugin storage. There is
// no guest delete, and the real host refuses an empty value (storage_set -3):
// Delete writes the non-empty marker "cleared", which reads as unset.
type ftStore struct{}

func (ftStore) Get(k string) (string, bool) {
	b, ok := storageRead(k)
	if !ok || len(b) == 0 || string(b) == ftStoreCleared {
		return "", false
	}
	return string(b), true
}
func (ftStore) Set(k, v string) { storagePut(k, []byte(v)) }
func (ftStore) Delete(k string) { storagePut(k, []byte(ftStoreCleared)) }

// ftStoreCleared marks a deleted key (see ftStore).
const ftStoreCleared = "cleared"

// ftLogger writes the adapter's reason-code lines to log_write.
type ftLogger struct{}

func (ftLogger) Logf(format string, args ...any) { logf("tax-de: "+format, args...) }

func newFiskaltrust(rec cloudCredential, d *ftDoer) *fiskaltrust.Provider {
	return fiskaltrust.New(fiskaltrust.Config{
		Environment:            rec.Environment,
		CashBoxID:              rec.AccountID,
		AccessToken:            fiskaltrust.NewSecret(rec.AccessToken),
		Logger:                 ftLogger{},
		Store:                  ftStore{},
		AllowProductionReturns: fiskaltrust.ProductionReturnsProven,
		AllowProductionRecords: fiskaltrust.ProductionRecordsProven,
		AllowProductionMoments: fiskaltrust.ProductionMomentsProven,
		AllowProductionOrders:  fiskaltrust.ProductionOrdersProven,
		AllowProductionAborts:  fiskaltrust.ProductionAbortsProven,
	}, d)
}

// fiskaltrustSale is req as the provider takes it.
//
// A return never takes back the sale of a voucher: the German export would show
// it as a redemption (sandbox run of 2026-12-27). The till asks for no such
// return.
func fiskaltrustSale(req fiscalsign.Request) (tseprovider.Sale, error) {
	if req.IsReturn() && len(req.VoucherIssues) > 0 {
		return tseprovider.Sale{}, errors.New("return with a voucher that was sold")
	}
	receipt, err := fiscalsign.BuildReceipt(req, fiscalsign.Options{BusinessTip: businessTipTreatment()})
	if err != nil {
		return tseprovider.Sale{}, err
	}
	items, ok := fiscalsign.ReceiptItems(req, receipt)
	if !ok && len(req.Lines) > 0 {
		logf("tax-de: sale %s: the article lines do not add up to the receipt; sending the sums per VAT rate", req.SaleID)
	}
	saleType := "sale"
	if req.IsReturn() {
		saleType = "return"
	}
	return tseprovider.Sale{
		SaleID: req.SaleID, SaleType: saleType, VAT: receipt.VAT, Payments: receipt.Payments, VoucherPaid: receipt.VoucherPaid, NotTaxable: receipt.NotTaxable, Items: items, Original: req.OriginalSale, CashierNo: req.CashierNo,
		Moment: req.TenderedAt.UTC(), ReceiptRef: req.SaleID, StartedAt: req.StartedAt, OrderRef: req.OrderRecordID,
	}, nil
}

// hasBusinessTip: a tip that the business keeps. No sandbox export shows one
// yet, and the till makes none while this add-on answers charge.policy.ask.
func hasBusinessTip(req fiscalsign.Request) bool {
	return slices.ContainsFunc(req.Payments, func(p fiscalsign.Payment) bool {
		return p.TipAmount != 0 && p.TipRecipient == fiscalsign.TipRecipientBusiness
	})
}

// handleFiskaltrustSign answers fiscal.sign.ask for a shop whose active
// provider is fiskaltrust. The receipt is built (and refused if unbalanced)
// exactly as on the fiskaly path; failures are unreachable, never fabricated.
func handleFiskaltrustSign(req fiscalsign.Request, rec cloudCredential) {
	sale, err := fiskaltrustSale(req)
	if err == nil && rec.Environment != fiskaltrust.EnvSandbox && hasBusinessTip(req) {
		err = errors.New("tip to the business is not open in production")
	}
	if err != nil {
		logf("tax-de: fiscal.sign.ask: REFUSING to sign sale %s (%v). Answering cannot-sign.", req.SaleID, err)
		fmt.Print(string(fiscalsign.CannotSign().JSON()))
		os.Exit(0)
	}
	ev, res := newFiskaltrust(rec, &ftDoer{}).Finish(sale)
	switch res.Kind {
	case tseprovider.KindOK:
		fmt.Print(string(fiscalsign.Approved(fiscalsign.TSEEvidence{
			TransactionNumber:  ev.TransactionNumber,
			SignatureCounter:   ev.SignatureCounter,
			SerialNumber:       ev.SerialNumber,
			StartTime:          ev.StartTime,
			LogTime:            ev.LogTime,
			ActionStart:        ev.ActionStart,
			Signature:          ev.Signature,
			SignatureAlgorithm: ev.SignatureAlgorithm,
		}).WithReceiptQR(ev.QRCodeData).WithRegisterSerial().JSON()))
	case tseprovider.KindCannotSign:
		fmt.Print(string(fiscalsign.CannotSign().JSON()))
	default:
		logf("tax-de: fiscal.sign.ask: sale %s NOT signed (fiskaltrust %s) -- answering unreachable", req.SaleID, res.Reason)
		fmt.Print(string(fiscalsign.Unreachable().JSON()))
	}
	os.Exit(0)
}

// providerStatus is the answer of fiscal.provider.status.ask (contract
// fiscal-sign-ask.md 1.19.0). It never carries the credential.
type providerStatus struct {
	Status       string   `json:"status"`
	Step         string   `json:"step,omitempty"`
	HTTPStatus   int      `json:"http_status,omitempty"`
	Host         string   `json:"host,omitempty"`
	Environments []string `json:"environments"`
	FailedMode   bool     `json:"failed_mode"`
	// QueueState is the last known cloud queue state for the fiscal-provider
	// page: "out_of_service", "initial_operation_sent" or "ready"; omitted
	// when never observed. Core shows it on its connect page.
	QueueState string `json:"queue_state,omitempty"`
	// QueueReason is why it is out of service: a neutral reason code.
	QueueReason string `json:"queue_reason,omitempty"`
	// Receipts are the accepted receipts of this ask, for the till to keep.
	Receipts []fiskaltrust.KeptReceipt `json:"receipts,omitempty"`
}

// statusStep maps an adapter reason code to a contract step code.
func statusStep(reason string, d *ftDoer) string {
	switch reason {
	case "ft_no_credential", "ft_bad_credential":
		return "no_credential"
	case "ft_no_possystem_id", "ft_bad_environment":
		return "not_permitted"
	case "ft_auth":
		return "auth"
	case "ft_transport":
		if d.lastCode == -2 {
			return "not_permitted" // no granted net: host (H1: seam not built yet)
		}
		return "transport"
	case "ft_http_5xx", "ft_http_other", "ft_bad_request", "ft_operation_conflict":
		return "http_status"
	}
	return "parse"
}

func printStatus(s providerStatus) {
	if s.Environments == nil {
		s.Environments = []string{}
	}
	fmt.Print(string(mustJSON(s)))
	os.Exit(0)
}

// handleProviderStatusAsk answers fiscal.provider.status.ask for op test
// (an authenticated /echo), op recover (the zero receipt) and op start (the
// start receipt, after the owner confirmed it). environments names production
// because this build has our production PosSystemId.
func handleProviderStatusAsk(raw []byte) {
	var env struct {
		Payload struct {
			Op string `json:"op"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(raw, &env)
	op := env.Payload.Op
	envs := []string{fiskaltrust.EnvSandbox}
	if fiskaltrust.ProductionPosSystemID != "" {
		envs = append(envs, fiskaltrust.EnvProduction)
	}
	if op != "test" && op != "recover" && op != "start" {
		printStatus(providerStatus{Status: "failed", Step: "parse", Environments: envs})
	}
	rec, code := readCloudCredential()
	switch {
	case code == -2:
		printStatus(providerStatus{Status: "failed", Step: "not_permitted", Environments: envs})
	case code < 0 || rec.Provider != providerFiskaltrust:
		printStatus(providerStatus{Status: "failed", Step: "no_credential", Environments: envs})
	}
	d := &ftDoer{}
	p := newFiskaltrust(rec, d)
	host := ""
	switch rec.Environment {
	case fiskaltrust.EnvSandbox:
		host = fiskaltrust.SandboxHost
	case fiskaltrust.EnvProduction:
		host = fiskaltrust.ProductionHost
	}
	var res tseprovider.Result
	echoStatus := 0
	switch op {
	case "recover":
		res = p.ZeroReceipt("recover-"+time.Now().UTC().Format(time.RFC3339), time.Now())
	case "start":
		res = p.StartQueue()
	default:
		_, res = p.Status()
		echoStatus = d.lastStatus
		if res.Kind == tseprovider.KindOK && rec.Environment == fiskaltrust.EnvSandbox {
			// Save + Test of a fresh queue: send the initial-operation receipt
			// once (Register is a no-op once it reached fiskaltrust). Its
			// outcome is reported as queue_state, never as a failed test: the
			// credential and the host are proven by the echo above.
			p.Register()
			d.lastStatus = echoStatus
		}
	}
	_, failedMode := ftStore{}.Get(fiskaltrust.FailedModeKey)
	out := providerStatus{Status: "ok", HTTPStatus: d.lastStatus, Host: host, Environments: envs, FailedMode: failedMode, QueueState: p.QueueState(), QueueReason: p.QueueReason(), Receipts: p.Kept()}
	if res.Kind != tseprovider.KindOK {
		out.Status, out.Step = "failed", statusStep(res.Reason, d)
	}
	printStatus(out)
}

// handleRecordAsk answers fiscal.record.ask (contract fiscal-sign-ask.md
// 1.22.0): a closed day or a cash movement. "recorded" only when fiskaltrust
// took it; "not-supported" when this shop does not sign with fiskaltrust.
func handleRecordAsk(raw []byte) {
	var env struct {
		Payload struct {
			ID     string    `json:"record_id"`
			Kind   string    `json:"kind"`
			Move   string    `json:"movement"`
			At     time.Time `json:"at"`
			Amount int64     `json:"amount_minor"`
			RateBP int       `json:"tax_rate_bp"`
			// Sale is the fiscal.sign.ask of a sale made earlier, for
			// late_sale and sale_cancel (contract 1.29.0).
			Sale *fiscalsign.Request `json:"sale"`
			// Of an order or a cleared basket (contract 1.32.0).
			FirstID   string            `json:"previous_record_id"`
			StartedAt string            `json:"started_at"`
			Inclusive *bool             `json:"tax_inclusive"`
			Lines     []fiscalsign.Line `json:"lines"`
		} `json:"payload"`
	}
	var kept []fiskaltrust.KeptReceipt
	answer := func(status string) {
		out := map[string]any{"status": status}
		if len(kept) > 0 {
			out["receipts"] = kept
		}
		fmt.Print(string(mustJSON(out)))
		os.Exit(0)
	}
	rec, code := readCloudCredential()
	if code < 0 || rec.Provider != providerFiskaltrust {
		answer("not-supported")
	}
	if json.Unmarshal(raw, &env) != nil {
		answer("unreachable")
	}
	p := newFiskaltrust(rec, &ftDoer{})
	if k := env.Payload.Kind; k == "late_sale" || k == "sale_cancel" {
		if env.Payload.Sale == nil {
			answer("not-supported")
		}
		sale, err := fiskaltrustSale(*env.Payload.Sale)
		if err != nil {
			answer("not-supported")
		}
		var res tseprovider.Result
		if k == "late_sale" {
			res = p.LateSale(sale)
		} else {
			res = p.CancelSale(sale, env.Payload.At)
		}
		switch {
		case res.Kind == tseprovider.KindOK:
			answer("recorded")
		case res.Kind == tseprovider.KindNotSupported:
			answer("not-supported")
		case res.Reason == fiskaltrust.ReasonAlreadyKnown:
			answer("already-known")
		}
		answer("unreachable")
	}
	record := fiskaltrust.Record{ID: env.Payload.ID, Kind: env.Payload.Kind, Movement: env.Payload.Move, At: env.Payload.At, AmountMinor: env.Payload.Amount, RateBP: env.Payload.RateBP}
	kind, again := strings.CutSuffix(record.Kind, "_ask") // cash 1.30.0, the others 1.32.0
	if kind == fiskaltrust.RecordOrder || kind == fiskaltrust.RecordAbort {
		record.FirstID, record.StartedAt = env.Payload.FirstID, env.Payload.StartedAt
		record.Items, _ = fiscalsign.RecordItems(env.Payload.Lines, env.Payload.Inclusive)
	} else if kind != fiskaltrust.RecordCash {
		again = false
	}
	if again {
		record.Kind = kind
		found, res := p.AskRecord(record)
		switch {
		case res.Kind == tseprovider.KindNotSupported:
			answer("not-supported")
		case res.Kind != tseprovider.KindOK:
			answer("unreachable")
		case !found:
			answer("not-found")
		}
		kept = p.Kept()
		answer("recorded")
	}
	res := p.Record(record)
	if res.Kind == tseprovider.KindNotSupported {
		answer("not-supported")
	}
	if res.Kind != tseprovider.KindOK {
		answer("unreachable")
	}
	kept = p.Kept()
	answer("recorded")
}

// handleExportAsk answers fiscal.export.ask (contract fiscal-sign-ask.md
// 1.31.0): how the till downloads an export file. The answer holds the access
// token for that one request; nothing of it is logged here or by core.
func handleExportAsk(raw []byte) {
	var env struct {
		Payload struct {
			Export string    `json:"export"`
			From   time.Time `json:"from"`
			To     time.Time `json:"to"`
		} `json:"payload"`
	}
	out := map[string]any{"status": "not-supported"}
	rec, code := readCloudCredential()
	if json.Unmarshal(raw, &env) == nil && code >= 0 && rec.Provider == providerFiskaltrust {
		if r, ok := newFiskaltrust(rec, &ftDoer{}).ExportRequest(env.Payload.Export, env.Payload.From, env.Payload.To); ok {
			r.Header[fiskaltrust.HeaderExportToken] = r.Token.Reveal()
			out = map[string]any{"status": "ready", "request": map[string]any{"method": r.Method, "url": r.URL, "headers": r.Header}}
		}
	}
	fmt.Print(string(mustJSON(out)))
	os.Exit(0)
}
