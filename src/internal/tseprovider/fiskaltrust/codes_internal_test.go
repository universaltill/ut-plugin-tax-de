package fiskaltrust

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// Every code we send, as fiskaltrust publishes it for Germany (tables and links
// in docs/code-reviews/2026-12-27-fiskaltrust-german-codes.md, read on
// 2026-12-26). The numbers are written out here on purpose: whoever changes one
// compares it with the published table first.
func TestCodes_AsPublished(t *testing.T) {
	const de = 0x4445_2000_0000_0000
	for _, c := range []struct {
		name      string
		got, want uint64
	}{
		{"receipt: point of sale", ReceiptCasePOS, de | 0x0001},
		{"receipt: payment transfer", ReceiptCaseCashTransfer, de | 0x0002},
		{"receipt: zero receipt", ReceiptCaseZero, de | 0x2000},
		{"receipt: daily closing", ReceiptCaseDailyClosing, de | 0x2011},
		{"receipt: start receipt", ReceiptCaseInitialOperation, de | 0x4001},
		{"receipt flag: refund", refundReceiptFlag, 0x0100_0000},
		{"receipt flag: late signing, never sent", LateSigningFlag, 0x0001_0000},
		{"item: article, unknown type of service", itemKind[fiscalsign.ItemArticle].bits, 0x00},
		{"item: discount flag", itemKind[fiscalsign.ItemDiscount].bits, 0x0004_0000},
		{"item: service charge, supply of services", itemKind[fiscalsign.ItemServiceCharge].bits, 0x20},
		{"item: tip", itemKind[fiscalsign.ItemTip].bits, 0x30},
		{"item: voucher", itemKind[fiscalsign.ItemVoucher].bits, 0x40},
		{"item: gift voucher", itemKind[fiscalsign.ItemGiftVoucher].bits, 0x40},
		{"item: cash to bank or safe", itemCaseGeldtransit, 0x4445_2091_0000_00A8},
		{"item: cash paid out", itemCaseAuszahlung, de | 0xA8},
		{"item: deposit refund", itemCaseDepositRefund, de | 0x0012_0000},
		{"item flag: refund", refundItemFlag, 0x0002_0000},
		{"item flag: takeaway", takeawayFlag, 0x0020_0000},
		{"VAT digit: 19 %", vatRate["NORMAL"].nibble, 3},
		{"VAT digit: 7 %", vatRate["REDUCED_1"].nibble, 1},
		{"VAT digit: 10.7 %", vatRate["SPECIAL_RATE_1"].nibble, 4},
		{"VAT digit: 5.5 %", vatRate["SPECIAL_RATE_2"].nibble, 5},
		{"VAT digit: exempt", vatRate["NULL"].nibble, 7},
		{"VAT digit: not taxable", notTaxableNibble, 8},
		{"payment: cash", payItemCaseCash, de | 0x01},
		{"payment: cashless, kind unknown (Unbar)", payItemCaseNonCash, de | 0x0B},
		{"payment: voucher", payItemCaseVoucher, de | 0x06},
	} {
		if c.got != c.want {
			t.Errorf("%s: %#x, published %#x", c.name, c.got, c.want)
		}
	}
	if len(itemKind) != 6 || len(vatRate) != 5 {
		t.Error("a new kind or rate is not in this table")
	}
}

func codesOf(t *testing.T, sale tseprovider.Sale) (items, pays map[uint64]string) {
	t.Helper()
	sale.SaleID, sale.Moment = "s", time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	req, err := New(Config{Environment: EnvSandbox}, nil).buildSale(sale, "op")
	if err != nil {
		t.Fatal(err)
	}
	items, pays = map[uint64]string{}, map[uint64]string{}
	for _, i := range req.CbChargeItems {
		items[i.FtChargeItemCase&0xFFFF_FFFF] = string(i.Amount)
	}
	for _, p := range req.CbPayItems {
		pays[p.FtPayItemCase&0xFFFF_FFFF] = string(p.Amount)
	}
	return items, pays
}

func saleFrom(t *testing.T, payload string) tseprovider.Sale {
	t.Helper()
	var req fiscalsign.Request
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		t.Fatal(err)
	}
	r, err := fiscalsign.BuildReceipt(req, fiscalsign.Options{})
	if err != nil {
		t.Fatal(err)
	}
	items, _ := fiscalsign.ReceiptItems(req, r)
	return tseprovider.Sale{VAT: r.VAT, Payments: r.Payments, VoucherPaid: r.VoucherPaid, NotTaxable: r.NotTaxable, Items: items}
}

// The till's second voucher payment, "gift" (Gift Card), is a voucher too.
func TestCodes_GiftCardAsPayment(t *testing.T) {
	_, pays := codesOf(t, saleFrom(t, `{"tax_inclusive":true,"total":900,"vat_breakdown":[{"rate_bp":1900,"net":900,"tax":144}],
		"payments":[{"method":"gift","amount":400},{"method":"voucher","amount":200},{"method":"card","amount":300}]}`))
	if len(pays) != 2 || pays[0x06] != "6.00" || pays[0x0B] != "3.00" {
		t.Errorf("%v", pays)
	}
}

// A voucher that pays is not "cashless": it has a code of its own.
func TestCodes_VoucherAsPayment(t *testing.T) {
	_, pays := codesOf(t, saleFrom(t, `{"tax_inclusive":true,"total":1000,"vat_breakdown":[{"rate_bp":1900,"net":1000,"tax":160}],
		"payments":[{"method":"voucher","amount":600},{"method":"card","amount":300},{"method":"cash","amount":100}]}`))
	if len(pays) != 3 || pays[0x06] != "6.00" || pays[0x0B] != "3.00" || pays[0x01] != "1.00" {
		t.Errorf("%v", pays)
	}
	_, pays = codesOf(t, saleFrom(t, `{"tax_inclusive":true,"total":600,"vat_breakdown":[{"rate_bp":1900,"net":600,"tax":96}],
		"payments":[{"method":"Voucher","amount":600}]}`))
	if len(pays) != 1 || pays[0x06] != "6.00" {
		t.Errorf("voucher alone: %v", pays)
	}
}

func TestCodes_Takeaway(t *testing.T) {
	items, _ := codesOf(t, saleFrom(t, `{"tax_inclusive":true,"total":900,"payments":[{"method":"cash","amount":900}],
		"vat_breakdown":[{"rate_bp":1900,"net":400,"tax":64},{"rate_bp":700,"net":500,"tax":33}],
		"lines":[{"name":"Coffee","quantity":1,"unit_price":400,"amount":400,"rate_bp":1900},
			{"name":"Cake","quantity":1,"unit_price":600,"discount":100,"amount":500,"rate_bp":700,"takeaway":true}]}`))
	if len(items) != 3 || items[0x03] != "4.00" || items[0x0020_0001] != "6.00" || items[0x0024_0001] != "-1.00" {
		t.Errorf("%v", items)
	}
}

// Without lines the sums are sent. A tip for staff and a gift voucher are not
// taxable (8); goods at 0 % are exempt (7).
func TestCodes_SumsKeepNotTaxableApart(t *testing.T) {
	items, _ := codesOf(t, saleFrom(t, `{"tax_inclusive":true,"total":3000,"vat_breakdown":[{"rate_bp":1900,"net":800,"tax":128},{"rate_bp":0,"net":200}],
		"voucher_issues":[{"amount":2000,"purpose":"multi_purpose"}],
		"payments":[{"method":"cash","amount":3150,"tip_amount":150}]}`))
	if len(items) != 3 || items[0x03] != "8.00" || items[0x07] != "2.00" || items[0x08] != "21.50" {
		t.Errorf("%v", items)
	}
}

// fiskaltrust, Germany, "DSFinV-K Generation", Table 1 (read 2026-12-27) lists
// product group, unit, factor and unit price of an article as mandatory. A
// discount is not an article and carries none.
func TestSale_MandatoryExportFields(t *testing.T) {
	sale := saleFrom(t, `{"tax_inclusive":true,"total":1090,"payments":[{"method":"cash","amount":1090}],
		"vat_breakdown":[{"rate_bp":1900,"net":1090,"tax":174}],
		"lines":[{"name":"Coffee","quantity":2,"unit_price":400,"discount":100,"amount":700,"rate_bp":1900,"group":"Hot drinks","unit":"each"},
			{"name":"Beans","quantity":0.325,"unit_price":1200,"amount":390,"rate_bp":1900,"unit":"kg"}]}`)
	sale.SaleID, sale.Moment = "s", time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	req, err := New(Config{Environment: EnvSandbox}, nil).buildSale(sale, "op")
	if err != nil || len(req.CbChargeItems) != 3 {
		t.Fatalf("%v, %d items", err, len(req.CbChargeItems))
	}
	// Nobody known: the field is left out, not sent as "0".
	if raw, _ := json.Marshal(req); strings.Contains(string(raw), "cbUser") {
		t.Errorf("a cashier nobody named: %s", raw)
	}
	sale.CashierNo = 7
	if known, err := New(Config{Environment: EnvSandbox}, nil).buildSale(sale, "op"); err != nil || known.CbUser != "7" {
		t.Errorf("cashier number: %v %q", err, known.CbUser)
	}
	want := [][4]string{{"Hot drinks", "St\u00fcck", "1", "4.00"}, {"", "", "", ""}, {"", "kg", "1", "12.00"}}
	for i, w := range want {
		c := req.CbChargeItems[i]
		if got := [4]string{c.ProductGroup, c.Unit, string(c.UnitQuantity), string(c.UnitPrice)}; got != w {
			t.Errorf("item %d: %q, want %q", i+1, got, w)
		}
	}
	// Prices before tax: the gross price of one piece is not known exactly.
	net := saleFrom(t, `{"tax_inclusive":false,"total":119,"payments":[{"method":"cash","amount":119}],
		"vat_breakdown":[{"rate_bp":1900,"net":100,"tax":19}],"lines":[{"name":"X","quantity":1,"unit_price":100,"amount":100,"tax":19,"rate_bp":1900,"unit":"each"}]}`)
	net.SaleID, net.Moment = "s", sale.Moment
	if req, err = New(Config{Environment: EnvSandbox}, nil).buildSale(net, "op"); err != nil || len(req.CbChargeItems) != 1 || req.CbChargeItems[0].UnitPrice != "" {
		t.Errorf("%v %+v", err, req.CbChargeItems)
	}
}
