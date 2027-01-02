package fiskaltrust

import (
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// maxSaleAge is the limit of contract 1.32.0: a sale that seems to have begun
// longer ago was noted by a clock that was wrong. The date also decides the VAT
// key at fiskaltrust, so a wrong one must not go out.
const maxSaleAge = 31 * 24 * time.Hour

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
	if err != nil || !t.Before(paid) || paid.Sub(t) > maxSaleAge {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
