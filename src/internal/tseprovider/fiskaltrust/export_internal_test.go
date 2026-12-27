package fiskaltrust

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// exported is the amount in cents that the German export shows for a position:
// that of the request, but negative whenever the quantity is. Seen in the
// sandbox exports of 2026-12-27:
//
//	quantity  1, amount -0.64  ->  -0.64
//	quantity -1, amount -1.20  ->  -1.20
//	quantity -1, amount  0.17  ->  -0.17 (the fault)
//	quantity  1, amount  0.17  ->   0.17
func TestExportedAmount_AsTheSandboxDid(t *testing.T) {
	for _, c := range []struct {
		q, a string
		want int64
	}{{"1", "-0.64", -64}, {"-1", "-1.20", -120}, {"-1", "0.17", -17}, {"1", "0.17", 17}, {"-2.5", "3.00", -300}} {
		if got, ok := exportedCents(ChargeItem{Quantity: json.Number(c.q), Amount: json.Number(c.a)}); !ok || got != c.want {
			t.Errorf("%s x %s = %d, want %d", c.q, c.a, got, c.want)
		}
	}
}

// The export of a day must have the cash total and the turnover per VAT rate of
// the till's own Z report. The day and its figures are those of the sandbox run
// of 2026-12-27, third closing.
func TestExport_AgreesWithTheZReport(t *testing.T) {
	art := func(name, qty string, amount int64, rate string) fiscalsign.Item {
		return fiscalsign.Item{Kind: fiscalsign.ItemArticle, Name: name, Quantity: qty, Amount: amount, VATRate: rate}
	}
	off := func(amount int64, rate string) fiscalsign.Item {
		return fiscalsign.Item{Kind: fiscalsign.ItemDiscount, Quantity: "1", Amount: -amount, VATRate: rate}
	}
	vat := func(kv ...string) (out []fiscalsign.VATAmount) {
		for i := 0; i < len(kv); i += 2 {
			out = append(out, fiscalsign.VATAmount{VATRate: kv[i], Amount: kv[i+1]})
		}
		return out
	}
	pay := func(kind, amount string) []fiscalsign.PaymentAmount {
		return []fiscalsign.PaymentAmount{{PaymentType: kind, Amount: amount}}
	}
	day := []tseprovider.Sale{
		{VAT: vat("NORMAL", "2.04", "REDUCED_1", "3.66"), Payments: pay("CASH", "5.70"),
			Items: []fiscalsign.Item{art("Cola", "2", 240, "NORMAL"), art("Butter", "2", 430, "REDUCED_1"), off(64, "REDUCED_1"), off(36, "NORMAL")}},
		{SaleType: "return", VAT: vat("NORMAL", "1.03"), Payments: pay("CASH", "1.03"), Items: []fiscalsign.Item{art("Cola", "1", 120, "NORMAL"), off(17, "NORMAL")}},
		{SaleType: "return", VAT: vat("REDUCED_1", "1.83"), Payments: pay("CASH", "1.83"), Items: []fiscalsign.Item{art("Butter", "1", 215, "REDUCED_1"), off(32, "REDUCED_1")}},
		{VAT: vat("NULL", "25.00"), NotTaxable: 2500, Payments: pay("CASH", "25.00"), Items: []fiscalsign.Item{{Kind: fiscalsign.ItemGiftVoucher, Quantity: "1", Amount: 2500, VATRate: "NULL"}}},
		{VAT: vat("NORMAL", "3.20"), VoucherPaid: 100, Payments: []fiscalsign.PaymentAmount{{PaymentType: "NON_CASH", Amount: "1.00"}, {PaymentType: "CASH", Amount: "2.20"}}, Items: []fiscalsign.Item{art("Latte", "1", 320, "NORMAL")}},
		{VAT: vat("NORMAL", "4.50"), Payments: pay("NON_CASH", "4.50"), Items: []fiscalsign.Item{art("Sandwich", "1", 450, "NORMAL")}},
		{SaleType: "return", VAT: vat("NORMAL", "4.50"), Payments: pay("NON_CASH", "4.50"), Items: []fiscalsign.Item{art("Sandwich", "1", 450, "NORMAL")}},
		{VAT: vat("NORMAL", "1.15", "NULL", "0.50"), NotTaxable: 50, Payments: pay("CASH", "1.65"),
			Items: []fiscalsign.Item{art("Pepsi", "1", 115, "NORMAL"), {Kind: fiscalsign.ItemTip, Quantity: "1", Amount: 50, VATRate: "NULL"}}},
	}
	p := &Provider{cfg: Config{Environment: EnvSandbox}}
	var cash int64
	turnover := map[string]int64{}
	for i, s := range day {
		s.SaleID, s.Moment = string(rune('a'+i)), time.Now()
		if s.SaleType == "" {
			s.SaleType = "sale"
		}
		req, err := p.buildSale(s, s.SaleID)
		if err != nil {
			t.Fatalf("sale %d: %v", i, err)
		}
		for _, c := range req.CbChargeItems {
			v, ok := exportedCents(c)
			if !ok {
				t.Fatalf("sale %d: %+v", i, c)
			}
			turnover[string(c.VATRate)] += v
		}
		for _, c := range req.CbPayItems {
			if v, _ := cents(c.Amount); c.FtPayItemCase&0xFF == 1 {
				cash += v
			}
		}
	}
	// The till's own figures for these receipts.
	if cash != 3169 || turnover["19"] != 536 || turnover["7"] != 183 || turnover["0"] != 2550 {
		t.Errorf("cash %d, turnover %v", cash, turnover)
	}
}

// A receipt whose positions and payments differ is not signed: what is signed
// cannot be taken back.
func TestBuildSale_RefusesWhatDoesNotAddUp(t *testing.T) {
	p := &Provider{cfg: Config{Environment: EnvSandbox}}
	for _, kind := range []string{"sale", "return"} {
		s := tseprovider.Sale{SaleID: "x", SaleType: kind, Moment: time.Now(),
			VAT:      []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "1.37"}},
			Payments: []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "1.03"}}}
		if _, err := p.buildSale(s, "op"); !errors.Is(err, errUnmapped) {
			t.Errorf("%s: 1.37 against 1.03 paid: %v", kind, err)
		}
	}
}

func TestBalanced_ChecksWhatTheExportShows(t *testing.T) {
	req := ReceiptRequest{
		CbChargeItems: []ChargeItem{{Quantity: "-1", Amount: "-1.20"}, {Quantity: "-1", Amount: "0.17"}},
		CbPayItems:    []PayItem{{Amount: "-1.03"}},
	}
	if balanced(req) {
		t.Error("the fault of 2026-12-27 passes")
	}
	req.CbChargeItems[1].Quantity = "1"
	if !balanced(req) {
		t.Error("the right form is refused")
	}
}
