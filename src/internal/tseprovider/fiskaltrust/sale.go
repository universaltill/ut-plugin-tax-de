package fiskaltrust

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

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

// itemKind is the text and the case bits of a receipt item, added to the tax
// nibble. The bits are those of the examples in the published PosSystem API
// description (swagger-v21.yaml, read 2026-12-26): discount as a negative item
// with 0x4_0000, taxed tip 0x3V, untaxed tip 0x38, taxed voucher 0x4V, gift
// voucher 0x48. [U] None of them has a German example; the sandbox run decides.
// An article keeps "unknown kind of service": the till does not know whether it
// is goods or a service.
var itemKind = map[fiscalsign.ItemKind]struct {
	text string
	bits uint64
}{
	fiscalsign.ItemArticle:       {"", 0},
	fiscalsign.ItemDiscount:      {"Discount", 0x4_0000},
	fiscalsign.ItemServiceCharge: {"Service charge", 0x20},
	fiscalsign.ItemTip:           {"Tip", 0x30},
	fiscalsign.ItemVoucher:       {"Voucher", 0x40},
	fiscalsign.ItemGiftVoucher:   {"Gift voucher", 0x40},
}

const (
	notTaxableNibble = 0x8  // tips to staff and gift vouchers in the examples
	maxText          = 1023 // schema ChargeItem: Description, ProductNumber, ProductBarcode
)

// chargeItems maps the positions of the sale. ok is false when there are none,
// or when they do not add up to the signed sums: then the sums are sent.
func chargeItems(sale tseprovider.Sale) (out []ChargeItem, ok bool) {
	have := map[string]int64{}
	for _, i := range sale.Items {
		r, known := vatRate[i.VATRate]
		kind, knownKind := itemKind[i.Kind]
		text := strings.TrimSpace(kind.text + " " + i.Name)
		if !known || !knownKind || text == "" || !isDecimal(i.Quantity) {
			return nil, false
		}
		nibble := r.nibble
		if i.VATRate == "NULL" && (i.Kind == fiscalsign.ItemTip || i.Kind == fiscalsign.ItemGiftVoucher) {
			nibble = notTaxableNibble
		}
		have[i.VATRate] += i.Amount
		out = append(out, ChargeItem{
			Quantity:         json.Number(i.Quantity),
			Description:      cut(text),
			Amount:           json.Number(fiscalsign.MinorToDecimalString(i.Amount)),
			VATRate:          r.pct,
			FtChargeItemCase: chargeItemCaseBase | kind.bits | nibble,
			ProductNumber:    cut(i.Number),
			ProductBarcode:   cut(i.Barcode),
		})
	}
	for _, v := range sale.VAT {
		if fiscalsign.MinorToDecimalString(have[v.VATRate]) != v.Amount {
			return nil, false
		}
		delete(have, v.VATRate)
	}
	for _, sum := range have {
		if sum != 0 {
			return nil, false
		}
	}
	return out, len(out) > 0
}

// cut keeps a text within the length the API takes.
func cut(s string) string {
	if r := []rune(s); len(r) > maxText {
		return string(r[:maxText])
	}
	return s
}

// buildSale builds the /sign body: the sale's positions, or without them one
// charge item per VAT bucket (gross amount, verbatim), one pay item per payment. The sale's moment and
// reference are used as given; absent ones fall back to the clock / sale id.
func (p *Provider) buildSale(sale tseprovider.Sale, opID string) (ReceiptRequest, error) {
	if sale.SaleID == "" || sale.Moment.IsZero() {
		// no clock fallback: a retry under the same operation id must be the
		// same body, and a guessed moment would not be.
		return ReceiptRequest{}, errUnmapped
	}
	isReturn := sale.SaleType == "return"
	if isReturn && !p.mayReturn() {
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
	items, itemized := chargeItems(sale)
	for _, v := range sale.VAT {
		r, ok := vatRate[v.VATRate]
		if !ok || !isDecimal(v.Amount) {
			return ReceiptRequest{}, errUnmapped
		}
		if itemized {
			continue // checked above, sent as positions
		}
		req.CbChargeItems = append(req.CbChargeItems, ChargeItem{
			Quantity:         "1",
			Description:      "Sale VAT " + string(r.pct) + "%",
			Amount:           json.Number(v.Amount),
			VATRate:          r.pct,
			FtChargeItemCase: chargeItemCaseBase | r.nibble,
		})
	}
	if itemized {
		req.CbChargeItems = items
	}
	for i, pay := range sale.Payments {
		if !isDecimal(pay.Amount) {
			return ReceiptRequest{}, errUnmapped
		}
		item := PayItem{FtPayItemID: payItemID(opID, i), Description: "Non-cash", Amount: json.Number(pay.Amount), FtPayItemCase: payItemCaseNonCash}
		if pay.PaymentType == "CASH" {
			item.Description, item.FtPayItemCase = "Cash", payItemCaseCash
		}
		req.CbPayItems = append(req.CbPayItems, item)
	}
	if isReturn {
		asReturn(&req, sale.Original)
	}
	return req, nil
}

// Refund flags of the published examples (SignRequestReceipt_Sale_Refund_2 and
// _4). [U] The examples are not German; the sandbox run decides.
const (
	refundItemFlag    = uint64(0x0002_0000)
	refundReceiptFlag = uint64(0x0100_0000) // the whole receipt comes back
)

// mayReturn: a return goes out in the sandbox only, until its format is proven.
func (p *Provider) mayReturn() bool {
	return p.cfg.Environment == EnvSandbox || (p.cfg.Environment == EnvProduction && p.cfg.AllowProductionReturns)
}

// asReturn turns the receipt of a sale into that of a return: every quantity
// and amount negated and flagged. It names the original only when that one is
// signed: fiskaltrust does not know an unsigned one.
func asReturn(req *ReceiptRequest, original *fiscalsign.OriginalSale) {
	for i := range req.CbChargeItems {
		c := &req.CbChargeItems[i]
		c.Quantity, c.Amount = negated(c.Quantity), negated(c.Amount)
		c.FtChargeItemCase |= refundItemFlag
	}
	for i := range req.CbPayItems {
		c := &req.CbPayItems[i]
		c.Amount = negated(c.Amount)
		c.FtPayItemCase |= refundItemFlag
	}
	if original != nil && original.Signed && original.SaleID != "" {
		req.CbPreviousReceiptReference = original.SaleID
		if original.Full {
			req.FtReceiptCase |= refundReceiptFlag
		}
	}
}

func negated(n json.Number) json.Number {
	if s, ok := strings.CutPrefix(string(n), "-"); ok {
		return json.Number(s)
	}
	return "-" + n
}
