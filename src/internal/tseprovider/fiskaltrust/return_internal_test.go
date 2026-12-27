package fiskaltrust

import (
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// With the switch closed, a production return is not sent: it stays declared
// as not signed.
func TestBuildSale_ProductionReturnSwitch(t *testing.T) {
	s := tseprovider.Sale{SaleID: "r-1", SaleType: "return", Moment: time.Now(),
		VAT: []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "1.00"}}, Payments: []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "1.00"}}}
	for _, tc := range []struct {
		env     string
		allowed bool
		sent    bool
	}{{EnvSandbox, false, true}, {EnvProduction, false, false}, {EnvProduction, true, true}, {"", true, false}} {
		p := &Provider{cfg: Config{Environment: tc.env, AllowProductionReturns: tc.allowed}}
		if _, err := p.buildSale(s, "op"); (err == nil) != tc.sent {
			t.Errorf("%+v: err = %v", tc, err)
		}
	}
}

// A voucher that is taken back shows as a redemption in the export, so
// production gets no return with one.
func TestBuildSale_NoVoucherReturnInProduction(t *testing.T) {
	for _, kind := range []fiscalsign.ItemKind{fiscalsign.ItemGiftVoucher, fiscalsign.ItemVoucher, fiscalsign.ItemArticle} {
		s := tseprovider.Sale{SaleID: "r-1", SaleType: "return", Moment: time.Now(),
			VAT: []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "1.00"}}, Payments: []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "1.00"}},
			Items: []fiscalsign.Item{{Kind: kind, Name: "x", Quantity: "1", Amount: 100, VATRate: "NORMAL"}}}
		for env, sent := range map[string]bool{EnvSandbox: true, EnvProduction: kind == fiscalsign.ItemArticle} {
			p := &Provider{cfg: Config{Environment: env, AllowProductionReturns: true}}
			if _, err := p.buildSale(s, "op"); (err == nil) != sent {
				t.Errorf("%s in %s: err = %v", kind, env, err)
			}
		}
	}
}

// The German export gives an amount the sign of its quantity. A discount that
// comes back with its article is an amount in the other direction, so its
// quantity must be too: sandbox run of 2026-12-27, where 1.03 was signed as 1.37.
func TestBuildSale_ReturnOfADiscountedArticle(t *testing.T) {
	s := tseprovider.Sale{SaleID: "r-1", SaleType: "return", Moment: time.Now(),
		VAT:      []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "1.03"}},
		Payments: []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "1.03"}},
		Items: []fiscalsign.Item{
			{Kind: fiscalsign.ItemArticle, Name: "Cola", Quantity: "1", Amount: 120, VATRate: "NORMAL"},
			{Kind: fiscalsign.ItemDiscount, Quantity: "1", Amount: -17, VATRate: "NORMAL"},
		}}
	p := &Provider{cfg: Config{Environment: EnvSandbox}}
	req, err := p.buildSale(s, "op")
	if err != nil || len(req.CbChargeItems) != 2 {
		t.Fatalf("%d items, %v", len(req.CbChargeItems), err)
	}
	for i, want := range [][2]string{{"-1", "-1.20"}, {"1", "0.17"}} {
		if c := req.CbChargeItems[i]; string(c.Quantity) != want[0] || string(c.Amount) != want[1] {
			t.Errorf("item %d: quantity %s, amount %s, want %v", i, c.Quantity, c.Amount, want)
		}
	}
}

// A line that was negative in the sale (a correction) comes back the other way
// round, and its quantity keeps the sign of its amount.
func TestBuildSale_ReturnOfANegativeLine(t *testing.T) {
	p := &Provider{cfg: Config{Environment: EnvSandbox}}
	req, err := p.buildSale(tseprovider.Sale{SaleID: "r", SaleType: "return", Moment: time.Now(),
		VAT:      []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "2.00"}},
		Payments: []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "2.00"}},
		Items: []fiscalsign.Item{{Kind: fiscalsign.ItemArticle, Name: "Tea", Quantity: "1", Amount: 350, VATRate: "NORMAL"},
			{Kind: fiscalsign.ItemArticle, Name: "Correction", Quantity: "-1", Amount: -150, VATRate: "NORMAL"}}}, "op")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range [][2]string{{"-1", "-3.50"}, {"1", "1.50"}} {
		if c := req.CbChargeItems[i]; string(c.Quantity) != want[0] || string(c.Amount) != want[1] {
			t.Errorf("item %d: %s x %s", i, c.Quantity, c.Amount)
		}
	}
}
