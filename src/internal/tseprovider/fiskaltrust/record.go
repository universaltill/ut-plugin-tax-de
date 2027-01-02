package fiskaltrust

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// Record is one event that is not a sale: a closed day, cash put into or taken
// out of the drawer (ut-docs#8927), an order, or a basket that was cleared
// (ut-docs#9086).
type Record struct {
	ID          string // the till's own id; the same id is the same receipt
	Kind        string
	Movement    string // of a cash movement: what moved the cash
	At          time.Time
	AmountMinor int64 // cash movement: positive into the drawer, negative out of it
	RateBP      int   // deposit refund: the VAT rate of the goods

	// Of an order and a cleared basket. Goods taken back are negative.
	Items     []fiscalsign.Item
	StartedAt string // RFC3339, "" when it began with its own time
	FirstID   string // a later record of an order: the order's first record
}

const (
	RecordDayClose = "day_close"
	RecordCash     = "cash_movement"
	RecordOrder    = "order"
	RecordAbort    = "sale_abort"

	MovementSkim          = "skim"           // cash to the safe or the bank: Geldtransit
	MovementFloat         = "float"          // cash put into the drawer: Geldtransit
	MovementDifference    = "difference"     // counted against expected cash: DifferenzSollIst
	MovementPayout        = "payout"         // small purchases from the drawer: Auszahlung
	MovementDepositRefund = "deposit_refund" // PfandRueckzahlung, with the VAT of the goods
	// Any other movement, an adjustment above all, does not say what it is. It
	// is answered as not recorded: a wrong record cannot be corrected.
)

// The cases of fiskaltrust's German pages, read 2026-12-26: "Cash Drawer
// Movements (Kassenlade)", "Type of Receipt: ftReceiptCase" and "Type of
// Service: ftChargeItemCase". A payout is sent without VAT, because the till
// does not ask for the rate of the purchase. [U] until the sandbox run.
const (
	ReceiptCaseCashTransfer = receiptCaseCountryDE | 0x0002
	ReceiptCaseDailyClosing = receiptCaseCountryDE | 0x2011
	// An order becomes process type Bestellung-V1. With the flag 040 the same
	// receipt is an AVBelegabbruch. Sandbox, 2027-01-02.
	ReceiptCaseOrder      = receiptCaseCountryDE | 0x3004
	ReceiptCaseAbort      = ReceiptCaseOrder | 0x0040_0000_0000
	itemCaseGeldtransit   = receiptCaseCountryDE | 0x0091_0000_00A8
	itemCaseDifference    = receiptCaseCountryDE | 0x0095_0000_00A8
	itemCaseAuszahlung    = receiptCaseCountryDE | 0x00A8
	itemCaseDepositRefund = receiptCaseCountryDE | 0x0012_0000 // plus the VAT digit
)

// MaySendDepositRefund: fiskaltrust writes that "the POS System API does not
// process returnable charge items as described [...] yet. Support is pending."
// (German ftChargeItemCase page, read 2026-12-26). So only the sandbox gets one
// until a test there shows the right record.
func MaySendDepositRefund(environment string) bool { return environment == EnvSandbox }

// mayRecord reports whether this account gets records of that kind. Each kind
// opens in production on its own proof.
func (p *Provider) mayRecord(kind string) bool {
	switch {
	case p.cfg.Environment == EnvSandbox:
		return true
	case kind == RecordOrder:
		return p.cfg.AllowProductionOrders
	case kind == RecordAbort:
		return p.cfg.AllowProductionAborts
	}
	return p.cfg.AllowProductionRecords
}

// cashMovement is the item that says why the cash moved; ok is false when this
// movement cannot be told apart.
func (p *Provider) cashMovement(rec Record) (receiptCase uint64, item ChargeItem, ok bool) {
	item = ChargeItem{Quantity: "1", Amount: json.Number(fiscalsign.MinorToDecimalString(rec.AmountMinor)), VATRate: "0"}
	switch {
	case rec.Movement == MovementSkim && rec.AmountMinor != 0:
		item.Description, item.FtChargeItemCase = "Cash to safe or bank", itemCaseGeldtransit
	case rec.Movement == MovementFloat && rec.AmountMinor > 0:
		item.Description, item.FtChargeItemCase = "Cash put into the drawer", itemCaseGeldtransit
	case rec.Movement == MovementDifference && rec.AmountMinor != 0:
		item.Description, item.FtChargeItemCase = "Cash count difference", itemCaseDifference
	case rec.Movement == MovementPayout && rec.AmountMinor < 0:
		item.Description, item.FtChargeItemCase = "Cash paid out", itemCaseAuszahlung
	case rec.Movement == MovementDepositRefund && rec.AmountMinor < 0 && rec.RateBP > 0 && MaySendDepositRefund(p.cfg.Environment):
		bucket, known := fiscalsign.VATRateBucket(rec.RateBP)
		if !known {
			return 0, item, false
		}
		r := vatRate[bucket]
		item.Quantity, item.Description, item.VATRate, item.FtChargeItemCase = "-1", "Deposit refund", r.pct, itemCaseDepositRefund|r.nibble
		return ReceiptCasePOS, item, true
	default:
		return 0, item, false
	}
	return ReceiptCaseCashTransfer, item, true
}

// Record sends one such event. The operation id comes from the till's id, so
// sending it again after a lost answer is the same request. OK means that
// fiskaltrust answered with healthy state flags; it claims no signature.
func (p *Provider) Record(rec Record) tseprovider.Result {
	opID := recordOperationID(rec.Kind, rec.ID)
	req, ok := p.recordRequest(rec, opID)
	if goods := rec.Kind == RecordOrder || rec.Kind == RecordAbort; goods && (!ok || !p.mayRecord(rec.Kind)) {
		p.logf("record", tseprovider.NotSupported())
		return tseprovider.NotSupported() // final: the same content fails again
	}
	base, pos, bad, failed := p.precheck()
	if !failed && !p.mayRecord(rec.Kind) {
		bad, failed = tseprovider.Fail(tseprovider.KindUnreachable, "ft_unmapped_record"), true
	}
	if failed {
		p.logf("record", bad)
		return bad
	}
	body, err := json.Marshal(req)
	if !ok || err != nil {
		r := tseprovider.Fail(tseprovider.KindUnreachable, "ft_unmapped_record")
		p.logf("record", r)
		return r
	}
	resp, derr := p.call(base, pos, PathSign, opID, body)
	o := MapRecorded(resp.Status, resp.Body, derr, rec.ID)
	p.noteSign(o)
	p.keep(rec.Kind, rec.ID, resp.Body, o)
	p.logf("record", o.Result)
	return o.Result
}

// recordRequest is the receipt for rec; ok is false when it cannot be one.
func (p *Provider) recordRequest(rec Record, opID string) (req ReceiptRequest, ok bool) {
	req = ReceiptRequest{
		CbReceiptReference: rec.ID,
		CbReceiptMoment:    rec.At.UTC().Format(time.RFC3339),
		CbChargeItems:      []ChargeItem{},
		CbPayItems:         []PayItem{},
	}
	ok = rec.ID != "" && !rec.At.IsZero()
	switch {
	case rec.Kind == RecordDayClose:
		req.FtReceiptCase = ReceiptCaseDailyClosing
	case rec.Kind == RecordCash:
		c, item, known := p.cashMovement(rec)
		ok = ok && known
		req.FtReceiptCase = c
		req.CbChargeItems = []ChargeItem{item}
		req.CbPayItems = []PayItem{{FtPayItemID: payItemID(opID, 0), Description: "Cash", Amount: item.Amount, FtPayItemCase: payItemCaseCash}}
	case rec.Kind == RecordOrder || rec.Kind == RecordAbort:
		req.FtReceiptCase = ReceiptCaseOrder
		if rec.Kind == RecordAbort {
			req.FtReceiptCase = ReceiptCaseAbort
		}
		req.CbPreviousReceiptReference = rec.FirstID
		ok = ok && len(rec.Items) > 0 && len(rec.ID) <= maxField && len(rec.FirstID) <= maxField
		for _, i := range rec.Items {
			c, known := chargeItem(i)
			ok = ok && known && strings.Trim(i.Quantity, "-0.") != ""
			req.CbChargeItems = append(req.CbChargeItems, c)
		}
		p.setMoments(req.CbChargeItems, tseprovider.Sale{Items: rec.Items, StartedAt: rec.StartedAt, Moment: rec.At}, true)
	default:
		ok = false
	}
	return req, ok
}
