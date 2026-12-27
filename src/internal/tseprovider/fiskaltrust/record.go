package fiskaltrust

import (
	"encoding/json"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// Record is one event that is not a sale: a closed day, or cash put into or
// taken out of the drawer (ut-docs#8927).
type Record struct {
	ID          string // the till's own id; the same id is the same receipt
	Kind        string
	Movement    string // of a cash movement: what moved the cash
	At          time.Time
	AmountMinor int64 // cash movement: positive into the drawer, negative out of it
	RateBP      int   // deposit refund: the VAT rate of the goods
}

const (
	RecordDayClose = "day_close"
	RecordCash     = "cash_movement"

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
	itemCaseGeldtransit     = receiptCaseCountryDE | 0x0091_0000_00A8
	itemCaseDifference      = receiptCaseCountryDE | 0x0095_0000_00A8
	itemCaseAuszahlung      = receiptCaseCountryDE | 0x00A8
	itemCaseDepositRefund   = receiptCaseCountryDE | 0x0012_0000 // plus the VAT digit
)

// MaySendDepositRefund: fiskaltrust writes that "the POS System API does not
// process returnable charge items as described [...] yet. Support is pending."
// (German ftChargeItemCase page, read 2026-12-26). So only the sandbox gets one
// until a test there shows the right record.
func MaySendDepositRefund(environment string) bool { return environment == EnvSandbox }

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
	base, pos, bad, failed := p.precheck()
	if !failed && p.cfg.Environment != EnvSandbox && !p.cfg.AllowProductionRecords {
		bad, failed = tseprovider.Fail(tseprovider.KindUnreachable, "ft_unmapped_record"), true
	}
	if failed {
		p.logf("record", bad)
		return bad
	}
	opID := recordOperationID(rec.Kind, rec.ID)
	req, ok := p.recordRequest(rec, opID)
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
	default:
		ok = false
	}
	return req, ok
}
