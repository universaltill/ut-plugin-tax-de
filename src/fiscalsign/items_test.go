package fiscalsign

import (
	"encoding/json"
	"reflect"
	"testing"
)

func yes() *bool { b := true; return &b }
func no() *bool  { b := false; return &b }

func line(name, qty string, unit, disc, amount, tax int64, rate int) Line {
	return Line{Number: "n-" + name, Name: name, Quantity: json.Number(qty), UnitPrice: unit, Discount: disc, Amount: amount, Tax: tax, RateBP: rate}
}

// sums is the items' gross per rate.
func sums(items []Item) map[int]int64 {
	m := map[int]int64{}
	for _, i := range items {
		m[i.RateBP] += i.Amount
	}
	return m
}

func TestBuildItems_ArticlesAndLineDiscount(t *testing.T) {
	req := Request{SaleID: "s", TaxInclusive: yes(), Total: 1200,
		VATBreakdown: []VATLine{{RateBP: 700, Net: 300, Tax: 20}, {RateBP: 1900, Net: 900, Tax: 144}},
		Lines:        []Line{line("Cappuccino", "2", 480, 60, 900, 144, 1900), line("Croissant", "1", 300, 0, 300, 20, 700)}}
	got, ok := BuildItems(req)
	want := []Item{
		{Kind: ItemArticle, Number: "n-Cappuccino", Name: "Cappuccino", Quantity: "2", Amount: 960, RateBP: 1900, UnitPrice: 480},
		{Kind: ItemDiscount, Number: "n-Cappuccino", Name: "Cappuccino", Quantity: "1", Amount: -60, RateBP: 1900},
		{Kind: ItemArticle, Number: "n-Croissant", Name: "Croissant", Quantity: "1", Amount: 300, RateBP: 700, UnitPrice: 300},
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("ok=%v\n got %+v\nwant %+v", ok, got, want)
	}
}

// Whatever the sale holds, the items add up to the same gross per rate as the
// signed sums: that is what makes them safe to send.
func TestBuildItems_SumsAreTheSignedSums(t *testing.T) {
	for name, req := range map[string]Request{
		"sale discount over two rates": {TaxInclusive: yes(), Total: 1100, SaleDiscount: 100,
			VATBreakdown: []VATLine{{RateBP: 700, Net: 300, Tax: 20}, {RateBP: 1900, Net: 900, Tax: 144}},
			Lines:        []Line{line("a", "2", 450, 0, 900, 144, 1900), line("b", "1", 300, 0, 300, 20, 700)}},
		"service charge": {TaxInclusive: yes(), Total: 1320, ServiceCharge: 120,
			VATBreakdown: []VATLine{{RateBP: 700, Net: 330, Tax: 22, ServiceChargeNet: 30, ServiceChargeTax: 2}, {RateBP: 1900, Net: 990, Tax: 158, ServiceChargeNet: 90, ServiceChargeTax: 14}},
			Lines:        []Line{line("a", "2", 450, 0, 900, 144, 1900), line("b", "1", 300, 0, 300, 20, 700)}},
		"exclusive prices": {TaxInclusive: no(), Total: 1190,
			VATBreakdown: []VATLine{{RateBP: 1900, Net: 1000, Tax: 190}},
			Lines:        []Line{line("a", "3", 340, 20, 1000, 190, 1900)}},
		"single-purpose voucher": {TaxInclusive: yes(), Total: 2000,
			VATBreakdown:  []VATLine{{RateBP: 1900, Net: 2000, Tax: 319}},
			VoucherIssues: []VoucherIssue{{Purpose: VoucherPurposeSingle, Amount: 1000, RateBP: 1900}},
			Lines:         []Line{line("a", "1", 1000, 0, 1000, 160, 1900)}},
		"weighed article": {TaxInclusive: yes(), Total: 414,
			VATBreakdown: []VATLine{{RateBP: 700, Net: 414, Tax: 27}},
			Lines:        []Line{line("a", "0.345", 1200, 0, 414, 27, 700)}},
	} {
		req.SaleID = "s"
		want, err := discountedGrossByRate(req, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, ok := BuildItems(req)
		if !ok || !reflect.DeepEqual(sums(got), want) {
			t.Errorf("%s: ok=%v sums %v, want %v (%+v)", name, ok, sums(got), want, got)
		}
	}
}

// No lines, or lines that contradict the sums: no items, so the caller sends
// the sums as before. It never signs the items' own total.
func TestBuildItems_FallsBack(t *testing.T) {
	base := func() Request {
		return Request{SaleID: "s", TaxInclusive: yes(), Total: 900, VATBreakdown: []VATLine{{RateBP: 1900, Net: 900, Tax: 144}},
			Lines: []Line{line("a", "2", 450, 0, 900, 144, 1900)}}
	}
	for name, change := range map[string]func(*Request){
		"older till":          func(r *Request) { r.Lines = nil },
		"another rate":        func(r *Request) { r.Lines[0].RateBP = 700 },
		"a cent off":          func(r *Request) { r.Lines[0].Amount = 899 },
		"negative discount":   func(r *Request) { r.Lines[0].Discount = -1 },
		"no pricing mode":     func(r *Request) { r.TaxInclusive = nil },
		"unreadable quantity": func(r *Request) { r.Lines[0].Quantity = "1e3" },
		"zero quantity":       func(r *Request) { r.Lines[0].Quantity = "0" },
		"name missing":        func(r *Request) { r.Lines[0].Name = "" },
	} {
		r := base()
		change(&r)
		if got, ok := BuildItems(r); ok {
			t.Errorf("%s: got items %+v, want none", name, got)
		}
	}
	if _, ok := BuildItems(base()); !ok {
		t.Error("the unchanged sale must give items")
	}
}

// Tips and gift vouchers are not article lines; ReceiptItems adds them, so that
// the items cover every signed cent.
func TestReceiptItems_CoverTheWholeReceipt(t *testing.T) {
	base := Request{SaleID: "s", TaxInclusive: yes(),
		VATBreakdown: []VATLine{{RateBP: 700, Net: 300, Tax: 20}, {RateBP: 1900, Net: 900, Tax: 144}},
		Lines:        []Line{line("a", "2", 450, 0, 900, 144, 1900), line("b", "1", 300, 0, 300, 20, 700)}}
	for name, tc := range map[string]struct {
		vouchers, tip int64
		recipient     string
		opt           BusinessTipTreatment
	}{
		"plain":                     {},
		"gift voucher":              {vouchers: 2500},
		"employee tip":              {tip: 150, recipient: TipRecipientEmployee},
		"voucher and employee tip":  {vouchers: 2500, tip: 150, recipient: TipRecipientEmployee},
		"business tip, per rate":    {tip: 155, recipient: TipRecipientBusiness},
		"business tip, normal rate": {tip: 155, recipient: TipRecipientBusiness, opt: BusinessTipStandardRate},
	} {
		t.Run(name, func(t *testing.T) {
			req := base
			req.Total = 1200 + tc.vouchers
			if tc.vouchers > 0 {
				req.VoucherIssues = []VoucherIssue{{Purpose: VoucherPurposeMulti, Amount: tc.vouchers}}
			}
			req.Payments = []Payment{{Method: "cash", Amount: req.Total + tc.tip, TipAmount: tc.tip, TipRecipient: tc.recipient}}
			r, err := BuildReceipt(req, Options{BusinessTip: tc.opt})
			if err != nil {
				t.Fatal(err)
			}
			items, ok := ReceiptItems(req, r)
			if !ok {
				t.Fatal("no items")
			}
			got := map[string]int64{}
			var vouchers, tips int64
			for _, i := range items {
				got[i.VATRate] += i.Amount
				switch i.Kind {
				case ItemGiftVoucher:
					vouchers += i.Amount
				case ItemTip:
					tips += i.Amount
				}
			}
			if len(got) != len(r.VAT) || vouchers != tc.vouchers || tips != tc.tip {
				t.Errorf("rates %v, vouchers %d, tips %d", got, vouchers, tips)
			}
			for _, v := range r.VAT {
				if MinorToDecimalString(got[v.VATRate]) != v.Amount {
					t.Errorf("%s: items %d, signed %s", v.VATRate, got[v.VATRate], v.Amount)
				}
			}
		})
	}
	if _, ok := ReceiptItems(Request{}, Receipt{}); ok {
		t.Error("a request without lines has no items")
	}
}

// An article given away was handed over too: it stays on the receipt, at 0.
func TestBuildItems_FreeArticleIsListed(t *testing.T) {
	inclusive := true
	var req Request
	if err := json.Unmarshal([]byte(`{"lines":[
		{"name":"Coffee","quantity":1,"unit_price":350,"amount":350,"rate_bp":1900},
		{"name":"Cookie","quantity":1,"unit_price":0,"amount":0,"rate_bp":700}],
		"vat_breakdown":[{"rate_bp":1900,"net":350,"tax":56}],"total":350}`), &req); err != nil {
		t.Fatal(err)
	}
	req.TaxInclusive = &inclusive
	items, ok := BuildItems(req)
	if !ok || len(items) != 2 || items[1].Name != "Cookie" || items[1].Amount != 0 {
		t.Errorf("ok %v, items %+v", ok, items)
	}
}

// A sale of nothing but a voucher has no article lines. It must still be
// reported as a voucher that was sold, not as turnover.
func TestReceiptItems_OnlyAVoucher(t *testing.T) {
	req := Request{SaleID: "s", TaxInclusive: yes(), Total: 2500, VoucherIssues: []VoucherIssue{{Purpose: VoucherPurposeMulti, Amount: 2500}},
		Payments: []Payment{{Method: "cash", Amount: 2500}}}
	r, err := BuildReceipt(req, Options{})
	if err != nil {
		t.Fatal(err)
	}
	items, ok := ReceiptItems(req, r)
	if !ok || len(items) != 1 || items[0].Kind != ItemGiftVoucher || items[0].Amount != 2500 {
		t.Fatalf("items %+v, %v", items, ok)
	}
}

// Contract 1.32.0 (ut-docs#9086): an article and its discount keep the time the
// line was added.
func TestBuildItems_KeepTheTimeOfTheLine(t *testing.T) {
	var req Request
	if err := json.Unmarshal([]byte(`{"started_at":"2026-12-03T09:28:00Z","tax_inclusive":true,"lines":[
		{"name":"Coffee","quantity":1,"unit_price":350,"discount":50,"amount":300,"rate_bp":1900,"at":"2026-12-03T09:28:00Z"}],
		"vat_breakdown":[{"rate_bp":1900,"net":300,"tax":48}],"total":300}`), &req); err != nil {
		t.Fatal(err)
	}
	items, ok := BuildItems(req)
	if !ok || len(items) != 2 || items[0].At != "2026-12-03T09:28:00Z" || items[1].At != items[0].At || req.StartedAt != items[0].At {
		t.Errorf("ok %v, start %q, items %+v", ok, req.StartedAt, items)
	}
}
