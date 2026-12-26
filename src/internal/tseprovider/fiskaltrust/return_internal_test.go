package fiskaltrust

import (
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// Until the format is proven, a production return is not sent: it stays
// declared as not signed.
func TestBuildSale_ProductionReturnIsClosed(t *testing.T) {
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
