package fiskaltrust

import (
	"crypto/sha1" //nolint:gosec // RFC 4122 UUIDv5 is defined over SHA-1; not a security use
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// Secret is a credential that cannot be printed by any route. The value lives
// behind an unexported pointer, so reflection-based printing (fmt of a struct
// that holds it in an unexported field, %v %+v %#v %x %d, log.Println, a
// copied struct) shows an address, never the text; value-receiver methods
// redact direct use and JSON. Reveal is the single way out, for the header.
type Secret struct{ p *string }

// NewSecret wraps s.
func NewSecret(s string) Secret { return Secret{p: &s} }

// Reveal returns the value. Call it only where it goes into a header.
func (s Secret) Reveal() string {
	if s.p == nil {
		return ""
	}
	return *s.p
}

func (Secret) String() string               { return "[redacted]" }
func (Secret) GoString() string             { return "[redacted]" }
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }
func (Secret) MarshalText() ([]byte, error) { return []byte("[redacted]"), nil }
func (Secret) Format(f fmt.State, _ rune)   { _, _ = f.Write([]byte("[redacted]")) }

// Request is one HTTP call the adapter wants made. The adapter never opens a
// socket: the Doer does (wasm http_request wrapper in the wiring card; ftstub
// in tests). Header carries the secret token: a Doer must not log it.
type Request struct {
	Method string
	URL    string
	Header map[string]string // non-secret headers
	// Token is the access token. The Doer sends it as the x-cashbox-accesstoken
	// header (Token.Reveal()); it is kept out of Header so no print or JSON of a
	// Request can show it.
	Token Secret
	Body  []byte
}

// MarshalJSON omits the token and the body.
func (r Request) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Method string            `json:"method"`
		URL    string            `json:"url"`
		Header map[string]string `json:"header"`
	}{r.Method, r.URL, r.Header})
}

// Response is the HTTP answer. A transport failure is the Doer's error
// instead (any error, ErrTimeout for a timeout).
type Response struct {
	Status int
	Body   []byte
}

// Doer performs one request.
type Doer interface {
	Do(Request) (Response, error)
}

// ErrTimeout is what a Doer returns for a timeout. The adapter treats every
// Doer error the same (ft_transport) and never copies its text anywhere.
var ErrTimeout = errors.New("fiskaltrust: timeout")

// Environments.
const (
	EnvSandbox    = "sandbox"
	EnvProduction = "production"
)

// The hosts the manifest grants, only as provider_permissions.fiskaltrust
// (ut-docs#7838, #8920). The till opens one at a time: the sandbox host in
// environment sandbox, the production host in environment production for a
// live shop with the switch on.
const (
	SandboxHost    = "possystem-api-sandbox.fiskaltrust.eu"
	ProductionHost = "possystem-api.fiskaltrust.eu"

	// The hosts that give out the export files (journal.go), opened by the till
	// under the same rule.
	SandboxExportHost    = "cloudcashbox-sandbox.fiskaltrust.de"
	ProductionExportHost = "cloudcashbox.fiskaltrust.de"
)

// SandboxPosSystemID is our sandbox PosSystemId (not a secret). The zero uuid
// is also allowed by the sandbox.
const SandboxPosSystemID = "8071b55d-9487-4402-8d17-c07516de3037"

// Go-live values (ut-docs#8921), one place. ProductionPosSystemID is the id
// fiskaltrust issued to us as PosCreator (not a secret). Returns and
// records open a receipt type in production; the sandbox exports of 2026-12-27
// have shown the format of both. Moments opens the start of the sale, Orders and
// Aborts the orders and cleared baskets: the sandbox run of 2027-01-02 has shown
// all three with requests made by hand; the run through the till is open. Which shop signs for real is not decided here: the till
// opens the production host only for a shop that Universal Till switched on.
const (
	ProductionPosSystemID   = "9051d1ed-2a01-4b70-97d0-b2ee897b6f36"
	ProductionReturnsProven = true
	ProductionRecordsProven = true
	ProductionMomentsProven = false
	ProductionOrdersProven  = false
	ProductionAbortsProven  = false
)

// uuidNamespace is a fixed namespace for our UUIDv5 operation ids.
var uuidNamespace = [16]byte{0x7c, 0x1e, 0x40, 0x55, 0x2a, 0x9b, 0x4d, 0x3e, 0x8f, 0x61, 0x0d, 0xe7, 0x95, 0x57, 0x29, 0x6a}

// uuidV5 is RFC 4122 version 5 over uuidNamespace.
func uuidV5(name string) string {
	h := sha1.New() //nolint:gosec
	h.Write(uuidNamespace[:])
	h.Write([]byte(name))
	s := h.Sum(nil)[:16]
	s[6] = (s[6] & 0x0f) | 0x50
	s[8] = (s[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", s[0:4], s[4:6], s[6:8], s[8:10], s[10:16])
}

// signOperationID is the idempotency key of a sale's signature: one per sale
// id, so a retry (even after a restart) replays the original result and a
// second signature can never be made for the same sale.
func signOperationID(saleID string) string { return uuidV5("sign|" + saleID) }

// zeroOperationID is the key of one recovery receipt, per caller reference.
func zeroOperationID(ref string) string { return uuidV5("zero|" + ref) }

// recordOperationID is the key of one closed day or cash movement.
func recordOperationID(kind, id string) string { return uuidV5("record|" + kind + "|" + id) }

// askOperationID is unique per ask: under an old one fiskaltrust repeats its
// old answer, also an old "not there" (sandbox, 2026-12-27).
func askOperationID(id string, nowUnixNano int64) string {
	return uuidV5("ask|" + id + "|" + strconv.FormatInt(nowUnixNano, 10))
}

// echoOperationID is unique per health check: a replayed echo would return a
// cached answer and prove nothing.
func echoOperationID(nowUnixNano int64) string {
	return uuidV5("echo|" + strconv.FormatInt(nowUnixNano, 10))
}

// payItemID is deterministic per (operation, index) so a replay body is
// byte-identical.
func payItemID(opID string, i int) string { return uuidV5("pay|" + opID + "|" + strconv.Itoa(i)) }

// initOperationID is the idempotency key of a CashBox's initial-operation
// receipt: one per CashBox id AND first-attempt moment. The moment is stored
// on this till, so a replay here sends the identical body under the same id and
// can never start the queue twice; an init another till (or a wiped store)
// already put at fiskaltrust under the CashBox-only id answered 409 "operation
// body does not match" for ever and left the queue stopped (sandbox run 2026-12-06).
func initOperationID(cashBoxID, moment string) string {
	return uuidV5("init|" + initCaseHex() + "|" + cashBoxID + "|" + moment)
}

// retryOperationID keys the ONE re-send of a sale whose first /sign answered
// the stopped queue (no real signature exists under the first id).
func retryOperationID(saleID string) string { return uuidV5("sign-retry|" + saleID) }

// shortID is the first 8 characters of an id, for a readable reference.
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
