package fiskaltrust

import (
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// maxSaleAge is the limit of contract 1.32.0: a sale that seems to have begun
// longer ago was noted by a clock that was wrong. The date also decides the VAT
// key at fiskaltrust, so a wrong one must not go out.
const maxSaleAge = 31 * 24 * time.Hour

// rateChanges are the midnights in Germany at which VAT rates changed. Add the
// next one here together with its rate in vatRate.
var rateChanges = []time.Time{
	time.Date(2020, 6, 30, 22, 0, 0, 0, time.UTC),
	time.Date(2020, 12, 31, 23, 0, 0, 0, time.UTC),
}

// crossesRateChange: fiskaltrust picks the VAT key of a line by its Moment, so a
// line entered before the change and paid after it would get the key of the old
// rate (sandbox, 2027-01-02). It seems to read the day in UTC; between midnight
// in Germany and midnight in UTC nothing is sure, so that time crosses too.
func crossesRateChange(entered, paid time.Time) bool {
	for _, german := range rateChanges {
		utc := german.Add(3 * time.Hour).Truncate(24 * time.Hour)
		if entered.Before(utc) && !paid.Before(german) {
			return true
		}
	}
	return false
}

// setMoments says when each position was entered. fiskaltrust takes the earliest
// one as the start of the sale ("Moment of a charge item", Germany), so the
// start of the basket goes on the first position when no line is as old. A time
// that is missing, unreadable, not before the payment or too old is left out:
// fiskaltrust then takes the time of the receipt.
func (p *Provider) setMoments(items []ChargeItem, sale tseprovider.Sale, itemized bool) {
	if len(items) == 0 || (p.cfg.Environment != EnvSandbox && !p.cfg.AllowProductionMoments) {
		return
	}
	first, oldest := 0, ""
	if itemized { // sums have no time of their own
		for i := range items {
			m := saleTime(sale.Items[i].At, sale.Moment)
			items[i].Moment = m
			if m != "" && (oldest == "" || m < oldest) {
				first, oldest = i, m
			}
		}
	}
	if start := saleTime(sale.StartedAt, sale.Moment); start != "" && (oldest == "" || start < oldest) {
		items[first].Moment = start
	}
}

// saleTime is s in UTC when it can be a time of this sale, else "". All results
// have one length, so they compare as text.
func saleTime(s string, paid time.Time) string {
	t, err := time.Parse(time.RFC3339, s)
	paid = paid.Truncate(time.Second)
	if err != nil || !t.Before(paid) || paid.Sub(t) > maxSaleAge || crossesRateChange(t, paid) {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
