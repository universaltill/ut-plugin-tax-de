package fiscalsign

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// ErrCannotSign means the sale cannot be put on a Beleg whose two halves
// agree. The caller answers `cannot-sign` (contract 1.3.0): since
// ut-docs ADR-0136 core refuses the tender (reversing any captured card
// payment) so the cashier can fix the tip, discount or rate or void the
// sale; a refund/return is still completed and declared unsigned. A TSE
// signature cannot be corrected afterwards, so refusing beats an
// irreversible false record.
var ErrCannotSign = errors.New("cannot sign")

// Tip recipients, as core sends them (ADR-0061 Decision 3, contract 1.9.0).
const (
	TipRecipientEmployee = "employee"
	TipRecipientBusiness = "business"
)

// BusinessTipTreatment is the merchant's setting for a tip the BUSINESS
// keeps (DSFinV-K TrinkgeldAG). It is taxable turnover, but DSFinV-K fixes
// no rate ("gemäß der Zuordnung zu den USt-Schlüsseln"), and the researched
// sources give more than one defensible method (ut-docs#833), so the
// merchant's Steuerberater picks.
type BusinessTipTreatment string

const (
	// BusinessTipProportional (default) splits the tip across the sale's
	// own VAT rates in proportion to their gross — the tip as extra
	// consideration for the same supply, the way DSFinV-K treats an
	// Aufschlag.
	BusinessTipProportional BusinessTipTreatment = "proportional"
	// BusinessTipStandardRate puts the whole tip at 19% (NORMAL).
	BusinessTipStandardRate BusinessTipTreatment = "standard_rate"
)

// ParseBusinessTipTreatment reads the `tip_business_vat_treatment`
// setting. Only an exact "standard_rate" (case/space-insensitive) selects
// the 19% treatment; everything else — empty, "proportional", or any value
// it does not recognise — is proportional. That includes the legacy
// "refuse" value: ut-docs ADR-0136 Decision 7 (ut-docs#3309) withdrew
// refusal as a treatment, since core now refuses a cannot-sign tender at
// the till; the setting is read at request time, never materialized, so a
// shop with "refuse" stored needs no migration — it signs proportionally
// from the next sale on.
func ParseBusinessTipTreatment(s string) BusinessTipTreatment {
	if BusinessTipTreatment(strings.ToLower(strings.TrimSpace(s))) == BusinessTipStandardRate {
		return BusinessTipStandardRate
	}
	return BusinessTipProportional
}

// Options carries the merchant settings that shape the signed receipt.
// The zero value is the default treatment.
type Options struct {
	BusinessTip BusinessTipTreatment
}

// Receipt is the two halves of a fiskaly standard_v1 receipt, already
// checked to be equal.
type Receipt struct {
	VAT      []VATAmount
	Payments []PaymentAmount
	// VoucherPaid is the part of the NON_CASH payment that vouchers paid, and
	// NotTaxable the part of the NULL bucket that is not taxable at all: tips for
	// staff and gift vouchers sold. In minor units, for a provider that tells
	// them apart.
	VoucherPaid, NotTaxable int64
}

// standardRateBP is Germany's standard VAT rate (fiskaly NORMAL).
const standardRateBP = 1900

// BuildReceipt maps a `fiscal.sign.ask` request onto fiskaly's
// amounts_per_vat_rate / amounts_per_payment_type so that the two halves of
// DSFinV-K's `Beleg^<gross per VAT rate>^<per payment type>` agree
// (ut-docs#833 has the research and its sources):
//
//   - gross per rate is `net` (tax-inclusive) or `net + tax` (exclusive),
//     read from `tax_inclusive` when core sends it, else inferred from
//     which reading reconciles with `total`;
//   - a sale-level discount (DSFinV-K Rabatt, UStAE 10.3) is split across
//     the rates in proportion to their GOODS gross — a single-purpose
//     voucher sold in the sale is not goods and keeps its issue-time
//     gross (contract 1.14.1, ut-docs#4240) — floors capped at each
//     band's goods, the leftover filling the bands from the highest rate
//     down (contract 1.15.0, ut-docs#4282), exactly as the contract and
//     core's pos.VATBandsForSale do;
//   - a service charge is already inside `vat_breakdown` (contract 1.5.0)
//     and is never applied again; each band's charge part (contract
//     1.16.0, ut-docs#4300) is taken out before the discount is weighted
//     and capped and added back after, as core folds it in after the
//     discount — the part must lie within its band and sum to
//     `service_charge`, else the sale is refused;
//   - an employee's tip (TrinkgeldAN, USt-Schlüssel 5) is not the
//     business's turnover: it goes in the 0%/NULL bucket;
//   - a tip the business keeps (TrinkgeldAG) is turnover, placed per
//     Options.BusinessTip — at 19% for BusinessTipStandardRate, otherwise
//     proportionally across the sale's taxable rates only, never into
//     NULL;
//   - a multi-purpose voucher sold in the sale (contract 1.14.0,
//     ut-docs#4232; DSFinV-K MehrzweckgutscheinKauf, USt-Schlüssel 5) is
//     in `total` but not in `vat_breakdown`: it is not taxable at issue,
//     so it goes in the NULL bucket, untouched by the sale discount and
//     never weighting a business tip. A single-purpose voucher is already
//     a taxed band in `vat_breakdown` and needs nothing more;
//   - a rate with no DSFinV-K bucket (anything but 19/7/10.7/5.5/0%) is
//     refused, never signed under another rate;
//   - the payment side counts each tip exactly once: since contract
//     1.11.0 (ut-docs#2571) every payment's amount already includes its
//     tip, so the payments must sum to exactly `total + Σtip`
//     (ut-docs#2976). Any other sum — including the pre-1.11.0
//     reader-reported shape, tip outside amount — is refused rather than
//     signed under a guessed convention. The payload carries no contract
//     version to tell an older core apart, so there is no fallback.
//
// Anything that does not reconcile returns ErrCannotSign.
func BuildReceipt(req Request, opt Options) (Receipt, error) {
	vouchers, err := multiPurposeVoucherTotal(req.VoucherIssues)
	if err != nil {
		return Receipt{}, err
	}
	gross, err := discountedGrossByRate(req, vouchers)
	if err != nil {
		return Receipt{}, err
	}

	var paid, tips int64
	for _, p := range req.Payments {
		if p.Amount < 0 || p.TipAmount < 0 {
			return Receipt{}, fmt.Errorf("%w: negative payment or tip", ErrCannotSign)
		}
		paid += p.Amount
		tips += p.TipAmount
	}
	if paid != req.Total+tips {
		return Receipt{}, fmt.Errorf("%w: payments %d != total %d + tips %d (contract 1.11.0: amount includes the tip)", ErrCannotSign, paid, req.Total, tips)
	}

	saleGross := copyBuckets(gross)
	payBuckets := map[string]int64{}
	var employeeTips, businessTips, voucherPaid int64
	for _, p := range req.Payments {
		payBuckets[PaymentTypeBucket(p.Method)] += p.Amount
		if strings.EqualFold(p.Method, "voucher") || strings.EqualFold(p.Method, "gift") {
			voucherPaid += p.Amount
		}
		switch p.TipRecipient {
		case "", TipRecipientEmployee:
			employeeTips += p.TipAmount
		case TipRecipientBusiness:
			businessTips += p.TipAmount
		default:
			return Receipt{}, fmt.Errorf("%w: unknown tip_recipient %q", ErrCannotSign, p.TipRecipient)
		}
	}

	gross[0] += employeeTips + vouchers
	if businessTips > 0 {
		switch opt.BusinessTip {
		case BusinessTipStandardRate:
			gross[standardRateBP] += businessTips
		default:
			// BusinessTipProportional, the zero value, and anything else
			// (ADR-0136 Decision 7: there is no refusing treatment).
			// Weighted by the TAXABLE rates only: a business tip is
			// turnover, so no share of it may land in the 0%/NULL bucket
			// (a fully zero-rated sale leaves nothing to weight by →
			// cannot-sign).
			delete(saleGross, 0)
			shares, err := apportion(businessTips, saleGross)
			if err != nil {
				return Receipt{}, err
			}
			for rate, s := range shares {
				gross[rate] += s
			}
		}
	}

	vatBuckets := map[string]int64{}
	var vatSum, paySum int64
	for rate, cents := range gross {
		if cents == 0 {
			continue
		}
		bucket, ok := VATRateBucket(rate)
		if !ok {
			return Receipt{}, fmt.Errorf("%w: VAT rate %d bp has no DSFinV-K bucket", ErrCannotSign, rate)
		}
		vatBuckets[bucket] += cents
		vatSum += cents
	}
	for _, cents := range payBuckets {
		paySum += cents
	}
	if vatSum != paySum {
		return Receipt{}, fmt.Errorf("%w: VAT side %d != payment side %d", ErrCannotSign, vatSum, paySum)
	}

	r := Receipt{VoucherPaid: voucherPaid, NotTaxable: employeeTips + vouchers}
	for rate, cents := range vatBuckets {
		r.VAT = append(r.VAT, VATAmount{VATRate: rate, Amount: MinorToDecimalString(cents)})
	}
	for typ, cents := range payBuckets {
		r.Payments = append(r.Payments, PaymentAmount{PaymentType: typ, Amount: MinorToDecimalString(cents)})
	}
	sort.Slice(r.VAT, func(i, j int) bool { return r.VAT[i].VATRate < r.VAT[j].VATRate })
	sort.Slice(r.Payments, func(i, j int) bool { return r.Payments[i].PaymentType < r.Payments[j].PaymentType })
	return r, nil
}

// multiPurposeVoucherTotal sums the multi-purpose vouchers in the sale,
// refusing an entry it cannot read rather than signing around it.
func multiPurposeVoucherTotal(issues []VoucherIssue) (int64, error) {
	var sum int64
	for _, v := range issues {
		if v.Amount <= 0 {
			return 0, fmt.Errorf("%w: voucher issue amount %d must be > 0", ErrCannotSign, v.Amount)
		}
		switch v.Purpose {
		case VoucherPurposeMulti:
			if sum > math.MaxInt64-v.Amount {
				return 0, fmt.Errorf("%w: voucher issue total overflows", ErrCannotSign)
			}
			sum += v.Amount
		case VoucherPurposeSingle:
			// Already a taxed band in vat_breakdown.
		default:
			return 0, fmt.Errorf("%w: unknown voucher purpose %q", ErrCannotSign, v.Purpose)
		}
	}
	return sum, nil
}

// discountedGrossByRate returns the gross per basis-point rate after the
// sale-level discount, and fails unless it sums to `total` less the
// multi-purpose vouchers (which are in `total` but in no rate).
func discountedGrossByRate(req Request, vouchers int64) (map[int]int64, error) {
	goodsTotal := req.Total - vouchers
	if req.SaleDiscount < 0 {
		return nil, fmt.Errorf("%w: negative sale_discount", ErrCannotSign)
	}
	var sumNet, sumTax int64
	for _, l := range req.VATBreakdown {
		sumNet += l.Net
		sumTax += l.Tax
	}
	var inclusive bool
	switch {
	case req.TaxInclusive != nil:
		inclusive = *req.TaxInclusive
	case sumNet-req.SaleDiscount == goodsTotal:
		inclusive = true // also the zero-rated case, where both readings agree
	default:
		inclusive = false
	}
	// Contract 1.16.0 (ut-docs#4300): core splits the discount over the
	// lines before it folds the service charge in, so every figure below
	// is the band less its charge part, which is added back at the end.
	// A pre-1.16.0 core sends no charge part: the charge then stays in
	// the weights, as before (the sum still reconciles).
	gross := map[int]int64{}
	net := map[int]int64{}
	chargeGross := map[int]int64{}
	var chargeSum int64
	for _, l := range req.VATBreakdown {
		if l.ServiceChargeNet < 0 || l.ServiceChargeTax < 0 || l.ServiceChargeNet > l.Net || l.ServiceChargeTax > l.Tax {
			return nil, fmt.Errorf("%w: service charge part %d/%d at rate %d bp outside its band %d/%d", ErrCannotSign, l.ServiceChargeNet, l.ServiceChargeTax, l.RateBP, l.Net, l.Tax)
		}
		g, cg := l.Net+l.Tax, l.ServiceChargeNet+l.ServiceChargeTax
		if inclusive {
			g, cg = l.Net, l.ServiceChargeNet
		}
		gross[l.RateBP] += g - cg
		net[l.RateBP] += l.Net - l.ServiceChargeNet
		chargeGross[l.RateBP] += cg
		chargeSum += l.ServiceChargeNet
	}
	if chargeSum != 0 && chargeSum != req.ServiceCharge {
		return nil, fmt.Errorf("%w: service charge parts sum to %d, service_charge is %d", ErrCannotSign, chargeSum, req.ServiceCharge)
	}
	goods, err := goodsGrossByRate(gross, req.VoucherIssues, inclusive)
	if err != nil {
		return nil, err
	}
	if req.SaleDiscount > 0 {
		// Contract 1.14.1 (ut-docs#4233, #4240): the discount is weighted
		// by each band's goods gross, so a single-purpose voucher keeps the
		// gross it was issued with. A sale with no goods at all falls back
		// to every band's full gross, as core's pos.VATBandsForSale does.
		weights := goods
		var goodsSum int64
		for _, g := range goods {
			goodsSum += g
		}
		// Contract 1.15.0 (ut-docs#4277, #4282): a share never exceeds the
		// goods it comes off — the goods gross inclusive; exclusive, the
		// goods NET, since that is the base the discount reduces.
		caps := copyBuckets(goods)
		if !inclusive {
			caps = copyBuckets(net)
			for _, v := range req.VoucherIssues {
				if v.Purpose == VoucherPurposeSingle {
					caps[v.RateBP] -= v.Amount
				}
			}
		}
		if goodsSum == 0 {
			weights = gross
			caps = copyBuckets(gross)
			if !inclusive {
				caps = copyBuckets(net)
			}
		}
		shares, err := splitSaleDiscount(req.SaleDiscount, weights, caps)
		if err != nil {
			return nil, err
		}
		for rate, s := range shares {
			gross[rate] -= s
			if gross[rate] < 0 {
				// A discount larger than a band's goods (an uncapped
				// tender discount next to a single-purpose voucher): the
				// voucher (or, 1.16.0, the charge) props up total, so the
				// sum check below would pass. Never sign a negative band.
				return nil, fmt.Errorf("%w: sale_discount takes rate %d bp below zero", ErrCannotSign, rate)
			}
		}
	}
	for rate, cg := range chargeGross {
		gross[rate] += cg
	}
	var sum int64
	for _, g := range gross {
		sum += g
	}
	if sum != goodsTotal {
		return nil, fmt.Errorf("%w: gross per rate sums to %d, total less multi-purpose vouchers is %d", ErrCannotSign, sum, goodsTotal)
	}
	return gross, nil
}

// goodsGrossByRate is each band's gross less the single-purpose vouchers
// sold at its rate (contract 1.14.1 § sale_discount step 2): a voucher's
// gross is its amount when inclusive; exclusive, the amount is its net, so
// its own tax, rounded half-up, is added. A voucher worth more than its
// band (or at a rate the breakdown lacks) contradicts the payload and is
// refused.
func goodsGrossByRate(gross map[int]int64, issues []VoucherIssue, inclusive bool) (map[int]int64, error) {
	goods := copyBuckets(gross)
	for _, v := range issues {
		if v.Purpose != VoucherPurposeSingle {
			continue
		}
		if v.RateBP < 0 || v.RateBP > 10000 || v.Amount > math.MaxInt64/10000 {
			return nil, fmt.Errorf("%w: single-purpose voucher amount %d at rate %d bp out of range", ErrCannotSign, v.Amount, v.RateBP)
		}
		vg := v.Amount
		if !inclusive {
			vg += (v.Amount*int64(v.RateBP) + 5000) / 10000
		}
		goods[v.RateBP] -= vg
		if goods[v.RateBP] < 0 {
			return nil, fmt.Errorf("%w: single-purpose vouchers at rate %d bp exceed the band's gross", ErrCannotSign, v.RateBP)
		}
	}
	return goods, nil
}

// apportion splits amount across the rates in proportion to their gross:
// every rate but the highest gets floor(amount × gross / Σgross), the
// highest absorbs the remainder — the contract's and core's
// VATBandsForSale convention, so the shares sum to amount exactly.
func apportion(amount int64, gross map[int]int64) (map[int]int64, error) {
	rates := make([]int, 0, len(gross))
	var total int64
	for rate, g := range gross {
		if g < 0 {
			return nil, fmt.Errorf("%w: negative gross at rate %d", ErrCannotSign, rate)
		}
		if g > 0 {
			rates = append(rates, rate)
			total += g
		}
	}
	if total == 0 {
		return nil, fmt.Errorf("%w: nothing to apportion %d across", ErrCannotSign, amount)
	}
	sort.Ints(rates)
	shares := map[int]int64{}
	var given int64
	for _, rate := range rates[:len(rates)-1] {
		s := amount * gross[rate] / total
		shares[rate] = s
		given += s
	}
	shares[rates[len(rates)-1]] = amount - given
	return shares, nil
}

// splitSaleDiscount splits a sale discount over the bands in proportion to
// weights (each band's goods gross), mirroring core's
// pos.splitSaleDiscount (contract 1.15.0 § sale_discount step 3,
// ut-docs#4277): every band with weight > 0 gets floor(d × w / Σw), capped
// at caps; the minor units left over fill the bands from the highest rate
// down, each up to its cap; anything still left (a discount larger than
// every band's goods) goes on the highest-rate band with weight > 0, so
// the shares always sum to d — the caller then refuses the negative band.
// Like the weights, the exclusive cap is the band's net less its service
// charge part (contract 1.16.0 § sale_discount step 1, ut-docs#4300) —
// core caps before folding the charge in.
func splitSaleDiscount(d int64, weights, caps map[int]int64) (map[int]int64, error) {
	rates := make([]int, 0, len(weights))
	var total int64
	for rate, w := range weights {
		if w < 0 {
			return nil, fmt.Errorf("%w: negative gross at rate %d", ErrCannotSign, rate)
		}
		if w > 0 {
			rates = append(rates, rate)
			total += w
		}
	}
	if total == 0 {
		return nil, fmt.Errorf("%w: nothing to apportion %d across", ErrCannotSign, d)
	}
	sort.Ints(rates)
	shares := map[int]int64{}
	remaining := d
	for _, rate := range rates {
		s := min(d*weights[rate]/total, max(caps[rate], 0))
		shares[rate] = s
		remaining -= s
	}
	for i := len(rates) - 1; i >= 0 && remaining > 0; i-- {
		rate := rates[i]
		if room := caps[rate] - shares[rate]; room > 0 {
			take := min(room, remaining)
			shares[rate] += take
			remaining -= take
		}
	}
	if remaining != 0 {
		shares[rates[len(rates)-1]] += remaining
	}
	return shares, nil
}

func copyBuckets(m map[int]int64) map[int]int64 {
	out := make(map[int]int64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
