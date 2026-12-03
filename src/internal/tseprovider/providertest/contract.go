// Package providertest is the exported contract suite every tseprovider
// implementation must pass. It imports "testing" and is never imported by
// src/main.go (scripts/check-no-fake-provider.sh enforces it).
package providertest

import (
	"reflect"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// Expect is what the implementation under test must return.
type Expect struct {
	// FinishEvidence is what Finish(FixtureSale) must return on a fresh provider.
	FinishEvidence tseprovider.Evidence
}

// FixtureSale is a 13.18 EUR (1318 minor units) sale at a fixed moment
// (tseprovider.Sale.Moment is required by providers that sign it).
var FixtureSale = tseprovider.Sale{SaleID: "sale-1", SaleType: "sale",
	Moment:   time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	VAT:      []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "13.18"}},
	Payments: []fiscalsign.PaymentAmount{{PaymentType: "NON_CASH", Amount: "13.18"}}}

func supports(c tseprovider.Capabilities, op tseprovider.Op) bool {
	for _, o := range c.Supports {
		if o == op {
			return true
		}
	}
	return false
}

// Run executes the contract against fresh providers from newProvider.
func Run(t *testing.T, newProvider func() tseprovider.Provider, exp Expect) {
	t.Helper()
	caps := newProvider().Capabilities()
	sup := func(op tseprovider.Op) bool { return supports(caps, op) }

	// Every op: supported ones succeed on the fixture flow, others answer
	// not_supported with zero values. Each op runs on a fresh provider.
	type outcome struct {
		kind tseprovider.Kind
		zero bool
	}
	call := func(op tseprovider.Op) outcome {
		p := newProvider()
		switch op {
		case tseprovider.OpStart:
			r := p.Start(FixtureSale.SaleID)
			return outcome{r.Kind, true}
		case tseprovider.OpUpdate:
			p.Start(FixtureSale.SaleID)
			r := p.Update(FixtureSale)
			return outcome{r.Kind, true}
		case tseprovider.OpFinish:
			ev, r := p.Finish(FixtureSale)
			return outcome{r.Kind, reflect.DeepEqual(ev, tseprovider.Evidence{})}
		case tseprovider.OpCancel:
			p.Start(FixtureSale.SaleID)
			r := p.Cancel(FixtureSale.SaleID)
			return outcome{r.Kind, true}
		case tseprovider.OpExport:
			p.Finish(FixtureSale)
			ex, r := p.Export(tseprovider.ExportRange{FromTx: 1, ToTx: 1})
			return outcome{r.Kind, ex.Format == "" && len(ex.Data) == 0}
		case tseprovider.OpStatus:
			h, r := p.Status()
			return outcome{r.Kind, reflect.DeepEqual(h, tseprovider.Health{})}
		case tseprovider.OpSyncTime:
			r := p.SyncTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
			return outcome{r.Kind, true}
		case tseprovider.OpRegister:
			r := p.Register()
			return outcome{r.Kind, true}
		case tseprovider.OpDeregister:
			r := p.Deregister()
			return outcome{r.Kind, true}
		}
		t.Fatalf("unknown op %q", op)
		return outcome{}
	}
	for _, op := range tseprovider.Operations() {
		o := call(op)
		if !o.kind.Valid() {
			t.Errorf("%s: invalid kind %q", op, o.kind)
		}
		if sup(op) {
			if o.kind != tseprovider.KindOK {
				t.Errorf("%s: supported op answered %q, want ok", op, o.kind)
			}
		} else {
			if o.kind != tseprovider.KindNotSupported {
				t.Errorf("%s: unsupported op answered %q, want not_supported", op, o.kind)
			}
			if !o.zero {
				t.Errorf("%s: not-supported answer carried non-zero values", op)
			}
		}
	}

	if sup(tseprovider.OpFinish) {
		ev1, r1 := newProvider().Finish(FixtureSale)
		ev2, r2 := newProvider().Finish(FixtureSale)
		if r1.Kind != tseprovider.KindOK || r2.Kind != tseprovider.KindOK {
			t.Fatalf("Finish: %v / %v", r1, r2)
		}
		if !reflect.DeepEqual(ev1, ev2) {
			t.Errorf("Finish not deterministic: %+v vs %+v", ev1, ev2)
		}
		if !reflect.DeepEqual(ev1, exp.FinishEvidence) {
			t.Errorf("Finish evidence = %+v, want %+v", ev1, exp.FinishEvidence)
		}
	}
	if sup(tseprovider.OpStart) && sup(tseprovider.OpCancel) && sup(tseprovider.OpStatus) {
		p := newProvider()
		p.Start(FixtureSale.SaleID)
		if h, _ := p.Status(); h.OpenTransactions != 1 {
			t.Errorf("after Start open = %d, want 1", h.OpenTransactions)
		}
		p.Cancel(FixtureSale.SaleID)
		if h, _ := p.Status(); h.OpenTransactions != 0 {
			t.Errorf("after Start+Cancel open = %d, want 0", h.OpenTransactions)
		}
	}
	if sup(tseprovider.OpExport) && sup(tseprovider.OpFinish) {
		p := newProvider()
		ev, _ := p.Finish(FixtureSale)
		ex, r := p.Export(tseprovider.ExportRange{FromTx: ev.TransactionNumber, ToTx: ev.TransactionNumber})
		if r.Kind != tseprovider.KindOK || len(ex.Data) == 0 {
			t.Errorf("Export over finished tx: %v, %d bytes", r, len(ex.Data))
		}
		found := false
		for _, f := range caps.ExportFormats {
			found = found || f == ex.Format
		}
		if !found {
			t.Errorf("export format %q not in ExportFormats %v", ex.Format, caps.ExportFormats)
		}
	}
}
