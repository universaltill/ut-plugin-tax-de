package fiscalsign

import (
	"reflect"
	"testing"
)

func TestRegisterSerial_IsPrintedAsText(t *testing.T) {
	for name, c := range map[string]struct {
		qr   string
		want []string
	}{
		"export payload": {"V0;REGISTER-1;Kassenbeleg-V1;Beleg^1.00", []string{"Seriennummer der Kasse: REGISTER-1"}},
		"no serial":      {"V0;;Kassenbeleg-V1;Beleg^1.00", nil},
		"other payload":  {"https://example.test/a;b;c", nil},
	} {
		r := Approved(TSEEvidence{}).WithReceiptQR(c.qr).WithRegisterSerial()
		if r.Receipt == nil || r.Receipt.QRPayload != c.qr || !reflect.DeepEqual(r.Receipt.Lines, c.want) {
			t.Errorf("%s: %+v", name, r.Receipt)
		}
	}
	if r := CannotSign().WithReceiptQR("V0;X;Y;Z").WithRegisterSerial(); r.Receipt != nil {
		t.Errorf("not signed: %+v", r.Receipt)
	}
}
