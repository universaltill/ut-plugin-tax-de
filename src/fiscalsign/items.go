package fiscalsign

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// ItemKind says what a receipt item is.
type ItemKind string

const (
	ItemArticle       ItemKind = "article"
	ItemDiscount      ItemKind = "discount" // negative
	ItemServiceCharge ItemKind = "service_charge"
	ItemVoucher       ItemKind = "voucher" // single-purpose, taxed at issue
	ItemGiftVoucher   ItemKind = "gift_voucher"
	ItemTip           ItemKind = "tip"
)

// Item is one position of the receipt, for a provider that takes positions
// instead of sums. Amount is gross, signed, in minor units. Name is empty for
// an item that is not about one article.
type Item struct {
	Kind            ItemKind
	Number, Barcode string
	Name            string
	Quantity        string
	Amount          int64
	RateBP          int
	VATRate         string // the bucket of RateBP; set by ReceiptItems
	Group, Unit     string // of an article
	UnitPrice       int64  // gross, of an article; 0 when only the net price is known
	Takeaway        bool   // an article to take away, and its discount
	At              string // of an article and its discount: when it was added
}

// ReceiptItems is BuildItems plus gift vouchers and tips, so that the items of
// each rate add up to exactly the receipt r that BuildReceipt made of req.
// ok is false when they do not: the caller then sends the sums.
func ReceiptItems(req Request, r Receipt) ([]Item, bool) {
	items, ok := BuildItems(req)
	if !ok {
		return nil, false
	}
	for _, v := range req.VoucherIssues {
		if v.Purpose == VoucherPurposeMulti && v.Amount > 0 {
			items = append(items, Item{Kind: ItemGiftVoucher, Quantity: "1", Amount: v.Amount})
		}
	}
	have := map[string]int64{}
	for i := range items {
		rate, known := VATRateBucket(items[i].RateBP)
		if !known {
			return nil, false
		}
		items[i].VATRate = rate
		have[rate] += items[i].Amount
	}
	var tips, rest int64
	for _, p := range req.Payments {
		tips += p.TipAmount
	}
	for _, v := range r.VAT {
		signed, err := strconv.ParseInt(strings.Replace(v.Amount, ".", "", 1), 10, 64)
		if err != nil {
			return nil, false
		}
		// Only a tip is in the receipt and not in the items yet.
		tip := signed - have[v.VATRate]
		delete(have, v.VATRate)
		if tip < 0 {
			return nil, false
		}
		if tip > 0 {
			items = append(items, Item{Kind: ItemTip, Quantity: "1", Amount: tip, VATRate: v.VATRate})
		}
		rest += tip
	}
	for _, sum := range have {
		if sum != 0 {
			return nil, false // a rate that is not in the receipt
		}
	}
	return items, rest == tips
}

// BuildItems splits the sale into positions: each article at its price before
// discount, its own discount, single-purpose vouchers, the service charge and
// the sale discount's share per rate. Tips and multi-purpose vouchers are not
// in it.
//
// The items of each rate add up to exactly the gross BuildReceipt signs for
// that rate (before tips). ok is false when they do not, or when the request
// carries no lines or no pricing mode: the caller then sends the sums.
func BuildItems(req Request) (items []Item, ok bool) {
	if (len(req.Lines) == 0 && len(req.VoucherIssues) == 0) || req.TaxInclusive == nil {
		return nil, false
	}
	vouchers, err := multiPurposeVoucherTotal(req.VoucherIssues)
	if err != nil {
		return nil, false
	}
	want, err := discountedGrossByRate(req, vouchers)
	if err != nil {
		return nil, false
	}
	inclusive := *req.TaxInclusive
	have := map[int]int64{}
	add := func(i Item) {
		if i.Amount != 0 || i.Kind == ItemArticle { // an article given away was handed over too
			items = append(items, i)
			have[i.RateBP] += i.Amount
		}
	}
	for _, l := range req.Lines {
		if l.Name == "" || !plainQuantity(l.Quantity.String()) || l.Amount < 0 || l.Tax < 0 || l.Discount < 0 ||
			l.Amount > math.MaxInt64/100000 || l.Discount > math.MaxInt64/100000 {
			return nil, false
		}
		gross, discount := l.Amount, l.Discount
		if !inclusive {
			gross += l.Tax
			// The discount's own tax, so that article and discount carry the
			// same rate; the two still add up to the line's gross.
			discount += (l.Discount*int64(l.RateBP) + 5000) / 10000
		}
		unitPrice := int64(0)
		if inclusive {
			unitPrice = l.UnitPrice
		}
		it := Item{Kind: ItemArticle, Number: l.Number, Barcode: l.Barcode, Name: l.Name, Quantity: l.Quantity.String(), Amount: gross + discount, RateBP: l.RateBP, Takeaway: l.Takeaway, Group: l.Group, Unit: l.Unit, UnitPrice: unitPrice, At: l.At}
		add(it)
		it.Kind, it.Quantity, it.Amount, it.UnitPrice = ItemDiscount, "1", -discount, 0
		add(it)
	}
	for _, v := range req.VoucherIssues {
		if v.Purpose != VoucherPurposeSingle {
			continue
		}
		gross := v.Amount
		if !inclusive {
			gross += (v.Amount*int64(v.RateBP) + 5000) / 10000
		}
		add(Item{Kind: ItemVoucher, Quantity: "1", Amount: gross, RateBP: v.RateBP})
	}
	for _, b := range req.VATBreakdown {
		charge := b.ServiceChargeNet
		if !inclusive {
			charge += b.ServiceChargeTax
		}
		add(Item{Kind: ItemServiceCharge, Quantity: "1", Amount: charge, RateBP: b.RateBP})
	}
	// What is left between the items and the signed sums is the sale discount,
	// and nothing else.
	rates := make([]int, 0, len(want))
	for r := range want {
		rates = append(rates, r)
	}
	slices.Sort(rates)
	var rest int64
	for _, r := range rates {
		d := want[r] - have[r]
		if d > 0 {
			return nil, false
		}
		rest -= d
		add(Item{Kind: ItemDiscount, Quantity: "1", Amount: d, RateBP: r})
	}
	if rest != req.SaleDiscount {
		return nil, false
	}
	for r, sum := range have {
		if sum != want[r] {
			return nil, false // a line at a rate the sums do not have
		}
	}
	return items, true
}

// plainQuantity accepts digits with at most one point, more than zero.
func plainQuantity(s string) bool {
	whole, frac, point := strings.Cut(s, ".")
	if whole == "" || (point && frac == "") || len(s) > 20 {
		return false
	}
	digits := whole + frac
	return strings.Trim(digits, "0123456789") == "" && strings.Trim(digits, "0") != ""
}

// RecordItems are the lines of an order or of a cleared basket (contract
// 1.32.0), one item per line. What was taken back is negative in quantity,
// amount and tax. Such a record has no sums to compare with, so ok is false as
// soon as one line cannot be right.
func RecordItems(lines []Line, inclusive *bool) (items []Item, ok bool) {
	if len(lines) == 0 || inclusive == nil {
		return nil, false
	}
	for _, l := range lines {
		quantity, back := strings.CutPrefix(l.Quantity.String(), "-")
		rate, known := VATRateBucket(l.RateBP)
		if !known || strings.TrimSpace(l.Name) == "" || !plainQuantity(quantity) ||
			back && (l.Amount > 0 || l.Tax > 0) || !back && (l.Amount < 0 || l.Tax < 0) {
			return nil, false
		}
		i := Item{Kind: ItemArticle, Number: l.Number, Barcode: l.Barcode, Name: l.Name, Quantity: l.Quantity.String(), Amount: l.Amount, RateBP: l.RateBP, VATRate: rate, Takeaway: l.Takeaway, Group: l.Group, Unit: l.Unit, At: l.At}
		if !*inclusive {
			i.Amount += l.Tax
		} else if l.Discount == 0 {
			i.UnitPrice = l.UnitPrice
		}
		items = append(items, i)
	}
	return items, true
}
