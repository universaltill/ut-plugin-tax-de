package fiskaltrust

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// Logger receives reason-code lines only (never a body, header or token).
type Logger interface {
	Logf(format string, args ...any)
}

// Config is one shop's cloud CashBox. AccessToken is a secret: it is held in
// memory for the life of the Provider (the wiring builds one per dispatch),
// is only ever put in the x-cashbox-accesstoken header, and is in no output.
type Config struct {
	// AllowProductionReturns opens returns in production. A wrong signature
	// cannot be taken back, so it follows ProductionReturnsProven.
	AllowProductionReturns bool
	// AllowProductionRecords does the same for closed days and cash movements.
	AllowProductionRecords bool
	// AllowProductionMoments does the same for the start of the sale.
	AllowProductionMoments bool
	// AllowProductionOrders and AllowProductionAborts do the same for orders and
	// for cleared baskets.
	AllowProductionOrders, AllowProductionAborts bool
	Environment                                  string // EnvSandbox or EnvProduction
	CashBoxID                                    string
	AccessToken                                  Secret // build with NewSecret
	PosSystemID                                  string // optional override; default per environment
	Logger                                       Logger // optional
	Store                                        Store  // optional; in-memory when nil
	// AllowProductionInit lets Finish and Register start a production queue.
	// The plugin never sets it: only StartQueue, after the owner confirmed on
	// screen, starts one (ut-docs#8923).
	AllowProductionInit bool
	Now                 func() time.Time
}

// Provider implements tseprovider.Provider over the fiskaltrust PosSystem API.
type Provider struct {
	cfg          Config
	doer         Doer
	store        Store
	lastWarning  string // from the last sign-type call; "" = none
	credRejected bool
	kept         []KeptReceipt
}

var _ tseprovider.Provider = (*Provider)(nil)

// New builds the adapter. doer performs the HTTP calls.
func New(cfg Config, doer Doer) *Provider {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	st := cfg.Store
	if st == nil {
		st = NewMemStore()
	}
	return &Provider{cfg: cfg, doer: doer, store: st}
}

// Capabilities: cloud CashBox needs the internet, cannot sign offline (late
// signing is forbidden, ADR-0056), no explicit start/update phases.
func (p *Provider) Capabilities() tseprovider.Capabilities {
	return tseprovider.Capabilities{
		NeedsInternet: true,
		Supports:      []tseprovider.Op{tseprovider.OpFinish, tseprovider.OpStatus, tseprovider.OpRegister},
	}
}

// Not offered in v1 (fiskaltrust signs a receipt in one /sign call; Export is
// the held /journal card). Register is the explicit initial-operation receipt.
func (p *Provider) Start(string) tseprovider.Result            { return tseprovider.NotSupported() }
func (p *Provider) Update(tseprovider.Sale) tseprovider.Result { return tseprovider.NotSupported() }
func (p *Provider) Export(tseprovider.ExportRange) (tseprovider.Export, tseprovider.Result) {
	return tseprovider.Export{}, tseprovider.NotSupported()
}
func (p *Provider) SyncTime(time.Time) tseprovider.Result { return tseprovider.NotSupported() }
func (p *Provider) Deregister() tseprovider.Result        { return tseprovider.NotSupported() }

// Cancel is not offered: nothing can be cancelled once /sign was sent, and an
// OK would be a false statement for an already-signed sale.
func (p *Provider) Cancel(string) tseprovider.Result { return tseprovider.NotSupported() }

// logShape adds the structure of a refused 200/201 answer (EvidenceShape: no
// body, no id, no data) to the log, so a sandbox run shows WHICH check failed.
func (p *Provider) logShape(op string, resp Response, derr error, o Outcome, ref string) {
	if p.cfg.Logger == nil || derr != nil || o.Result.Reason != "ft_evidence_missing" {
		return
	}
	p.cfg.Logger.Logf("fiskaltrust op=%s http=%d shape: %s", op, resp.Status, EvidenceShape(resp.Body, ref))
}

func (p *Provider) logf(op string, r tseprovider.Result) {
	if p.cfg.Logger != nil {
		p.cfg.Logger.Logf("fiskaltrust op=%s kind=%s reason=%s", op, r.Kind, r.Reason)
	}
}

// precheck answers the environment and credential gates before any request.
func (p *Provider) precheck() (base, posSystem string, bad tseprovider.Result, failed bool) {
	switch p.cfg.Environment {
	case EnvSandbox:
		base, posSystem = SandboxBaseURL, SandboxPosSystemID
	case EnvProduction:
		base, posSystem = ProductionBaseURL, ProductionPosSystemID
	default:
		return "", "", tseprovider.Fail(tseprovider.KindNotSupported, "ft_bad_environment"), true
	}
	if p.cfg.PosSystemID != "" {
		posSystem = p.cfg.PosSystemID
	}
	if posSystem == "" {
		return "", "", tseprovider.Fail(tseprovider.KindUnreachable, "ft_no_possystem_id"), true
	}
	if p.cfg.CashBoxID == "" || p.cfg.AccessToken.Reveal() == "" {
		return "", "", tseprovider.Fail(tseprovider.KindUnreachable, "ft_no_credential"), true
	}
	// Header values are validated here so injection never depends on the Doer.
	if !isUUID(p.cfg.CashBoxID) || !isUUID(posSystem) || !isToken(p.cfg.AccessToken.Reveal()) {
		return "", "", tseprovider.Fail(tseprovider.KindUnreachable, "ft_bad_credential"), true
	}
	return base, posSystem, tseprovider.Result{}, false
}

func (p *Provider) call(base, posSystem, path, opID string, body []byte) (Response, error) {
	return p.doer.Do(Request{
		Method: "POST",
		URL:    base + path,
		Header: map[string]string{
			HeaderCashBoxID:   p.cfg.CashBoxID,
			HeaderAccessToken: p.cfg.AccessToken.Reveal(),
			HeaderPosSystemID: posSystem,
			HeaderOperationID: opID,
			"Content-Type":    "application/json",
			"Accept":          "application/json",
		},
		Token: p.cfg.AccessToken,
		Body:  body,
	})
}

// noteSign records the side effects of a /sign-type outcome.
func (p *Provider) noteSign(o Outcome) {
	p.lastWarning = o.Warning
	p.credRejected = o.CredentialRejected
	switch {
	case o.QueueStopped:
		p.setQueueState(QueueOutOfService, o.Result.Reason)
	case o.Result.Kind == tseprovider.KindOK:
		p.setQueueState(QueueReady, "")
	}
	if o.FailedMode {
		if _, set := p.store.Get(FailedModeKey); !set {
			p.store.Set(FailedModeKey, p.cfg.Now().UTC().Format(time.RFC3339))
		}
	}
}

// Finish signs the sale with one /sign call under the sale's operation id.
func (p *Provider) Finish(sale tseprovider.Sale) (tseprovider.Evidence, tseprovider.Result) {
	start := p.cfg.Now()
	base, pos, bad, failed := p.precheck()
	if failed {
		p.logf("finish", bad)
		return tseprovider.Evidence{}, bad
	}
	opID := signOperationID(sale.SaleID)
	req, err := p.buildSale(sale, opID)
	if err != nil {
		r := tseprovider.Fail(tseprovider.KindUnreachable, "ft_unmapped_sale")
		p.logf("finish", r)
		return tseprovider.Evidence{}, r
	}
	body, merr := json.Marshal(req)
	if merr != nil {
		r := tseprovider.Fail(tseprovider.KindUnreachable, "ft_unmapped_sale")
		p.logf("finish", r)
		return tseprovider.Evidence{}, r
	}
	resp, derr := p.call(base, pos, PathSign, opID, body)
	ref := req.CbReceiptReference
	o := MapSign(resp.Status, resp.Body, derr, ref)
	p.noteSign(o)
	p.logf("finish", o.Result)
	p.logShape("finish", resp, derr, o, ref)
	if o.QueueStopped && p.mayInit() {
		// The queue never got its initial-operation receipt and this sale has
		// NO real signature (stopped queue: placeholder only). Start the queue
		// once, then re-send THIS sale once under a new operation id.
		// The init always goes out (it heals the queue for the NEXT sale), but
		// the re-send only fits core's fiscal.sign.ask budget if little time
		// is spent; otherwise this sale stays unsigned (ft_queue_stopped).
		if io := p.sendInit(base, pos); io.Result.Kind == tseprovider.KindOK && p.cfg.Now().Sub(start) <= ResendBudget {
			if o2, ok := p.resend(sale, base, pos); ok {
				o = o2
			}
		}
	}
	if o.Result.Kind != tseprovider.KindOK {
		return tseprovider.Evidence{}, o.Result
	}
	return o.Evidence, o.Result
}

// ResendBudget is the longest a Finish may have run for the re-send after the
// init to still be attempted: core's fiscal.sign.ask budget is 10 s and the
// re-send is a second network round trip.
const ResendBudget = 1300 * time.Millisecond

// mayInit: an initial-operation receipt may be sent only to the sandbox (or,
// behind the explicit AllowProductionInit switch, production) and only while
// none reached fiskaltrust yet for this CashBox.
func (p *Provider) mayInit() bool {
	switch p.cfg.Environment {
	case EnvSandbox:
	case EnvProduction:
		if !p.cfg.AllowProductionInit {
			return false
		}
	default:
		return false
	}
	_, sent := p.store.Get(InitSentKey(p.cfg.Environment, p.cfg.CashBoxID))
	return !sent
}

// sendInit sends the ONE initial-operation receipt (empty item arrays, no
// late-signing flag, deterministic operation id per CashBox id). The store key
// ft.init_sent.<CashBoxID> is set whenever the request reached fiskaltrust
// (an answered 200/201, or 409 = already processed under that id), healed
// or not, so it is never sent twice. A transport error, 401, 5xx or an
// undecodable answer does NOT mark it: nothing is known to have been
// processed, and a later attempt (next stopped sale or Save + Test) may retry
// under the same operation id. Each attempt is one request, never a loop.
func (p *Provider) sendInit(base, pos string) Outcome {
	ref := "init-" + shortID(p.cfg.CashBoxID)
	// The moment is fixed at the first attempt and reused, so a replay under
	// the same operation id sends a byte-identical body (else 409).
	moment, ok := p.store.Get(initMomentKey(p.cfg.Environment, p.cfg.CashBoxID))
	if !ok {
		moment = p.cfg.Now().UTC().Format(time.RFC3339)
		p.store.Set(initMomentKey(p.cfg.Environment, p.cfg.CashBoxID), moment)
	}
	body, merr := json.Marshal(ReceiptRequest{
		FtReceiptCase:      ReceiptCaseInitialOperation,
		CbReceiptReference: ref,
		CbReceiptMoment:    moment,
		CbChargeItems:      []ChargeItem{},
		CbPayItems:         []PayItem{},
	})
	if merr != nil {
		o := unreachable("ft_unmapped_sale", "")
		p.logf("init", o.Result)
		return o
	}
	resp, derr := p.call(base, pos, PathSign, initOperationID(p.cfg.CashBoxID, moment), body)
	o := MapInit(resp.Status, resp.Body, derr, ref)
	p.keep(KeptStart, ref, resp.Body, o)
	if o.Reached {
		p.store.Set(InitSentKey(p.cfg.Environment, p.cfg.CashBoxID), p.cfg.Now().UTC().Format(time.RFC3339))
	}
	if o.Result.Kind == tseprovider.KindOK {
		p.setQueueState(QueueInitialOperationSent, "")
	} else { // never silent: the queue is not started (ut-docs#8606)
		p.setQueueState(QueueOutOfService, o.Result.Reason)
	}
	if o.CredentialRejected {
		p.credRejected = true
	}
	p.logf("init", o.Result)
	return o
}

// resend signs the same sale once more after a healthy initial operation,
// under a NEW operation id (the first id may replay the stopped answer). The
// first attempt carried no real signature, so no second one can exist. ok is
// false when the sale cannot be built (cannot happen: it built the first time).
func (p *Provider) resend(sale tseprovider.Sale, base, pos string) (Outcome, bool) {
	opID := retryOperationID(sale.SaleID)
	req, err := p.buildSale(sale, opID)
	if err != nil {
		return Outcome{}, false
	}
	body, merr := json.Marshal(req)
	if merr != nil {
		return Outcome{}, false
	}
	resp, derr := p.call(base, pos, PathSign, opID, body)
	o := MapSign(resp.Status, resp.Body, derr, req.CbReceiptReference)
	p.noteSign(o)
	p.logf("finish_retry", o.Result)
	p.logShape("finish_retry", resp, derr, o, req.CbReceiptReference)
	return o, true
}

// Register sends the explicit initial-operation receipt that starts a fresh
// cloud CashBox queue (sandbox only; production uses StartQueue). It is
// idempotent: when the start receipt already reached fiskaltrust for this
// CashBox id it answers OK without a request. The Save + Test path calls it
// once on a fresh queue.
func (p *Provider) Register() tseprovider.Result {
	base, pos, bad, failed := p.precheck()
	if failed {
		p.logf("register", bad)
		return bad
	}
	if p.QueueState() == QueueReady {
		return tseprovider.OK() // a sale was signed: the queue is already running
	}
	if !p.mayInit() {
		if _, sent := p.store.Get(InitSentKey(p.cfg.Environment, p.cfg.CashBoxID)); sent {
			return tseprovider.OK()
		}
		return tseprovider.NotSupported()
	}
	return p.sendInit(base, pos).Result
}

// StartQueue starts the queue after the owner confirmed it (ut-docs#8923), in
// production too. A wiped till or a second one has no note of an earlier start,
// so it asks the queue first, with a zero receipt: only the answer "not
// started" is followed by a start receipt. A running queue or an unclear
// answer sends none. After a lost answer the same call is safe again: the
// queue runs, or the identical body goes out under the same operation id.
// A queue that was stopped for good answers like one that never started, and a
// start receipt does not start it again (docs.fiskaltrust.eu, "Queue
// Lifecycle", read 2026-12-26). So it is asked once more afterwards:
// queue_closed means that it does not run yet; only when it stays so does the
// shop need a new CashBox.
func (p *Provider) StartQueue() tseprovider.Result {
	base, pos, bad, failed := p.precheck()
	if failed {
		p.logf("start", bad)
		return bad
	}
	sent := InitSentKey(p.cfg.Environment, p.cfg.CashBoxID)
	ask := func(ref string) (tseprovider.Result, bool) {
		res, stopped := p.zeroReceipt(ref+p.cfg.Now().UTC().Format(time.RFC3339), p.cfg.Now())
		if res.Kind == tseprovider.KindOK {
			p.store.Set(sent, p.cfg.Now().UTC().Format(time.RFC3339))
		}
		return res, stopped
	}
	res, stopped := ask("start-check-")
	if !stopped {
		return res
	}
	if _, before := p.store.Get(sent); !before {
		if o := p.sendInit(base, pos); !o.Reached {
			return o.Result
		}
		if res, stopped = ask("started-check-"); !stopped {
			return res
		}
	}
	p.setQueueState(QueueOutOfService, "queue_closed")
	return tseprovider.Fail(tseprovider.KindUnreachable, "queue_closed")
}

// setQueueState records the last known queue state and its reason code (both
// non-secret), writing only on change so the plugin storage is not hit on
// every sale.
func (p *Provider) setQueueState(state, reason string) {
	if p.QueueReason() != reason {
		if key := QueueReasonKey(p.cfg.Environment, p.cfg.CashBoxID); reason == "" {
			p.store.Delete(key)
		} else {
			p.store.Set(key, reason)
		}
	}
	if p.QueueState() != state {
		p.store.Set(p.queueStateKey(), state)
	}
}

func (p *Provider) queueStateKey() string { return QueueStateKey(p.cfg.Environment, p.cfg.CashBoxID) }

// QueueReason is the reason code of an out-of-service state, "" when none.
func (p *Provider) QueueReason() string {
	s, _ := p.store.Get(QueueReasonKey(p.cfg.Environment, p.cfg.CashBoxID))
	return s
}

// QueueState is the last known queue state: QueueOutOfService,
// QueueInitialOperationSent, QueueReady, or "" when never observed.
func (p *Provider) QueueState() string {
	s, _ := p.store.Get(p.queueStateKey())
	return s
}

// ZeroReceipt sends fiskaltrust's zero receipt (ftReceiptCase 0x..2000) that
// ends failed mode. It is a NEW record signed at its own time, never a late
// signature of earlier sales (ADR-0056); those stay declared unsigned. ref must
// be unique per attempt-to-recover (it keys the idempotent operation id); an
// empty ref is per-second, so a lost response plus a second press can make a
// second zero receipt (acceptable: it is not a sale). Moment zero uses the clock. It is not part of the tseprovider.Provider
// interface (ADR-0226 H3 decides the status/recover ask that will call it).
func (p *Provider) ZeroReceipt(ref string, moment time.Time) tseprovider.Result {
	res, _ := p.zeroReceipt(ref, moment)
	return res
}

// zeroReceipt also says whether the queue answered that it was not started.
func (p *Provider) zeroReceipt(ref string, moment time.Time) (_ tseprovider.Result, stopped bool) {
	base, pos, bad, failed := p.precheck()
	if failed {
		p.logf("zero", bad)
		return bad, false
	}
	if ref == "" {
		ref = "zero-" + p.cfg.Now().UTC().Format(time.RFC3339)
	}
	if moment.IsZero() {
		moment = p.cfg.Now()
	}
	opID := zeroOperationID(ref)
	body, merr := json.Marshal(ReceiptRequest{
		FtReceiptCase:      ReceiptCaseZero,
		CbReceiptReference: ref,
		CbReceiptMoment:    moment.UTC().Format(time.RFC3339),
		CbChargeItems:      []ChargeItem{},
		CbPayItems:         []PayItem{},
	})
	if merr != nil {
		r := tseprovider.Fail(tseprovider.KindUnreachable, "ft_unmapped_sale")
		p.logf("zero", r)
		return r, false
	}
	resp, derr := p.call(base, pos, PathSign, opID, body)
	o := MapZero(resp.Status, resp.Body, derr, ref)
	p.noteSign(o)
	p.keep(KeptCheck, ref, resp.Body, o)
	if o.Result.Kind == tseprovider.KindOK {
		p.store.Delete(FailedModeKey)
	}
	p.logf("zero", o.Result)
	return o.Result, o.QueueStopped
}

const echoText = "universal-till health check"

// Status is a /echo health + auth check. Message is never null.
func (p *Provider) Status() (tseprovider.Health, tseprovider.Result) {
	base, pos, bad, failed := p.precheck()
	if failed {
		p.logf("status", bad)
		return tseprovider.Health{}, bad
	}
	body, merr := json.Marshal(EchoMessage{Message: echoText})
	if merr != nil {
		r := tseprovider.Fail(tseprovider.KindUnreachable, "ft_bad_request")
		p.logf("status", r)
		return tseprovider.Health{}, r
	}
	resp, derr := p.call(base, pos, PathEcho, echoOperationID(p.cfg.Now().UnixNano()), body)
	o := MapEcho(resp.Status, resp.Body, derr, echoText)
	p.logf("status", o.Result)
	if o.CredentialRejected {
		p.credRejected = true
	} else if o.Result.Kind == tseprovider.KindOK {
		p.credRejected = false
	}
	var warns []string
	if p.credRejected {
		warns = append(warns, "credential_rejected")
	}
	if p.lastWarning != "" && p.lastWarning != "credential_rejected" {
		warns = append(warns, p.lastWarning)
	}
	if p.QueueState() == QueueOutOfService && p.lastWarning != "queue_stopped" {
		warns = append(warns, "queue_stopped")
	}
	if _, set := p.store.Get(FailedModeKey); set && p.lastWarning != "failed_mode" {
		warns = append(warns, "failed_mode")
	}
	if o.Result.Kind != tseprovider.KindOK {
		return tseprovider.Health{Warnings: warns}, o.Result
	}
	_, inFailedMode := p.store.Get(FailedModeKey)
	return tseprovider.Health{Registered: true, Usable: !p.credRejected && !inFailedMode && p.QueueState() != QueueOutOfService, Warnings: warns}, o.Result
}

// Format keeps the credential out of any fmt output of a Provider: fmt cannot
// call Secret's methods on unexported fields, so the Provider prints itself.
func (p Provider) Format(f fmt.State, _ rune) {
	fmt.Fprintf(f, "fiskaltrust.Provider{env=%s, credential=[redacted]}", p.cfg.Environment)
}
