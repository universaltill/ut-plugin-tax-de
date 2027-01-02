// Package tseprovider is the provider-neutral contract for a TSE backend
// (ut-docs#7294, ADR-0226 Decision 3). It is data and types only: no host
// function, no network, no build tag, no "testing" import.
//
// It lives under src/internal so nothing outside src/ can import it; it is
// deliberately not shaped for extraction (ADR-0227 is still Proposed).
//
// Rules every Provider follows:
//   - never persist, log or return a credential;
//   - never answer KindCannotSign for a network, auth or device fault (those
//     are KindUnreachable, ADR-0136): cannot-sign is a refusal of THIS sale;
//   - a not-supported op returns zero values plus NotSupported();
//   - any non-OK Finish returns a zero Evidence (nothing is fabricated).
//
// Today's fiskaly sandbox client in src/main.go is NOT behind this interface
// (deferred by the ADR-0226 2026-11-29 amendment, item 3).
package tseprovider

import (
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
)

// Op is one ADR-0226 Decision 3 operation.
type Op string

const (
	OpStart      Op = "start"
	OpUpdate     Op = "update"
	OpFinish     Op = "finish"
	OpCancel     Op = "cancel"
	OpExport     Op = "export"
	OpStatus     Op = "status"
	OpSyncTime   Op = "sync_time"
	OpRegister   Op = "register"
	OpDeregister Op = "deregister"
)

// Operations returns the 9 operations in the ADR's table order.
func Operations() []Op {
	return []Op{OpStart, OpUpdate, OpFinish, OpCancel, OpExport, OpStatus, OpSyncTime, OpRegister, OpDeregister}
}

// Kind classifies every answer. Only these five exist.
type Kind string

const (
	KindOK              Kind = "ok"
	KindNotSupported    Kind = "not_supported" // internal only, never sent to core
	KindUnreachable     Kind = "unreachable"   // outage, network, auth, device fault
	KindCannotSign      Kind = "cannot-sign"   // a real refusal of THIS sale only
	KindNotThisTerminal Kind = "not-this-terminal"
)

// Valid reports whether k is one of the five kinds.
func (k Kind) Valid() bool {
	switch k {
	case KindOK, KindNotSupported, KindUnreachable, KindCannotSign, KindNotThisTerminal:
		return true
	}
	return false
}

// SignStatus maps a Finish result onto the fiscal.sign.ask status: ok ->
// approved; not_supported -> unreachable (sign nothing); the three failures
// map to the identical fiscalsign constant.
func (k Kind) SignStatus() string {
	switch k {
	case KindOK:
		return fiscalsign.StatusApproved
	case KindCannotSign:
		return fiscalsign.StatusCannotSign
	case KindNotThisTerminal:
		return fiscalsign.StatusNotThisTerminal
	default: // unreachable, not_supported, anything invalid: sign nothing
		return fiscalsign.StatusUnreachable
	}
}

// Result is the outcome of one operation.
type Result struct {
	Kind   Kind
	Reason string // short code ([a-z0-9_], <= 64), never a credential, body or message
}

// OK is a successful result.
func OK() Result { return Result{Kind: KindOK} }

// NotSupported is the answer of an op the provider does not offer.
func NotSupported() Result { return Result{Kind: KindNotSupported} }

// Fail is a failed result of kind k with a short reason code.
func Fail(k Kind, reason string) Result { return Result{Kind: k, Reason: reason} }

// Sale is the provider-neutral sale view (mirrors src/main.go signInput;
// amounts are the fiscalsign decimal strings, never recomputed).
type Sale struct {
	SaleID, SaleType string
	VAT              []fiscalsign.VATAmount
	Payments         []fiscalsign.PaymentAmount
	// VoucherPaid and NotTaxable are parts of Payments and VAT, see
	// fiscalsign.Receipt.
	VoucherPaid, NotTaxable int64
	// Items are the positions behind VAT, for a provider that takes them.
	// Empty: the provider sends the sums.
	Items []fiscalsign.Item
	// Original is the sale a return gives back; nil when unknown.
	Original *fiscalsign.OriginalSale
	// CashierNo is the till's number for the cashier; 0 when unknown.
	CashierNo int64
	// Moment is when the sale happened (UTC). REQUIRED by a provider that signs
	// a request body containing it (fiskaltrust): the zero value is refused
	// (unreachable, nothing sent), because a clock fallback would make a retry a
	// different body under the same operation id. Wiring must always set it.
	Moment time.Time
	// StartedAt is when the first line was entered (RFC3339), as core sent it;
	// "" when unknown. A provider checks it (contract 1.32.0).
	StartedAt string
	// OrderRef is the reference of the first record of the order that this sale
	// pays, "" without one (contract 1.32.0).
	OrderRef string
	// ReceiptRef is the caller's unique receipt reference. Optional: the sale
	// id is used when empty.
	ReceiptRef string
}

// Evidence mirrors fiskalyparse.SignEvidence plus ClientID.
type Evidence struct {
	TransactionNumber, SignatureCounter int64
	StartTime, LogTime                  string // RFC3339
	ActionStart                         string // RFC3339: when the sale began, "" when not told
	Signature, SignatureAlgorithm       string
	SerialNumber, ClientID, QRCodeData  string
}

// ExportRange is an inclusive transaction-number range.
type ExportRange struct{ FromTx, ToTx int64 }

// Export is an export file.
type Export struct {
	Format string
	Data   []byte
}

// Health is a provider's status answer.
type Health struct {
	Registered, Usable bool
	OpenTransactions   int
	SerialNumber       string   // non-secret identity
	Warnings           []string // codes
}

// Capabilities are exactly the ADR-0226 Decision 3 flags plus Supports. Data
// only: nothing branches on them yet and nothing publishes them.
type Capabilities struct {
	NeedsInternet, CanSignOffline bool
	ExportFormats                 []string
	ManagedByUs                   bool
	ExplicitPhases                bool
	LocalComponent                string // "" = none
	MonthlyReceiptCap             int    // 0 = none
	Supports                      []Op   // ops that do not answer KindNotSupported
}

// Provider is the nine operations plus Capabilities.
type Provider interface {
	Capabilities() Capabilities
	Start(saleID string) Result
	Update(sale Sale) Result
	// Finish closes the transaction Start opened for the sale, or does
	// start+finish in one.
	Finish(sale Sale) (Evidence, Result)
	Cancel(saleID string) Result
	Export(r ExportRange) (Export, Result)
	Status() (Health, Result)
	SyncTime(now time.Time) Result
	Register() Result
	Deregister() Result
}
