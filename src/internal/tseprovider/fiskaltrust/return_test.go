package fiskaltrust_test

import (
	"testing"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

const (
	posCase    = 0x4445_2000_0000_0001
	refundFlag = 0x0002_0000 // on items and payments
	fullRefund = 0x0100_0000 // on the receipt
)

// ut-docs#8925: the shape of the published refund examples (Sale_Refund_2 and
// _4): everything negative, flagged on each item, with the original receipt.
func TestFinish_ReturnFollowsThePublishedExamples(t *testing.T) {
	for name, tc := range map[string]struct {
		original *fiscalsign.OriginalSale
		itemized bool
		want     uint64
		ref      any
	}{
		"part of a signed sale":     {&fiscalsign.OriginalSale{SaleID: "o-1", Signed: true}, true, posCase, "o-1"},
		"all of a signed sale":      {&fiscalsign.OriginalSale{SaleID: "o-1", Signed: true, Full: true}, true, posCase | fullRefund, "o-1"},
		"all of an unsigned sale":   {&fiscalsign.OriginalSale{SaleID: "o-1", Full: true}, true, posCase, nil},
		"without a receipt":         {nil, true, posCase, nil},
		"without lines, sums alone": {nil, false, posCase, nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig()
			s := sale()
			s.SaleType, s.Original = "return", tc.original
			if tc.itemized {
				s.Items = []fiscalsign.Item{
					{Kind: fiscalsign.ItemArticle, Name: "Cake", Quantity: "2", Amount: 1418, VATRate: "NORMAL"},
					{Kind: fiscalsign.ItemDiscount, Name: "Cake", Quantity: "1", Amount: -100, VATRate: "NORMAL"},
				}
			}
			if _, res := r.p.Finish(s); res.Kind != tseprovider.KindOK {
				t.Fatalf("%+v", res)
			}
			m := decodeSign(t, r.stub.Requests()[0])
			if u64(t, m["ftReceiptCase"]) != tc.want || m["cbPreviousReceiptReference"] != tc.ref {
				t.Errorf("case %#x, reference %v", u64(t, m["ftReceiptCase"]), m["cbPreviousReceiptReference"])
			}
			var items, pays float64
			for i, v := range m["cbChargeItems"].([]any) {
				it := v.(map[string]any)
				items += f64(t, it["Amount"])
				// The export gives an amount the sign of its quantity.
				if u64(t, it["ftChargeItemCase"])&refundFlag == 0 || (f64(t, it["Quantity"]) < 0) != (f64(t, it["Amount"]) < 0) {
					t.Errorf("item %d = %v", i, it)
				}
			}
			for i, v := range m["cbPayItems"].([]any) {
				it := v.(map[string]any)
				pays += f64(t, it["Amount"])
				if u64(t, it["ftPayItemCase"])&refundFlag == 0 {
					t.Errorf("payment %d = %v", i, it)
				}
			}
			if d := items + 13.18; d > 0.001 || d < -0.001 || pays != -13.18 {
				t.Errorf("items %v, payments %v, want -13.18", items, pays)
			}
		})
	}
}

// A sale never carries a refund flag or a reference.
func TestFinish_SaleIsNeverARefund(t *testing.T) {
	r := newRig()
	s := sale()
	s.Original = &fiscalsign.OriginalSale{SaleID: "o-1", Signed: true, Full: true}
	r.p.Finish(s)
	m := decodeSign(t, r.stub.Requests()[0])
	it, pay := m["cbChargeItems"].([]any)[0].(map[string]any), m["cbPayItems"].([]any)[0].(map[string]any)
	if _, has := m["cbPreviousReceiptReference"]; has || u64(t, m["ftReceiptCase"]) != posCase || f64(t, it["Amount"]) != 13.18 ||
		(u64(t, it["ftChargeItemCase"])|u64(t, pay["ftPayItemCase"]))&refundFlag != 0 {
		t.Errorf("%v", m)
	}
}
