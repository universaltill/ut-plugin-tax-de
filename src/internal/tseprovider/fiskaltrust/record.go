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
}

const (
	RecordDayClose = "day_close"
	RecordCash     = "cash_movement"

	// MovementSkim is cash taken to the safe or the bank: DSFinV-K 3.0.1 type
	// Geldtransit. It is the only movement sent. A payout for goods
	// (Auszahlung) and a deposit refund (PfandRueckzahlung, with VAT) are other
	// types, and an adjustment does not say what it is. They are answered as not
	// recorded, never as a transfer.
	MovementSkim = "skim"
)

// Receipt cases and the pay item of the other side of a cash movement. The
// cash movement is published (swagger-v21 examples DrawerMoneyManagement_3 and
// _4); the closing case is from fiskaltrust's German guide. [U] for
// Germany until the sandbox run.
const (
	ReceiptCaseCashTransfer = receiptCaseCountryDE | 0x0002
	ReceiptCaseDailyClosing = receiptCaseCountryDE | 0x2011
	payItemCaseVault        = receiptCaseCountryDE | 0x000C
)

// Record sends one such event. The operation id comes from the till's id, so
// sending it again after a lost answer is the same request. OK means that
// fiskaltrust answered with healthy state flags; it claims no signature.
func (p *Provider) Record(rec Record) tseprovider.Result {
	base, pos, bad, failed := p.precheck()
	if failed {
		p.logf("record", bad)
		return bad
	}
	opID := recordOperationID(rec.Kind, rec.ID)
	req := ReceiptRequest{
		CbReceiptReference: rec.ID,
		CbReceiptMoment:    rec.At.UTC().Format(time.RFC3339),
		CbChargeItems:      []ChargeItem{},
		CbPayItems:         []PayItem{},
	}
	ok := rec.ID != "" && !rec.At.IsZero()
	switch {
	case rec.Kind == RecordDayClose:
		req.FtReceiptCase = ReceiptCaseDailyClosing
	case rec.Kind == RecordCash && rec.Movement == MovementSkim && rec.AmountMinor != 0:
		req.FtReceiptCase = ReceiptCaseCashTransfer
		req.CbPayItems = []PayItem{
			{FtPayItemID: payItemID(opID, 0), Description: "Vault", Amount: json.Number(fiscalsign.MinorToDecimalString(-rec.AmountMinor)), FtPayItemCase: payItemCaseVault},
			{FtPayItemID: payItemID(opID, 1), Description: "Cash", Amount: json.Number(fiscalsign.MinorToDecimalString(rec.AmountMinor)), FtPayItemCase: payItemCaseCash},
		}
	default:
		ok = false
	}
	body, err := json.Marshal(req)
	if !ok || err != nil {
		r := tseprovider.Fail(tseprovider.KindUnreachable, "ft_unmapped_record")
		p.logf("record", r)
		return r
	}
	resp, derr := p.call(base, pos, PathSign, opID, body)
	o := MapZero(resp.Status, resp.Body, derr, rec.ID)
	p.noteSign(o)
	p.logf("record", o.Result)
	return o.Result
}
