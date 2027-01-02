package fiskaltrust

import (
	"encoding/json"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// What happens to a sale after it was made: ADR-0056 and ADR-0044, amendments
// of 2026-12-27. Both are Proposed, so production gets NotSupported.
const (
	lateFlag = uint64(0x0001_0000) // "failed receipt": recorded, not signed
	voidFlag = uint64(0x0004_0000) // cancels the receipt it names

	// ReasonAlreadyKnown: fiskaltrust has a receipt under this id already.
	ReasonAlreadyKnown = "ft_operation_conflict"
)

func (p *Provider) mayAmend() bool { return p.cfg.Environment == EnvSandbox }

// LateSale records a sale that could not be signed when it was made. It goes
// out under the operation id of the sale: when the first request did arrive,
// fiskaltrust refuses this one, so no sale is there twice.
func (p *Provider) LateSale(sale tseprovider.Sale) tseprovider.Result {
	opID := signOperationID(sale.SaleID)
	req, err := p.buildSale(sale, opID)
	req.FtReceiptCase |= lateFlag
	return p.amend("late", opID, req, err, MapRecorded)
}

// CancelSale cancels a signed sale that the till did not store. at is when the
// till decided it, and is the same when it is sent again.
func (p *Provider) CancelSale(sale tseprovider.Sale, at time.Time) tseprovider.Result {
	opID := uuidV5("cancel|" + sale.SaleID)
	req, err := p.buildSale(sale, opID)
	for i := range req.CbChargeItems {
		req.CbChargeItems[i].Moment = "" // it begins when it is decided, not with the sale
	}
	if at.IsZero() {
		err = errUnmapped
	}
	negate(&req, 0)
	req.FtReceiptCase |= voidFlag
	req.CbPreviousReceiptReference = req.CbReceiptReference
	req.CbReceiptReference = "cancel-" + sale.SaleID
	req.CbReceiptMoment = at.UTC().Format(time.RFC3339)
	return p.amend("cancel", opID, req, err, MapSign) // done only once it is signed
}

func (p *Provider) amend(what, opID string, req ReceiptRequest, berr error, judge func(int, []byte, error, string) Outcome) tseprovider.Result {
	body, merr := json.Marshal(req)
	if !p.mayAmend() || berr != nil || merr != nil {
		p.logf(what, tseprovider.NotSupported())
		return tseprovider.NotSupported()
	}
	base, pos, bad, failed := p.precheck()
	if failed {
		p.logf(what, bad)
		return bad
	}
	resp, derr := p.call(base, pos, PathSign, opID, body)
	o := judge(resp.Status, resp.Body, derr, req.CbReceiptReference)
	p.noteSign(o)
	p.logf(what, o.Result)
	return o.Result
}
