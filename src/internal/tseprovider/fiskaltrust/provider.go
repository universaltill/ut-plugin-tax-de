package fiskaltrust

import (
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

var (
	uuidRE  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	tokenRE = regexp.MustCompile(`^[\x21-\x7e]{1,256}$`) // printable ASCII, no space/control, bounded
)

// Logger receives reason-code lines only (never a body, header or token).
type Logger interface {
	Logf(format string, args ...any)
}

// Config is one shop's cloud CashBox. AccessToken is a secret: it is held in
// memory for the life of the Provider (the wiring builds one per dispatch),
// is only ever put in the x-cashbox-accesstoken header, and is in no output.
type Config struct {
	Environment string // EnvSandbox; EnvProduction is NotSupported until a production PosSystemId exists
	CashBoxID   string
	AccessToken Secret // build with NewSecret
	PosSystemID string // optional override; default per environment
	Logger      Logger // optional
	Store       Store  // optional; in-memory when nil
	Now         func() time.Time
}

// Provider implements tseprovider.Provider over the fiskaltrust PosSystem API.
type Provider struct {
	cfg          Config
	doer         Doer
	store        Store
	lastWarning  string // from the last sign-type call; "" = none
	credRejected bool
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
		Supports:      []tseprovider.Op{tseprovider.OpFinish, tseprovider.OpStatus},
	}
}

// Not offered in v1 (fiskaltrust signs a receipt in one /sign call; Register
// is the held initial-operation receipt, Export is the held /journal card).
func (p *Provider) Start(string) tseprovider.Result            { return tseprovider.NotSupported() }
func (p *Provider) Update(tseprovider.Sale) tseprovider.Result { return tseprovider.NotSupported() }
func (p *Provider) Export(tseprovider.ExportRange) (tseprovider.Export, tseprovider.Result) {
	return tseprovider.Export{}, tseprovider.NotSupported()
}
func (p *Provider) SyncTime(time.Time) tseprovider.Result { return tseprovider.NotSupported() }
func (p *Provider) Register() tseprovider.Result          { return tseprovider.NotSupported() }
func (p *Provider) Deregister() tseprovider.Result        { return tseprovider.NotSupported() }

// Cancel is not offered: nothing can be cancelled once /sign was sent, and an
// OK would be a false statement for an already-signed sale.
func (p *Provider) Cancel(string) tseprovider.Result { return tseprovider.NotSupported() }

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
		return "", "", tseprovider.Fail(tseprovider.KindNotSupported, "ft_no_possystem_id"), true
	default:
		return "", "", tseprovider.Fail(tseprovider.KindNotSupported, "ft_bad_environment"), true
	}
	if p.cfg.PosSystemID != "" {
		posSystem = p.cfg.PosSystemID
	}
	if p.cfg.CashBoxID == "" || p.cfg.AccessToken.Reveal() == "" {
		return "", "", tseprovider.Fail(tseprovider.KindUnreachable, "ft_no_credential"), true
	}
	// Header values are validated here so injection never depends on the Doer.
	if !uuidRE.MatchString(p.cfg.CashBoxID) || !uuidRE.MatchString(posSystem) || !tokenRE.MatchString(p.cfg.AccessToken.Reveal()) {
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
	if o.FailedMode {
		if _, set := p.store.Get(FailedModeKey); !set {
			p.store.Set(FailedModeKey, p.cfg.Now().UTC().Format(time.RFC3339))
		}
	}
}

// Finish signs the sale with one /sign call under the sale's operation id.
func (p *Provider) Finish(sale tseprovider.Sale) (tseprovider.Evidence, tseprovider.Result) {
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
	if o.Result.Kind != tseprovider.KindOK {
		return tseprovider.Evidence{}, o.Result
	}
	return o.Evidence, o.Result
}

// ZeroReceipt sends fiskaltrust's zero receipt (ftReceiptCase 0x..2000) that
// ends failed mode. It is a NEW record signed at its own time, never a late
// signature of earlier sales (ADR-0056); those stay declared unsigned. ref must
// be unique per attempt-to-recover (it keys the idempotent operation id); an
// empty ref is per-second, so a lost response plus a second press can make a
// second zero receipt (acceptable: it is not a sale). Moment zero uses the clock. It is not part of the tseprovider.Provider
// interface (ADR-0226 H3 decides the status/recover ask that will call it).
func (p *Provider) ZeroReceipt(ref string, moment time.Time) tseprovider.Result {
	base, pos, bad, failed := p.precheck()
	if failed {
		p.logf("zero", bad)
		return bad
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
		return r
	}
	resp, derr := p.call(base, pos, PathSign, opID, body)
	o := MapZero(resp.Status, resp.Body, derr, ref)
	p.noteSign(o)
	if o.Result.Kind == tseprovider.KindOK {
		p.store.Delete(FailedModeKey)
	}
	p.logf("zero", o.Result)
	return o.Result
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
	if _, set := p.store.Get(FailedModeKey); set && p.lastWarning != "failed_mode" {
		warns = append(warns, "failed_mode")
	}
	if o.Result.Kind != tseprovider.KindOK {
		return tseprovider.Health{Warnings: warns}, o.Result
	}
	_, inFailedMode := p.store.Get(FailedModeKey)
	return tseprovider.Health{Registered: true, Usable: !p.credRejected && !inFailedMode, Warnings: warns}, o.Result
}

// Format keeps the credential out of any fmt output of a Provider: fmt cannot
// call Secret's methods on unexported fields, so the Provider prints itself.
func (p Provider) Format(f fmt.State, _ rune) {
	fmt.Fprintf(f, "fiskaltrust.Provider{env=%s, credential=[redacted]}", p.cfg.Environment)
}
