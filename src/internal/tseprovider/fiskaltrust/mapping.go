package fiskaltrust

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// Outcome is the mapped result of one HTTP answer.
type Outcome struct {
	Result   tseprovider.Result
	Evidence tseprovider.Evidence // set only when Result is OK
	Warning  string               // Health warning code, "" = none
	// FailedMode: the answer says fiskaltrust is in failed mode (sets the
	// non-secret ft.failed_mode_since flag).
	FailedMode bool
	// QueueStopped: the global state flags are EXACTLY 0x01 (out of service,
	// a queue that never got its initial-operation receipt). Combined flags
	// (0x03, 0x09, ...) are never "stopped" here.
	QueueStopped bool
	// Reached: the request was processed by fiskaltrust (a decoded 200/201).
	// MapInit also counts a 409 (the operation id was already used).
	// False for transport errors and every other HTTP status.
	Reached bool
	// CredentialRejected: 401/403, Health.Usable becomes false.
	CredentialRejected bool
}

func unreachable(reason, warning string) Outcome {
	return Outcome{Result: tseprovider.Fail(tseprovider.KindUnreachable, reason), Warning: warning}
}

// mapHTTP maps every non-success transport/HTTP outcome shared by /sign and
// /echo. handled=false means status is a success (200/201) the caller decodes.
//
// transportErr != nil: host/DNS/TLS/timeout (the Doer's error text is dropped).
func mapHTTP(status int, body []byte, transportErr error, allowContent bool) (o Outcome, handled bool) {
	if transportErr != nil {
		return unreachable("ft_transport", ""), true
	}
	switch {
	case status == 200 || status == 201:
		return Outcome{}, false
	case status == 401 || status == 403:
		o := unreachable("ft_auth", "credential_rejected")
		o.CredentialRejected = true
		return o, true
	case status == 400:
		if allowContent && isContentProblem(body) {
			// the ONLY cannot-sign: fiskaltrust refuses this sale's content
			// (ADR-0136 refuse + reverse). Never for network/auth/device.
			return Outcome{Result: tseprovider.Fail(tseprovider.KindCannotSign, "ft_rejected_content")}, true
		}
		return unreachable("ft_bad_request", "config"), true
	case status == 409:
		return unreachable("ft_operation_conflict", ""), true
	case status == 422:
		return unreachable("ft_http_other", ""), true
	case status >= 500 && status <= 599:
		return unreachable("ft_http_5xx", ""), true
	}
	return unreachable("ft_http_other", ""), true
}

// contentKeyPrefixes are the (lower-case) key prefixes of a structured
// ProblemDetails.errors map that address a sale-content field.
var contentKeyPrefixes = []string{"cbchargeitems", "cbpayitems", "chargeitems", "payitems"}

// isContentProblem is true ONLY for a 400 whose ProblemDetails carries a
// structured ASP.NET-style `errors` map that is non-empty and where EVERY key
// addresses a sale-content field (ChargeItems/PayItems paths, by key prefix,
// case-insensitive). No title/detail/code text is ever matched: a rate limit,
// an operation-id reuse (which can mean the first request DID sign), a queue
// not started or a config fault must never refuse and reverse a sale
// (ADR-0136). [U] whether the real cloud ever answers this shape; until the
// sandbox run settles it, everything else is unreachable ft_bad_request.
func isContentProblem(body []byte) bool {
	if len(body) > maxBodyBytes {
		return false
	}
	var pd ProblemDetails
	if err := json.Unmarshal(body, &pd); err != nil || len(pd.Errors) == 0 {
		return false
	}
	for key, msgs := range pd.Errors {
		if len(msgs) == 0 {
			return false // a key without a message is not a field-level refusal
		}
		k := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(key, "$."), "$"))
		ok := false
		for _, p := range contentKeyPrefixes {
			// path boundary: the prefix is the whole key or is followed by '[' or '.'
			if k == p || (strings.HasPrefix(k, p) && (k[len(p)] == '[' || k[len(p)] == '.')) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// Bounds on everything read from a response (a hostile or broken proxy must
// not push megabytes into Evidence). Over any bound -> ft_evidence_missing.
const (
	maxBodyBytes  = 256 << 10
	maxSignatures = 64
	maxDataBytes  = 2048 // signature, public key
	maxShortBytes = 128  // algorithm, serial, ids, times
	expectCountry = 0x4445
)

// MapSign maps a /sign answer for the sale whose cbReceiptReference is ref. A
// 200/201 is ok only when the response is a well-formed German answer for THIS
// receipt (see decodeReceipt), the global state flags are 0 AND the TSE
// evidence parses; nothing is fabricated.
func MapSign(status int, body []byte, transportErr error, ref string) Outcome {
	if o, handled := mapHTTP(status, body, transportErr, true); handled {
		return o
	}
	rr, ok := decodeReceipt(body, ref)
	if !ok {
		return unreachable("ft_evidence_missing", "")
	}
	if lateModeOnly(*rr.FtState) {
		if ev, ok := parseEvidence(rr.FtSignatures); ok { // signed all the same
			return Outcome{Result: tseprovider.OK(), Evidence: ev, Reached: true, FailedMode: true}
		}
	}
	if reason, warning := ClassifyState(*rr.FtState); reason != "" {
		o := unreachable(reason, warning)
		o.FailedMode = reason == "ft_failed_mode"
		o.QueueStopped = *rr.FtState&ftStateGlobalMask == 0x01
		o.Reached = true
		return o
	}
	ev, ok := parseEvidence(rr.FtSignatures)
	if !ok {
		return unreachable("ft_evidence_missing", "")
	}
	return Outcome{Result: tseprovider.OK(), Evidence: ev, Reached: true}
}

// lateModeOnly: the queue works, and waits for the zero receipt that ends the
// mode a failed receipt started.
func lateModeOnly(state uint64) bool { return state&ftStateGlobalMask == 0x08 }

// MapRecorded maps the answer to a receipt whose signature the till does not
// need. A failed receipt starts the late mode, and every receipt until its end
// has that state, so it counts as recorded. This holds for a day closing and a
// cash movement too: the provider has the record, and what signatures it sent
// are kept (contract fiscal.record.ask, "receipts").
func MapRecorded(status int, body []byte, transportErr error, ref string) Outcome {
	o := MapZero(status, body, transportErr, ref)
	if rr, ok := decodeReceipt(body, ref); ok && o.Reached && lateModeOnly(*rr.FtState) {
		return Outcome{Result: tseprovider.OK(), Reached: true, FailedMode: true}
	}
	return o
}

// MapZero maps the answer to a zero (recovery) receipt: same HTTP and state
// table (a 400 is never cannot-sign: a zero receipt is not a sale), and ok
// needs a well-formed German answer for this reference with healthy state
// flags. [U] whether the DE response to a zero receipt carries TSE evidence is
// unknown; nothing of it is printed.
func MapZero(status int, body []byte, transportErr error, ref string) Outcome {
	if o, handled := mapHTTP(status, body, transportErr, false); handled {
		return o
	}
	rr, ok := decodeReceipt(body, ref)
	if !ok {
		return unreachable("ft_evidence_missing", "")
	}
	if reason, warning := ClassifyState(*rr.FtState); reason != "" {
		o := unreachable(reason, warning)
		o.FailedMode = reason == "ft_failed_mode"
		o.QueueStopped = *rr.FtState&ftStateGlobalMask == 0x01
		o.Reached = true
		return o
	}
	return Outcome{Result: tseprovider.OK(), Reached: true}
}

// MapInit maps the answer to an initial-operation receipt: like MapZero, but
// Reached is also true for a 409 (the fixed operation id was used before, so
// an earlier send was processed). 422, 401, 5xx and an undecodable 200/201 are
// NOT reached.
func MapInit(status int, body []byte, transportErr error, ref string) Outcome {
	o := MapZero(status, body, transportErr, ref)
	if transportErr == nil && status == 409 {
		o.Reached = true
	}
	return o
}

// MapEcho maps an /echo answer; the 200 must echo exactly the sent message.
func MapEcho(status int, body []byte, transportErr error, sent string) Outcome {
	if o, handled := mapHTTP(status, body, transportErr, false); handled {
		return o
	}
	var e EchoMessage
	if len(body) > maxBodyBytes || json.Unmarshal(body, &e) != nil || e.Message != sent {
		return unreachable("ft_echo_mismatch", "")
	}
	return Outcome{Result: tseprovider.OK()}
}

// decodeReceipt decodes a 200/201 body and insists it is a German answer for
// the receipt we sent: ftState present (a missing field must not read as
// "healthy"), country 0x4445, a queue item id, and cbReceiptReference
// mirroring ref (a proxy's empty 200, an Austrian queue or another receipt's
// answer is never this sale's evidence).
func decodeReceipt(body []byte, ref string) (ReceiptResponse, bool) {
	var rr ReceiptResponse
	if len(body) > maxBodyBytes || json.Unmarshal(body, &rr) != nil {
		return rr, false
	}
	if rr.FtState == nil || *rr.FtState>>48 != expectCountry ||
		rr.FtQueueItemID == "" || len(rr.FtQueueItemID) > maxShortBytes ||
		rr.CbReceiptReference != ref || len(rr.FtSignatures) > maxSignatures {
		return rr, false
	}
	return rr, true
}

var readLimit = map[uint64]int{
	SigTypeTxNumber: maxShortBytes, SigTypeSigCounter: maxShortBytes, SigTypeStartTime: maxShortBytes,
	SigTypeLogTime: maxShortBytes, SigTypeAlgorithm: maxShortBytes, SigTypeTSESerial: maxShortBytes,
	SigTypeSignature: maxDataBytes,
}

// parseEvidence reads the German TSE evidence from ftSignatures by
// ftSignatureType [swagger SignatureType]. Required: transaction number,
// signature counter, log time, algorithm, signature. Optional: start time,
// TSE serial, QR (a field that is absent stays empty: never invented).
// ClientID is not in the response [U]. Times must be RFC 3339 [U format];
// an unparseable required value means "no usable evidence".
func parseEvidence(sigs []SignatureItem) (tseprovider.Evidence, bool) {
	var ev tseprovider.Evidence
	have := map[uint64]bool{}
	for _, s := range sigs {
		s.FtSignatureType = normSigType(s.FtSignatureType)
		// bound only the fields we read; any other item is ignored whatever its
		// size (the body cap and the item-count cap already bound them)
		if limit, read := readLimit[s.FtSignatureType]; read && len(s.Data) > limit {
			return tseprovider.Evidence{}, false
		}
		switch {
		case s.FtSignatureType == SigTypeKassenSichV && s.FtSignatureFormat&sigFormatMask == sigFormatQRCode:
			// over-bound QR is dropped (never truncated): the QR is optional evidence
			if s.Data != "" && len(s.Data) <= fiscalsign.ReceiptQRMaxBytes {
				ev.QRCodeData = s.Data // verbatim; over-bound is dropped, never truncated
			}
		case s.FtSignatureType == SigTypeTxNumber:
			n, err := strconv.ParseInt(strings.TrimSpace(s.Data), 10, 64)
			if err != nil || n < 0 {
				return tseprovider.Evidence{}, false
			}
			ev.TransactionNumber, have[s.FtSignatureType] = n, true
		case s.FtSignatureType == SigTypeSigCounter:
			n, err := strconv.ParseInt(strings.TrimSpace(s.Data), 10, 64)
			if err != nil || n < 0 {
				return tseprovider.Evidence{}, false
			}
			ev.SignatureCounter, have[s.FtSignatureType] = n, true
		case s.FtSignatureType == SigTypeStartTime:
			t, ok := rfc3339(s.Data)
			if !ok {
				return tseprovider.Evidence{}, false
			}
			ev.StartTime = t
		case s.FtSignatureType == SigTypeActionStart:
			// extra: one that is missing or unreadable never costs the signature
			if len(s.Data) <= maxShortBytes {
				ev.ActionStart, _ = rfc3339(s.Data)
			}
		case s.FtSignatureType == SigTypeLogTime:
			t, ok := rfc3339(s.Data)
			if !ok {
				return tseprovider.Evidence{}, false
			}
			ev.LogTime, have[s.FtSignatureType] = t, true
		case s.FtSignatureType == SigTypeAlgorithm && strings.TrimSpace(s.Data) != "":
			ev.SignatureAlgorithm, have[s.FtSignatureType] = strings.TrimSpace(s.Data), true
		case s.FtSignatureType == SigTypeSignature && s.Data != "":
			ev.Signature, have[s.FtSignatureType] = s.Data, true
		case s.FtSignatureType == SigTypeTSESerial:
			ev.SerialNumber = strings.TrimSpace(s.Data)
		}
	}
	for _, t := range []uint64{SigTypeTxNumber, SigTypeSigCounter, SigTypeLogTime, SigTypeAlgorithm, SigTypeSignature} {
		if !have[t] {
			return tseprovider.Evidence{}, false
		}
	}
	return ev, true
}

// normSigType maps the swagger-derived spelling of a TSE evidence type
// (0x4445_2000_0010_00NN) onto the one the real sandbox answers with
// (0x4445_2000_0000_00NN, run of 2026-12-10), so either reads as the same field.
func normSigType(t uint64) uint64 {
	const swaggerPrefix, realPrefix = 0x4445_2000_0010_0000, 0x4445_2000_0000_0000
	if t&^0xFFFF == swaggerPrefix {
		return realPrefix | t&0xFFFF
	}
	return t
}

func rfc3339(s string) (string, bool) {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	return t.UTC().Format(time.RFC3339), true
}

// EvidenceShape describes a /sign answer's STRUCTURE for the log when MapSign
// refused it as ft_evidence_missing: which of the decodeReceipt checks held and
// what kind of signature items came back. It never prints a body, an id, the
// reference or any Data (only the length of each item), so it is safe in a log
// line. Added after the first real sandbox answer was refused with no way to
// see why (2026-12-10).
func EvidenceShape(body []byte, ref string) string {
	var rr ReceiptResponse
	if len(body) > maxBodyBytes {
		return "json=false too_large=true"
	}
	if err := json.Unmarshal(body, &rr); err != nil {
		return "json=false"
	}
	var b strings.Builder
	b.WriteString("json=true ")
	if rr.FtState == nil {
		b.WriteString("state=absent country_ok=false")
	} else {
		fmt.Fprintf(&b, "state=0x%016x country_ok=%t", *rr.FtState, *rr.FtState>>48 == expectCountry)
	}
	fmt.Fprintf(&b, " item_id=%t ref_match=%t sigs=%d", rr.FtQueueItemID != "" && len(rr.FtQueueItemID) <= maxShortBytes, rr.CbReceiptReference == ref, len(rr.FtSignatures))
	for i, s := range rr.FtSignatures {
		if i >= 32 {
			b.WriteString(" ...")
			break
		}
		fmt.Fprintf(&b, " [type=0x%x fmt=0x%x len=%d]", s.FtSignatureType, s.FtSignatureFormat, len(s.Data))
	}
	return b.String()
}
