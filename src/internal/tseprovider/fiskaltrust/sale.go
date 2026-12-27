package fiskaltrust

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

var errUnmapped = errors.New("unmapped sale")

// vatRate maps the fiscalsign VAT bucket name to the percentage sent as
// VATRate [swagger ChargeItem.VATRate: "rate in percentage"] and the tax
// nibble of ftChargeItemCase, from fiskaltrust's German table "Type of Service:
// ftChargeItemCase" (docs.fiskaltrust.eu, read 2026-12-26).
var vatRate = map[string]struct {
	pct    json.Number
	nibble uint64
}{
	"NORMAL":         {"19", 0x3},
	"REDUCED_1":      {"7", 0x1},
	"SPECIAL_RATE_1": {"10.7", 0x4},
	"SPECIAL_RATE_2": {"5.5", 0x5},
	"NULL":           {"0", 0x7},
}

// itemKind is the text and the case bits of a receipt item, added to the tax
// nibble. All codes are compared with fiskaltrust's German tables in
// codes_internal_test.go. An article keeps "unknown type of service": the till
// does not know whether it is goods or a service.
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
	notTaxableNibble = 0x8                 // tips to staff and gift vouchers
	takeawayFlag     = uint64(0x0020_0000) // "not in-house consumption"
	maxText          = 255                 // ARTIKELTEXT of the German export
	maxField         = 50                  // ART_NR and WARENGR
)

// unitText is the unit as the German export shows it.
var unitText = map[string]string{"each": "St\u00fcck", "kg": "kg"}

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
		var flags uint64
		if i.Takeaway {
			flags = takeawayFlag
		}
		have[i.VATRate] += i.Amount
		c := ChargeItem{
			Quantity:         json.Number(i.Quantity),
			Description:      cut(text, maxText),
			Amount:           json.Number(fiscalsign.MinorToDecimalString(i.Amount)),
			VATRate:          r.pct,
			FtChargeItemCase: chargeItemCaseBase | flags | kind.bits | nibble,
			ProductNumber:    cut(i.Number, maxField),
			ProductBarcode:   gtin(i.Barcode),
		}
		if i.Kind == fiscalsign.ItemArticle {
			c.ProductGroup = cut(i.Group, maxField)
			if u := unitText[i.Unit]; u != "" {
				c.Unit, c.UnitQuantity = u, "1"
			}
			if i.UnitPrice != 0 {
				c.UnitPrice = json.Number(fiscalsign.MinorToDecimalString(i.UnitPrice))
			}
		}
		out = append(out, c)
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

// split takes part (minor units) out of amount. "" stands for nothing left on
// that side; ok is false when part is not within amount.
func split(amount string, part int64) (rest, taken string, ok bool) {
	whole, err := strconv.ParseInt(strings.Replace(amount, ".", "", 1), 10, 64)
	if err != nil || part < 0 || part > whole {
		return "", "", false
	}
	if whole > part {
		rest = fiscalsign.MinorToDecimalString(whole - part)
	}
	if part > 0 {
		taken = fiscalsign.MinorToDecimalString(part)
	}
	return rest, taken, true
}

// gtin is s when it can be a GTIN (8, 12, 13 or 14 digits), else "".
func gtin(s string) string {
	if n := len(s); n != 8 && (n < 12 || n > 14) {
		return ""
	}
	if strings.Trim(s, "0123456789") != "" {
		return ""
	}
	return s
}

// cut keeps a text within the length the German export takes.
func cut(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit])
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
	if isReturn && (!p.mayReturn() || p.closedVoucherReturn(sale)) {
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
	if sale.CashierNo > 0 {
		req.CbUser = strconv.FormatInt(sale.CashierNo, 10)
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
		add := func(text, amount string, nibble uint64) {
			req.CbChargeItems = append(req.CbChargeItems, ChargeItem{
				Quantity: "1", Description: text, Amount: json.Number(amount), VATRate: r.pct,
				FtChargeItemCase: chargeItemCaseBase | nibble,
			})
		}
		rest, part, ok := split(v.Amount, sale.NotTaxable)
		if v.VATRate != "NULL" || sale.NotTaxable == 0 {
			rest, part, ok = v.Amount, "", true
		}
		if !ok {
			return ReceiptRequest{}, errUnmapped
		}
		if rest != "" {
			add("Sale VAT "+string(r.pct)+"%", rest, r.nibble)
		}
		if part != "" {
			add("Not taxable", part, notTaxableNibble)
		}
	}
	if itemized {
		req.CbChargeItems = items
	}
	for i, pay := range sale.Payments {
		if !isDecimal(pay.Amount) {
			return ReceiptRequest{}, errUnmapped
		}
		add := func(n int, text, amount string, c uint64) {
			req.CbPayItems = append(req.CbPayItems, PayItem{FtPayItemID: payItemID(opID, n), Description: text, Amount: json.Number(amount), FtPayItemCase: c})
		}
		if pay.PaymentType == "CASH" {
			add(i, "Cash", pay.Amount, payItemCaseCash)
			continue
		}
		rest, voucher := pay.Amount, ""
		if sale.VoucherPaid != 0 {
			var ok bool
			if rest, voucher, ok = split(pay.Amount, sale.VoucherPaid); !ok {
				return ReceiptRequest{}, errUnmapped
			}
		}
		if rest != "" {
			add(i, "Non-cash", rest, payItemCaseNonCash)
		}
		if voucher != "" {
			add(len(sale.Payments), "Voucher", voucher, payItemCaseVoucher)
		}
	}
	if isReturn {
		asReturn(&req, sale.Original)
	}
	if !balanced(req) {
		return ReceiptRequest{}, errUnmapped
	}
	return req, nil
}

// balanced reports whether the positions, as the German export shows them, add
// up to the payments. A receipt that does not is never signed.
func balanced(req ReceiptRequest) bool {
	var sum int64
	for _, c := range req.CbChargeItems {
		v, ok := exportedCents(c)
		if !ok {
			return false
		}
		sum += v
	}
	for _, p := range req.CbPayItems {
		v, ok := cents(p.Amount)
		if !ok {
			return false
		}
		sum -= v
	}
	return sum == 0
}

// exportedCents is the amount of c in the German export, which gives it the
// sign of the quantity (sandbox run of 2026-12-27).
func exportedCents(c ChargeItem) (int64, bool) {
	v, ok := cents(c.Amount)
	if ok && v > 0 && strings.HasPrefix(string(c.Quantity), "-") {
		v = -v
	}
	return v, ok
}

// cents reads an amount this package wrote: digits, a point, two digits.
func cents(n json.Number) (int64, bool) {
	whole, frac, _ := strings.Cut(string(n), ".")
	if len(frac) != 2 {
		return 0, false
	}
	v, err := strconv.ParseInt(whole+frac, 10, 64)
	return v, err == nil
}

// Refund flags of the published examples (SignRequestReceipt_Sale_Refund_2 and
// _4). [U] The examples are not German; the sandbox run decides.
const (
	refundItemFlag    = uint64(0x0002_0000)
	refundReceiptFlag = uint64(0x0100_0000) // the whole receipt comes back
)

// closedVoucherReturn: a voucher sale that comes back is a redemption in the
// German export (sandbox run of 2026-12-27), so production gets none. The till
// builds no such return.
func (p *Provider) closedVoucherReturn(sale tseprovider.Sale) bool {
	return p.cfg.Environment != EnvSandbox && slices.ContainsFunc(sale.Items, func(i fiscalsign.Item) bool {
		return i.Kind == fiscalsign.ItemGiftVoucher || i.Kind == fiscalsign.ItemVoucher
	})
}

// mayReturn: production takes returns only with the switch in Config.
func (p *Provider) mayReturn() bool {
	return p.cfg.Environment == EnvSandbox || (p.cfg.Environment == EnvProduction && p.cfg.AllowProductionReturns)
}

// asReturn turns the receipt of a sale into that of a return: every amount
// negated and flagged, and the quantity of what comes back. It names the original only when that one is
// signed: fiskaltrust does not know an unsigned one.
func asReturn(req *ReceiptRequest, original *fiscalsign.OriginalSale) {
	negate(req, refundItemFlag)
	if original != nil && original.Signed && original.SaleID != "" {
		req.CbPreviousReceiptReference = original.SaleID
		if original.Full {
			req.FtReceiptCase |= refundReceiptFlag
		}
	}
}

// negate turns every amount around and adds flag to every item. The export gives
// an amount the sign of its quantity, so the quantity follows the amount.
func negate(req *ReceiptRequest, flag uint64) {
	for i := range req.CbChargeItems {
		c := &req.CbChargeItems[i]
		c.Amount = negated(c.Amount)
		if strings.HasPrefix(string(c.Amount), "-") != strings.HasPrefix(string(c.Quantity), "-") {
			c.Quantity = negated(c.Quantity)
		}
		c.FtChargeItemCase |= flag
	}
	for i := range req.CbPayItems {
		c := &req.CbPayItems[i]
		c.Amount = negated(c.Amount)
		c.FtPayItemCase |= flag
	}
}

func negated(n json.Number) json.Number {
	if s, ok := strings.CutPrefix(string(n), "-"); ok {
		return json.Number(s)
	}
	return "-" + n
}
