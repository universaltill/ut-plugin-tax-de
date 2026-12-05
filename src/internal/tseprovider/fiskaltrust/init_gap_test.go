package fiskaltrust_test

import (
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust/ftstub"
)

// stillStoppedDoer answers the initial-operation receipt as healthy but keeps
// answering every ordinary sale with the out-of-service state, so a re-send of
// the sale can never succeed. It counts the /sign calls.
type stillStoppedDoer struct {
	t     *testing.T
	inner *ftstub.Stub
	signs int
}

func (d *stillStoppedDoer) Do(req fiskaltrust.Request) (fiskaltrust.Response, error) {
	d.signs++
	m := decodeSign(d.t, req)
	if u64(d.t, m["ftReceiptCase"]) == fiskaltrust.ReceiptCasePOS {
		ref, _ := m["cbReceiptReference"].(string)
		return fiskaltrust.Response{Status: 201, Body: ftstub.WithRef(ftstub.Receipt(0x4445_0000_0000_0001, nil), ref)}, nil
	}
	return d.inner.Do(req)
}

// TestInit_RetryBoundIsExactlyOneResend: when the queue still answers stopped
// after a healthy init, the sale is re-sent ONCE (sale, init, re-send = 3
// calls), never in a loop, and is declared unsigned.
func TestInit_RetryBoundIsExactlyOneResend(t *testing.T) {
	r := newRig()
	d := &stillStoppedDoer{t: t, inner: r.stub}
	p := fiskaltrust.New(fiskaltrust.Config{
		Environment: fiskaltrust.EnvSandbox, CashBoxID: testBox, AccessToken: fiskaltrust.NewSecret(testToken),
		Logger: r.log, Store: r.st, Now: func() time.Time { return fixedNow },
	}, d)
	ev, res := p.Finish(sale())
	if res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_queue_stopped" || ev != (tseprovider.Evidence{}) {
		t.Fatalf("res=%+v ev=%+v", res, ev)
	}
	if d.signs != 3 {
		t.Errorf("/sign calls = %d, want exactly 3 (sale, init, one re-send)", d.signs)
	}
}
