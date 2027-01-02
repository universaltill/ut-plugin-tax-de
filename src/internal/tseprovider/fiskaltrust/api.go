// Package fiskaltrust is the fiskaltrust cloud CashBox adapter behind the
// provider-neutral tseprovider.Provider contract (ut-docs#7296, epic #7812,
// ADR-0226 D3). It speaks the fiskaltrust PosSystem API v2 (/echo, /sign).
//
// STATUS: proven in the sandbox (exports of 2026-12-27), never called in
// production. No compliance claim: nothing here is a statement that a
// fiskaltrust-signed receipt satisfies KassenSichV.
//
// Rules this package keeps:
//   - the access token is only ever put in the x-cashbox-accesstoken header;
//     it is never in a Reason, a log line, the Store or an Evidence value;
//   - bodies (ours and theirs) are never logged; Reasons are short codes;
//   - a sale is signed under ONE operation id (UUIDv5 of the sale id), so a
//     retry replays the original result and never makes a second signature;
//   - nothing is signed late (ADR-0056). The "failed receipt" flag (receipt-case
//     bit 0x0001_0000) records a sale without a signature; only LateSale sends it,
//     and only to the sandbox until the ADR's amendment is accepted;
//   - nothing is fabricated: a 200/201 without parseable DE evidence is
//     unreachable, never ok.
//
// Open facts are marked [U] (unverified): the swagger has no German response
// example and does not document the DE ftState flags or the DE case values, so
// those are settled only in the owner-supervised sandbox run (#7296 AC4).
package fiskaltrust

import "encoding/json"

// SwaggerSHA256 pins the swagger this file was derived from by hand
// (PosSystem API v2, OpenAPI 3.1.1; the file is untrusted input and is not
// committed, only this pin and testdata/possystem-api-v2.swagger.sha256).
const SwaggerSHA256 = "bb29ada64ace832c42eea587be838ecb8e970f8c06353c0300fda6b948fc5d15"

// Servers [swagger `servers`].
const (
	SandboxBaseURL    = "https://possystem-api-sandbox.fiskaltrust.eu/v2"
	ProductionBaseURL = "https://possystem-api.fiskaltrust.eu/v2"
)

// Header names [swagger components.parameters x-operation-id, x-possystem-id;
// components.securitySchemes CashBoxId, CashBoxAccessToken].
const (
	HeaderCashBoxID   = "x-cashbox-id"
	HeaderAccessToken = "x-cashbox-accesstoken"
	HeaderPosSystemID = "x-possystem-id"
	HeaderOperationID = "x-operation-id"
	PathEcho          = "/echo"
	PathSign          = "/sign"
)

// EchoMessage is the body of POST /echo (inline schema of paths./echo.post
// requestBody and 200 response). Message is a plain string so a null can never
// be produced: null forces a cloud config reset.
type EchoMessage struct {
	Message string `json:"Message"`
}

// ReceiptRequest is schema `ReceiptRequest` (subset: only the fields we set).
type ReceiptRequest struct {
	FtReceiptCase      uint64 `json:"ftReceiptCase"`
	CbReceiptReference string `json:"cbReceiptReference"`
	// CbPreviousReceiptReference is the receipt a return gives back.
	CbPreviousReceiptReference string `json:"cbPreviousReceiptReference,omitempty"`
	CbReceiptMoment            string `json:"cbReceiptMoment"` // UTC, RFC3339
	// CbUser is the till's number for the cashier, never the name (personal data).
	CbUser        string       `json:"cbUser,omitempty"`
	CbChargeItems []ChargeItem `json:"cbChargeItems"` // never null: [] for a zero receipt
	CbPayItems    []PayItem    `json:"cbPayItems"`    // never null
}

// ChargeItem is schema `ChargeItem` (subset). Quantity/Amount/VATRate are
// json.Number so a decimal string from the core is sent verbatim, never
// re-rendered through a float.
type ChargeItem struct {
	Quantity         json.Number `json:"Quantity"`
	Description      string      `json:"Description"`
	Amount           json.Number `json:"Amount"` // gross, total for the line
	VATRate          json.Number `json:"VATRate"`
	FtChargeItemCase uint64      `json:"ftChargeItemCase"` // schema `ChargeItemCase`
	ProductNumber    string      `json:"ProductNumber,omitempty"`
	ProductBarcode   string      `json:"ProductBarcode,omitempty"`
	// Mandatory for the DSFinV-K export of an article ("DSFinV-K Generation").
	ProductGroup string      `json:"ProductGroup,omitempty"`
	Unit         string      `json:"Unit,omitempty"`
	UnitQuantity json.Number `json:"UnitQuantity,omitempty"`
	UnitPrice    json.Number `json:"UnitPrice,omitempty"` // gross
	Moment       string      `json:"Moment,omitempty"`    // UTC, RFC3339: when it was entered (moment.go)
}

// PayItem is schema `PayItemResponse` (the type /sign's cbPayItems uses). The
// schema lists ftPayItemID as required (the swagger's own examples omit it); we
// send a deterministic UUIDv5 so a replay body is byte-identical.
type PayItem struct {
	FtPayItemID   string      `json:"ftPayItemID"`
	Description   string      `json:"Description"`
	Amount        json.Number `json:"Amount"`
	FtPayItemCase uint64      `json:"ftPayItemCase"`
}

// ReceiptResponse is schema `ReceiptResponse` (subset: required fields we
// read plus ftSignatures/ftState). Required in the schema: ftCashBoxIdentification,
// ftQueueId, ftQueueItemId, ftQueueRow, ftReceiptIdentification,
// ftReceiptMoment, ftSignatures, ftState, cbReceiptReference, ftCashBoxID.
// We tolerate absent ones: only ftState and ftSignatures decide the outcome.
type ReceiptResponse struct {
	FtQueueID               string          `json:"ftQueueID,omitempty"`
	FtQueueItemID           string          `json:"ftQueueItemID,omitempty"`
	FtQueueRow              uint64          `json:"ftQueueRow,omitempty"`
	FtCashBoxIdentification string          `json:"ftCashBoxIdentification,omitempty"`
	FtReceiptIdentification string          `json:"ftReceiptIdentification,omitempty"`
	FtReceiptMoment         string          `json:"ftReceiptMoment,omitempty"`
	FtSignatures            []SignatureItem `json:"ftSignatures"`
	FtState                 *uint64         `json:"ftState"` // required by the schema: nil = absent, never "healthy"
	FtCashBoxID             string          `json:"ftCashBoxID,omitempty"`
	CbReceiptReference      string          `json:"cbReceiptReference,omitempty"`
}

// SignatureItem is schema `SignatureItem`; ftSignatureFormat is schema
// `SignatureFormat` (low 16 bits: 3 = QRCode), ftSignatureType schema
// `SignatureType`.
type SignatureItem struct {
	FtSignatureFormat uint64 `json:"ftSignatureFormat"`
	FtSignatureType   uint64 `json:"ftSignatureType"`
	Caption           string `json:"Caption,omitempty"`
	Data              string `json:"Data"`
}

// ProblemDetails is schema `ProblemDetails` (400/401/500 bodies,
// application/problem+json). Only decoded to classify; its text is never
// copied into a Reason or a log (it may echo request data).
type ProblemDetails struct {
	Type   string `json:"type,omitempty"`
	Status int    `json:"status,omitempty"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Code   string `json:"code,omitempty"`
	// Errors is the ASP.NET validation shape (field path -> messages). Not in
	// the swagger's ProblemDetails schema [U]; read only to tell a field-level
	// sale-content rejection from every other 400.
	Errors map[string][]string `json:"errors,omitempty"`
}

// Signature types, Germany [swagger schema `SignatureType` description;
// 0x4445 = 'DE', version 2].
const (
	SigTypeKassenSichV   uint64 = 0x4445_2000_0000_0001 // with format QRCode = the receipt QR
	SigTypeTxNumber      uint64 = 0x4445_2000_0000_0017
	SigTypeSigCounter    uint64 = 0x4445_2000_0000_0018
	SigTypeStartTime     uint64 = 0x4445_2000_0000_0019
	SigTypeLogTime       uint64 = 0x4445_2000_0000_001A
	SigTypeAlgorithm     uint64 = 0x4445_2000_0000_001B
	SigTypeSignature     uint64 = 0x4445_2000_0000_001D
	SigTypePublicKey     uint64 = 0x4445_2000_0000_001E
	SigTypeActionStart   uint64 = 0x4445_2000_0000_001F // <vorgangsbeginn>: when the sale began
	SigTypeTSESerial     uint64 = 0x4445_2000_0000_0023
	sigFormatMask        uint64 = 0xFFFF
	sigFormatQRCode      uint64 = 3
	ftStateGlobalMask    uint64 = 0xFFFF_FFFF
	receiptCaseCountryDE uint64 = 0x4445_2000_0000_0000
)

// Receipt and item cases for Germany. [U] The swagger documents only the
// structure (CCCC_V..._ST/D bytes, example 0xCCCC_2000_0000_2000 = zero
// receipt); the exact DE values below follow the middleware reference as read
// in the design and are verified only in the sandbox run.
const (
	ReceiptCasePOS  = receiptCaseCountryDE | 0x0001 // [U] point-of-sale receipt
	ReceiptCaseZero = receiptCaseCountryDE | 0x2000 // swagger example RequestReceipt_DailyOperation_ZeroReceipt
	// ReceiptCaseInitialOperation is the start receipt of a queue (v2
	// 0x2000_0000_4001 "Start-receipt lifecycle"; DE v0 equivalent
	// 0x4445_0001_0000_0003). Sources: the fiskaltrust migration guide
	// (docs.fiskaltrust.cloud/docs/poscreators/possystem-api/migration-guide-v0-v2)
	// and fiskaltrust/possystemapi-devkit ReceiptCase.cs InitialOperationReceipt0x4001.
	// [U] The pinned swagger itself has NO German example for it: the value is
	// verified only by the owner-supervised sandbox run.
	ReceiptCaseInitialOperation = receiptCaseCountryDE | 0x4001
	chargeItemCaseBase          = receiptCaseCountryDE
	payItemCaseCash             = receiptCaseCountryDE | 0x0001 // swagger example: Cash = 0x2000_0000_0001
	// "Other bank transfer": the German table exports it as "Unbar". 0x2
	// ("Non-cash") would be a stored-value card there. The till does not say
	// which kind of card it was, and DSFinV-K 3.0.1 allows "Unbar" for that.
	payItemCaseNonCash = receiptCaseCountryDE | 0x000B
	payItemCaseVoucher = receiptCaseCountryDE | 0x0006 // multi-purpose only: the till takes no other voucher as payment
	LateSigningFlag    = uint64(0x0001_0000)           // the flag bit of 0x2000_0001_0000 (0x2000_.. is the version nibble); NEVER sent (ADR-0056)
)
