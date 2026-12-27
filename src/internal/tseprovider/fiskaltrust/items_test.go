package fiskaltrust_test

import (
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
)

// ut-docs#8926: the sale goes out line by line. The cases follow the examples
// in the published PosSystem API description.
func TestFinish_SendsTheArticleLines(t *testing.T) {
	r := newRig()
	s := sale()
	s.VAT = []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "10.30"}, {VATRate: "NULL", Amount: "26.50"}, {VATRate: "REDUCED_1", Amount: "3.00"}}
	s.Payments = []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "39.80"}}
	long := strings.Repeat("\u00e4", 1100)
	s.Items = []fiscalsign.Item{
		{Kind: fiscalsign.ItemArticle, Number: "CAP-1", Barcode: "4006381333931", Name: "Cappuccino", Quantity: "2", Amount: 960, VATRate: "NORMAL"},
		{Kind: fiscalsign.ItemDiscount, Number: "CAP-1", Name: "Cappuccino", Quantity: "1", Amount: -60, VATRate: "NORMAL"},
		{Kind: fiscalsign.ItemServiceCharge, Quantity: "1", Amount: 100, VATRate: "NORMAL"},
		{Kind: fiscalsign.ItemTip, Quantity: "1", Amount: 30, VATRate: "NORMAL"},
		{Kind: fiscalsign.ItemGiftVoucher, Quantity: "1", Amount: 2500, VATRate: "NULL"},
		{Kind: fiscalsign.ItemTip, Quantity: "1", Amount: 150, VATRate: "NULL"},
		{Kind: fiscalsign.ItemArticle, Name: long, Quantity: "0.345", Amount: 100, VATRate: "REDUCED_1"},
		{Kind: fiscalsign.ItemVoucher, Quantity: "1", Amount: 200, VATRate: "REDUCED_1"},
	}
	r.p.Finish(s)
	items := decodeSign(t, r.stub.Requests()[0])["cbChargeItems"].([]any)
	want := []struct {
		text             string
		qty, amount, vat float64
		itemCase         uint64
	}{
		{"Cappuccino", 2, 9.60, 19, 0x03},
		{"Discount Cappuccino", 1, -0.60, 19, 0x4_0003},
		{"Service charge", 1, 1, 19, 0x23},
		{"Tip", 1, 0.30, 19, 0x33},
		{"Gift voucher", 1, 25, 0, 0x48},
		{"Tip", 1, 1.50, 0, 0x38},
		{strings.Repeat("\u00e4", 255), 0.345, 1, 7, 0x01},
		{"Voucher", 1, 2, 7, 0x41},
	}
	if len(items) != len(want) {
		t.Fatalf("%d items, want %d", len(items), len(want))
	}
	for i, w := range want {
		it := items[i].(map[string]any)
		if it["Description"] != w.text || f64(t, it["Quantity"]) != w.qty || f64(t, it["Amount"]) != w.amount || f64(t, it["VATRate"]) != w.vat ||
			u64(t, it["ftChargeItemCase"]) != 0x4445_2000_0000_0000|w.itemCase {
			t.Errorf("item %d = %v, want %+v", i, it, w)
		}
	}
	first, last := items[0].(map[string]any), items[7].(map[string]any)
	if first["ProductNumber"] != "CAP-1" || first["ProductBarcode"] != "4006381333931" {
		t.Errorf("product fields = %v", first)
	}
	if _, has := last["ProductNumber"]; has {
		t.Errorf("empty product fields are left out: %v", last)
	}
}

// Items that do not add up to the signed sums are never sent.
func TestFinish_WrongItemsFallBackToTheSums(t *testing.T) {
	for name, item := range map[string]fiscalsign.Item{
		"other sum":    {Kind: fiscalsign.ItemArticle, Name: "a", Quantity: "1", Amount: 1317, VATRate: "NORMAL"},
		"other rate":   {Kind: fiscalsign.ItemArticle, Name: "a", Quantity: "1", Amount: 1318, VATRate: "REDUCED_1"},
		"unknown kind": {Kind: "x", Name: "a", Quantity: "1", Amount: 1318, VATRate: "NORMAL"},
	} {
		r := newRig()
		s := sale()
		s.Items = []fiscalsign.Item{item}
		r.p.Finish(s)
		items := decodeSign(t, r.stub.Requests()[0])["cbChargeItems"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["Description"] != "Sale VAT 19%" || f64(t, items[0].(map[string]any)["Amount"]) != 13.18 {
			t.Errorf("%s: %v", name, items)
		}
	}
}

// The German export takes 255 characters of an article text and 50 of its
// number, its barcode and its group (fiskaltrust, "DSFinV-K", read 2026-12-27).
func TestSale_LengthsOfTheExport(t *testing.T) {
	long := strings.Repeat("\u00e4", 300)
	r := newRig()
	s := sale()
	s.VAT = []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "3.50"}}
	s.Payments = []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "3.50"}}
	s.Items = []fiscalsign.Item{{Kind: fiscalsign.ItemArticle, Name: long, Number: long, Barcode: long, Group: long, Quantity: "1", Amount: 350, RateBP: 1900, VATRate: "NORMAL"}}
	r.p.Finish(s)
	it := decodeSign(t, r.stub.Requests()[0])["cbChargeItems"].([]any)[0].(map[string]any)
	for k, want := range map[string]int{"Description": 255, "ProductNumber": 50, "ProductBarcode": 0, "ProductGroup": 50} {
		v, _ := it[k].(string)
		if got := len([]rune(v)); got != want {
			t.Errorf("%s: %d characters, want %d", k, got, want)
		}
	}
}

// GTIN of the export holds a GTIN: the till also stores its own article number
// as a barcode.
func TestSale_OnlyAGTINIsSentAsOne(t *testing.T) {
	for barcode, want := range map[string]string{"4006381333931": "4006381333931", "40063812": "40063812", "SKU-0001": "", "123": "", "12345678901234567": ""} {
		r := newRig()
		s := sale()
		s.VAT = []fiscalsign.VATAmount{{VATRate: "NORMAL", Amount: "3.50"}}
		s.Payments = []fiscalsign.PaymentAmount{{PaymentType: "CASH", Amount: "3.50"}}
		s.Items = []fiscalsign.Item{{Kind: fiscalsign.ItemArticle, Name: "Tea", Barcode: barcode, Quantity: "1", Amount: 350, VATRate: "NORMAL"}}
		r.p.Finish(s)
		it := decodeSign(t, r.stub.Requests()[0])["cbChargeItems"].([]any)[0].(map[string]any)
		if got, _ := it["ProductBarcode"].(string); got != want {
			t.Errorf("%s: sent %q, want %q", barcode, got, want)
		}
	}
}
