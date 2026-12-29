package fiskaltrust_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust/ftstub"
)

// Every accepted receipt that is not a sale is handed over with its signatures
// as they came. The till keeps them: fiskaltrust alone had them before.
func TestKept_ReceiptsWithoutASale(t *testing.T) {
	kinds := func(p *fiskaltrust.Provider) (out string) {
		for _, r := range p.Kept() {
			if r.Ref == "" || r.ReceiptNo != "ft1#1" || r.QueueID == "" || r.SignedAt == "" || r.Signatures == nil {
				t.Errorf("incomplete: %+v", r)
			}
			out += r.Kind + " "
		}
		return out
	}
	r := newRig()
	r.stub.SetOutOfService(true)
	r.p.StartQueue()
	if got := kinds(r.p); got != "start check " { // the first check was answered "not started": no receipt
		t.Errorf("start: %q", got)
	}
	r = newRig()
	r.p.Record(fiskaltrust.Record{ID: "z-1", Kind: fiskaltrust.RecordDayClose, At: fixedNow})
	r.p.Record(fiskaltrust.Record{ID: "m-1", Kind: fiskaltrust.RecordCash, Movement: fiskaltrust.MovementSkim, At: fixedNow, AmountMinor: -5000})
	r.p.ZeroReceipt("z", fixedNow)
	if got := kinds(r.p); got != "day_close cash_movement check " {
		t.Errorf("records: %q", got)
	}
	if k := r.p.Kept(); k[0].Ref != "z-1" || k[1].Ref != "m-1" {
		t.Errorf("refs %q %q", k[0].Ref, k[1].Ref)
	}
	// The list goes out as it came in.
	sigs := []fiskaltrust.SignatureItem{{FtSignatureFormat: 3, FtSignatureType: 7, Caption: "QR", Data: "V0;x"}}
	r = newRig()
	r.stub.Next(ftstub.Reply{Status: 201, Body: ftstub.WithRef(ftstub.Receipt(0x4445_2000_0000_0000, sigs), "z-2")})
	r.p.Record(fiskaltrust.Record{ID: "z-2", Kind: fiskaltrust.RecordDayClose, At: fixedNow})
	raw, _ := json.Marshal(r.p.Kept())
	if !strings.Contains(string(raw), `"kind":"day_close"`) || !strings.Contains(string(raw), `"signatures":[{"format":3,"type":7,"caption":"QR","data":"V0;x"}]`) || strings.Contains(string(raw), testToken) {
		t.Errorf("%s", raw)
	}
	// A sale is kept with the sale, a refused or lost receipt is none.
	r = newRig()
	r.p.Finish(sale())
	r.stub.Next(ftstub.Reply{Status: 503})
	r.p.Record(fiskaltrust.Record{ID: "z-3", Kind: fiskaltrust.RecordDayClose, At: fixedNow.Add(time.Hour)})
	if got := kinds(r.p); got != "" {
		t.Errorf("kept %q", got)
	}
}
