// Package ftstub is a TEST-ONLY, in-process stand-in for the fiskaltrust
// PosSystem API v2 (/echo, /sign), derived by hand from the swagger pinned in
// ../api.go. It is imported only from _test.go files; it makes no network
// call, needs no account and signs nothing real. Its marker string is
// grepped for in the release wasm by scripts/check-no-fake-provider.sh, and
// the import-graph check denies this package.
//
// What it models: header validation (401/400), idempotency by x-operation-id
// (same id + same body -> 200 original; same id + different body -> 409 [U]
// the swagger names no status for this), failed mode (every sign answers
// ftState 0x2 until a zero receipt), and a German-shaped response.
//
// [U] The German response shape here is the design's reading of the swagger's
// SignatureType table, NOT an observed fiskaltrust answer (the swagger has
// only an Austrian example).
package ftstub

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
)

// Marker is in every signature the stub produces.
const Marker = "UT-FT-STUB-NO-REAL-SIGNATURE"

const (
	fixedTime = "2026-01-01T00:00:00Z"
	serial    = "FT-STUB-TSE-0001"
	algorithm = "ecdsa-plain-SHA384"
)

// Reply is a scripted one-shot answer (consumed in order, before any logic).
type Reply struct {
	Status int
	Body   []byte
	Err    error
}

type cached struct {
	hash [32]byte
	body []byte
}

// Stub implements fiskaltrust.Doer.
type Stub struct {
	mu         sync.Mutex
	box        string
	token      fiskaltrust.Secret
	reqs       []fiskaltrust.Request
	script     []Reply
	seen       map[string]cached
	nextTx     int64
	failedMode bool
	lateMode   bool // after a failed receipt: every answer has state 0x8 until a zero receipt (sandbox, 2026-12-27)
	outOfSvc   bool // queue never started: every sign answers 0x01 until an initial-operation receipt
	noHeal     bool // the initial-operation receipt does not start the queue
	NullEchoes int  // /echo calls whose Message was null (a client bug)
}

// New returns a stub that accepts exactly this CashBox id and token.
func New(cashBoxID, token string) *Stub {
	return &Stub{box: cashBoxID, token: fiskaltrust.NewSecret(token), seen: map[string]cached{}, nextTx: 1}
}

// Next queues one scripted reply.
func (s *Stub) Next(r Reply) { s.mu.Lock(); s.script = append(s.script, r); s.mu.Unlock() }

// SetFailedMode makes every non-zero sign answer ftState 0x2 until a zero
// receipt arrives.
func (s *Stub) SetFailedMode(on bool) { s.mu.Lock(); s.failedMode = on; s.mu.Unlock() }

// SetOutOfService models a fresh sandbox queue that never got its
// initial-operation receipt: every /sign answers ftState 0x4445000000000001
// with only a "SANDBOX" placeholder signature (no TSE evidence) until a
// receipt with case ReceiptCaseInitialOperation arrives.
func (s *Stub) SetOutOfService(on bool) { s.mu.Lock(); s.outOfSvc = on; s.mu.Unlock() }

// SetInitDoesNotHeal makes the initial-operation receipt answer 201 but leave
// the queue out of service.
func (s *Stub) SetInitDoesNotHeal(on bool) { s.mu.Lock(); s.noHeal = on; s.mu.Unlock() }

// Requests returns every request received, in order.
func (s *Stub) Requests() []fiskaltrust.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]fiskaltrust.Request(nil), s.reqs...)
}

// Do implements fiskaltrust.Doer.
func (s *Stub) Do(req fiskaltrust.Request) (fiskaltrust.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, req)
	if len(s.script) > 0 {
		r := s.script[0]
		s.script = s.script[1:]
		if r.Err != nil {
			return fiskaltrust.Response{}, r.Err
		}
		return fiskaltrust.Response{Status: r.Status, Body: r.Body}, nil
	}
	if req.Header[fiskaltrust.HeaderCashBoxID] != s.box || req.Token.Reveal() != s.token.Reveal() {
		// hostile on purpose: a careless client would copy this into a Reason
		return resp(401, Problem(401, "Unauthorized", "", "access token "+req.Token.Reveal()+" is not valid")), nil
	}
	if req.Header[fiskaltrust.HeaderPosSystemID] == "" {
		return resp(400, Problem(400, "Bad request", "", "header x-possystem-id is required")), nil
	}
	op := req.Header[fiskaltrust.HeaderOperationID]
	if op == "" {
		return resp(400, Problem(400, "Bad request", "", "header x-operation-id is required")), nil
	}
	hash := sha256.Sum256(req.Body)
	if c, ok := s.seen[op]; ok {
		if c.hash != hash {
			return resp(409, Problem(409, "Conflict", "", "operation id already used with a different request")), nil
		}
		return resp(200, c.body), nil
	}
	var out fiskaltrust.Response
	switch {
	case strings.HasSuffix(req.URL, fiskaltrust.PathEcho):
		out = s.echo(req.Body)
	case strings.HasSuffix(req.URL, fiskaltrust.PathSign):
		out = s.sign(req.Body)
	default:
		return resp(404, nil), nil
	}
	if out.Status == 200 || out.Status == 201 {
		s.seen[op] = cached{hash: hash, body: out.Body}
	}
	return out, nil
}

func resp(status int, body []byte) fiskaltrust.Response {
	return fiskaltrust.Response{Status: status, Body: body}
}

func (s *Stub) echo(body []byte) fiskaltrust.Response {
	var m struct{ Message *string }
	if err := json.Unmarshal(body, &m); err != nil {
		return resp(400, Problem(400, "Bad request", "", "body is not JSON"))
	}
	if m.Message == nil {
		s.NullEchoes++ // real cloud: forces a config reset. Never do this.
		return resp(200, []byte(`{}`))
	}
	b, _ := json.Marshal(fiskaltrust.EchoMessage{Message: *m.Message})
	return resp(200, b)
}

func (s *Stub) sign(body []byte) fiskaltrust.Response {
	var rr struct {
		FtReceiptCase      uint64 `json:"ftReceiptCase"`
		CbReceiptReference string `json:"cbReceiptReference"`
	}
	if err := json.Unmarshal(body, &rr); err != nil {
		return resp(400, Problem(400, "Bad request", "", "body is not a ReceiptRequest"))
	}
	// A queue that never ran, or was stopped, answers a zero receipt with the same
	// state too; unverified against the real service.
	if rr.FtReceiptCase == fiskaltrust.ReceiptCaseZero && !s.outOfSvc {
		s.failedMode, s.lateMode = false, false
		return resp(201, WithRef(Receipt(0x4445_2000_0000_0000, nil), rr.CbReceiptReference))
	}
	if rr.FtReceiptCase == fiskaltrust.ReceiptCaseInitialOperation {
		if s.outOfSvc && !s.noHeal {
			s.outOfSvc = false
		}
		if s.outOfSvc {
			return resp(201, WithRef(outOfServiceResponse(), rr.CbReceiptReference))
		}
		return resp(201, WithRef(Receipt(0x4445_2000_0000_0000, nil), rr.CbReceiptReference))
	}
	if s.outOfSvc {
		return resp(201, WithRef(outOfServiceResponse(), rr.CbReceiptReference))
	}
	if s.failedMode {
		return resp(201, WithRef(DEResponse(0x4445_2000_0000_0002), rr.CbReceiptReference))
	}
	if rr.FtReceiptCase&0x1_0000 != 0 {
		s.lateMode = true
		return resp(201, WithRef(receipt(0x4445_2000_0000_0008, nil), rr.CbReceiptReference))
	}
	state := uint64(0x4445_2000_0000_0000)
	if s.lateMode {
		state |= 0x8
	}
	tx := s.nextTx
	s.nextTx++
	return resp(201, WithRef(receipt(state, deSignatures(tx)), rr.CbReceiptReference))
}

// outOfServiceResponse is the observed shape of a never-started sandbox
// queue: state 0x4445000000000001 and one "SANDBOX" placeholder signature.
func outOfServiceResponse() []byte {
	return receipt(0x4445_0000_0000_0001, []fiskaltrust.SignatureItem{
		{FtSignatureFormat: 1, FtSignatureType: 0x4445_2000_0000_0000, Caption: "SANDBOX", Data: "SANDBOX"},
	})
}

// Problem builds an application/problem+json body (schema ProblemDetails).
func Problem(status int, title, code, detail string) []byte {
	b, _ := json.Marshal(fiskaltrust.ProblemDetails{Status: status, Title: title, Code: code, Detail: detail})
	return b
}

// WithRef rewrites the cbReceiptReference mirror of a ReceiptResponse body.
func WithRef(body []byte, ref string) []byte {
	var rr fiskaltrust.ReceiptResponse
	if json.Unmarshal(body, &rr) != nil {
		return body
	}
	rr.CbReceiptReference = ref
	b, _ := json.Marshal(rr)
	return b
}

// ProblemErrors builds a ProblemDetails body with an ASP.NET-style errors map.
func ProblemErrors(status int, title string, errs map[string][]string) []byte {
	b, _ := json.Marshal(fiskaltrust.ProblemDetails{Status: status, Title: title, Errors: errs})
	return b
}

// Receipt builds a ReceiptResponse body with the given state and signatures.
func Receipt(state uint64, sigs []fiskaltrust.SignatureItem) []byte { return receipt(state, sigs) }

func receipt(state uint64, sigs []fiskaltrust.SignatureItem) []byte {
	if sigs == nil {
		sigs = []fiskaltrust.SignatureItem{}
	}
	b, _ := json.Marshal(fiskaltrust.ReceiptResponse{
		FtQueueID: "22222222-2222-4222-8222-222222222222", FtQueueItemID: "33333333-3333-4333-8333-333333333333",
		FtQueueRow: 1, FtCashBoxIdentification: "ftSTUB", FtReceiptIdentification: "ft1#1",
		FtReceiptMoment: fixedTime, FtSignatures: sigs, FtState: &state,
		FtCashBoxID: "11111111-2222-4333-8444-555555555555", CbReceiptReference: "R-1",
	})
	return b
}

func qr(tx int64) string {
	return fmt.Sprintf("V0;FT-STUB-KASSE;Kassenbeleg-V1;Beleg^0.00_0.00_0.00_0.00_0.00^0.00:Bar;%d;%d;%s;%s;%s;%s-%d;%s;STUB-PUBKEY", tx, 2*tx, fixedTime, fixedTime, algorithm, Marker, tx, "unixTime")
}

func deSignatures(tx int64) []fiskaltrust.SignatureItem {
	t := func(typ uint64, caption, data string) fiskaltrust.SignatureItem {
		return fiskaltrust.SignatureItem{FtSignatureFormat: 1, FtSignatureType: typ, Caption: caption, Data: data}
	}
	return []fiskaltrust.SignatureItem{
		{FtSignatureFormat: 3, FtSignatureType: fiskaltrust.SigTypeKassenSichV, Caption: "QR-Code", Data: qr(tx)},
		t(fiskaltrust.SigTypeTxNumber, "Transaktionsnummer", fmt.Sprint(tx)),
		t(fiskaltrust.SigTypeSigCounter, "Signaturzaehler", fmt.Sprint(2*tx)),
		t(fiskaltrust.SigTypeStartTime, "Start", fixedTime),
		t(fiskaltrust.SigTypeLogTime, "Log time", fixedTime),
		t(fiskaltrust.SigTypeAlgorithm, "Algorithm", algorithm),
		t(fiskaltrust.SigTypeSignature, "Signatur", fmt.Sprintf("%s-%d", Marker, tx)),
		t(fiskaltrust.SigTypePublicKey, "Public key", "STUB-PUBKEY"),
		t(fiskaltrust.SigTypeTSESerial, "TSE serial", serial),
	}
}

// DEResponse is a German-shaped answer for transaction 1 with the given state.
func DEResponse(state uint64) []byte { return receipt(state, deSignatures(1)) }

// DEResponseWithout is DEResponse minus the signature item of type typ.
func DEResponseWithout(state, typ uint64) []byte {
	var keep []fiskaltrust.SignatureItem
	for _, s := range deSignatures(1) {
		if s.FtSignatureType != typ {
			keep = append(keep, s)
		}
	}
	return receipt(state, keep)
}

// DEResponseWith is DEResponse (state 0) with the Data of type typ replaced.
func DEResponseWith(typ uint64, data string) []byte {
	sigs := deSignatures(1)
	for i := range sigs {
		if sigs[i].FtSignatureType == typ {
			sigs[i].Data = data
		}
	}
	return receipt(0x4445_2000_0000_0000, sigs)
}

// DEResponseAnd is DEResponse (state 0) plus one signature item.
func DEResponseAnd(typ uint64, data string) []byte {
	return receipt(0x4445_2000_0000_0000, append(deSignatures(1), fiskaltrust.SignatureItem{FtSignatureFormat: 1, FtSignatureType: typ, Data: data}))
}

// WantEvidence is the Evidence the adapter must return for stub transaction tx.
func WantEvidence(tx int64) tseprovider.Evidence {
	return tseprovider.Evidence{
		TransactionNumber: tx, SignatureCounter: 2 * tx,
		StartTime: fixedTime, LogTime: fixedTime,
		Signature: fmt.Sprintf("%s-%d", Marker, tx), SignatureAlgorithm: algorithm,
		SerialNumber: serial, QRCodeData: qr(tx),
	}
}

// WithoutField deletes one top-level field from a JSON object body.
func WithoutField(body []byte, field string) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	delete(m, field)
	b, _ := json.Marshal(m)
	return b
}

// DEResponseManyItems is a healthy answer with n extra signature items.
func DEResponseManyItems(n int) []byte {
	sigs := deSignatures(1)
	for i := 0; i < n; i++ {
		sigs = append(sigs, fiskaltrust.SignatureItem{FtSignatureFormat: 1, FtSignatureType: 0x4445_2000_0000_0099, Data: "x"})
	}
	return receipt(0x4445_2000_0000_0000, sigs)
}

// DEResponseWithExtra is a healthy answer plus one extra, unread signature item
// of type typ whose Data is n bytes.
func DEResponseWithExtra(typ uint64, n int) []byte {
	sigs := append(deSignatures(1), fiskaltrust.SignatureItem{FtSignatureFormat: 1, FtSignatureType: typ, Data: strings.Repeat("p", n)})
	return receipt(0x4445_2000_0000_0000, sigs)
}
