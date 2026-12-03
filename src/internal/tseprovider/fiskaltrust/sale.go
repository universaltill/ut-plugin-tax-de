package fiskaltrust

import (
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// decimalRE is the JSON number grammar json.Number accepts (no leading zeros).
var decimalRE = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?$`)

var errUnmapped = errors.New("unmapped sale")

// vatRate maps the fiscalsign VAT bucket name to the percentage sent as
// VATRate [swagger ChargeItem.VATRate: "rate in percentage"] and the tax
// nibble of ftChargeItemCase. [U] DE nibble values (swagger documents the
// structure only): 1 reduced 7%, 2 special 10.7%, 3 normal 19%, 4 special
// 5.5%, 7 zero rate. Verify all in the sandbox run.
var vatRate = map[string]struct {
	pct    json.Number
	nibble uint64
}{
	"NORMAL":         {"19", 0x3},
	"REDUCED_1":      {"7", 0x1},
	"SPECIAL_RATE_1": {"10.7", 0x2},
	"SPECIAL_RATE_2": {"5.5", 0x4},
	"NULL":           {"0", 0x7},
}

// buildSale builds the /sign body: one charge item per VAT bucket (gross
// amount, verbatim), one pay item per payment. The sale's moment and
// reference are used as given; absent ones fall back to the clock / sale id.
func (p *Provider) buildSale(sale tseprovider.Sale, opID string) (ReceiptRequest, error) {
	if sale.SaleID == "" || sale.Moment.IsZero() {
		// no clock fallback: a retry under the same operation id must be the
		// same body, and a guessed moment would not be.
		return ReceiptRequest{}, errUnmapped
	}
	// RETURNS ARE NOT MAPPED YET. [U] The pinned swagger's refund examples
	// (SignRequestReceipt_Sale_Refund_2 / _4) show Quantity -1 and negative
	// Amounts, the 0x0002_0000 direction flag on the PAY items too, a
	// full-refund receipt-case flag 0x0100_0000 and cbPreviousReceiptReference.
	// Signing a refund as a positive sale is irreversible, so until the sandbox
	// run proves the shape a return is unreachable (declared unsigned), nothing sent.
	if sale.SaleType == "return" {
		return ReceiptRequest{}, errUnmapped
	}
	if len(sale.VAT) == 0 && len(sale.Payments) == 0 {
		return ReceiptRequest{}, errUnmapped
	}
	ref := sale.ReceiptRef
	if ref == "" {
		ref = sale.SaleID
	}
	req := ReceiptRequest{
		FtReceiptCase:      ReceiptCasePOS,
		CbReceiptReference: ref,
		CbReceiptMoment:    sale.Moment.UTC().Format(time.RFC3339),
		CbChargeItems:      []ChargeItem{},
		CbPayItems:         []PayItem{},
	}
	for _, v := range sale.VAT {
		r, ok := vatRate[v.VATRate]
		if !ok || !decimalRE.MatchString(v.Amount) {
			return ReceiptRequest{}, errUnmapped
		}
		req.CbChargeItems = append(req.CbChargeItems, ChargeItem{
			Quantity:         "1",
			Description:      "Sale VAT " + string(r.pct) + "%",
			Amount:           json.Number(v.Amount),
			VATRate:          r.pct,
			FtChargeItemCase: chargeItemCaseBase | r.nibble,
		})
	}
	for i, pay := range sale.Payments {
		if !decimalRE.MatchString(pay.Amount) {
			return ReceiptRequest{}, errUnmapped
		}
		item := PayItem{FtPayItemID: payItemID(opID, i), Description: "Non-cash", Amount: json.Number(pay.Amount), FtPayItemCase: payItemCaseNonCash}
		if pay.PaymentType == "CASH" {
			item.Description, item.FtPayItemCase = "Cash", payItemCaseCash
		}
		req.CbPayItems = append(req.CbPayItems, item)
	}
	return req, nil
}
