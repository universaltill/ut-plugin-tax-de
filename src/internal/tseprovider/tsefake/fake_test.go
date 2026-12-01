//go:build tsefake

package tsefake

import (
	"reflect"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/providertest"
)

const fixtureSignature = "UT-TSE-FAKE-PROVIDER-NO-REAL-SIGNATURE-9ab9e736f7003551"

func newP() tseprovider.Provider { return New() }

func wantEvidence() tseprovider.Evidence {
	return tseprovider.Evidence{TransactionNumber: 1, SignatureCounter: 2,
		StartTime: "2026-01-01T00:00:00Z", LogTime: "2026-01-01T00:00:00Z",
		Signature: fixtureSignature, SignatureAlgorithm: "FAKE-NONE",
		SerialNumber: "FAKE-TSE-0001", ClientID: "FAKE-CLIENT-0001"}
}

func TestContract_Fake_AllOpsPass(t *testing.T) {
	providertest.Run(t, newP, providertest.Expect{FinishEvidence: wantEvidence()})
}

func TestContract_Fake_FinishReturnsTransactionNumber1(t *testing.T) {
	ev, r := New().Finish(providertest.FixtureSale)
	if r.Kind != tseprovider.KindOK || ev.TransactionNumber != 1 || ev.SignatureCounter != 2 {
		t.Fatalf("got %+v %+v", ev, r)
	}
}

func TestContract_Fake_SameInputTwiceSameEvidence(t *testing.T) {
	a, _ := New().Finish(providertest.FixtureSale)
	b, _ := New().Finish(providertest.FixtureSale)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("%+v != %+v", a, b)
	}
}

func TestContract_Fake_StartThenCancelLeavesZeroOpen(t *testing.T) {
	f := New()
	f.Start("s")
	f.Cancel("s")
	if h, _ := f.Status(); h.OpenTransactions != 0 {
		t.Fatalf("open = %d", h.OpenTransactions)
	}
}

func TestContract_Fake_ExportNamesFormatFakeJSON(t *testing.T) {
	f := New()
	f.Finish(providertest.FixtureSale)
	ex, r := f.Export(tseprovider.ExportRange{FromTx: 1, ToTx: 1})
	if r.Kind != tseprovider.KindOK || ex.Format != "fake-json" || string(ex.Data) != `[{"tx":1,"sale_id":"sale-1"}]` {
		t.Fatalf("%+v %+v", ex, r)
	}
	ex, r = f.Export(tseprovider.ExportRange{FromTx: 5, ToTx: 9})
	if r.Kind != tseprovider.KindOK || string(ex.Data) != "[]" {
		t.Fatalf("empty range: %+v %+v", ex, r)
	}
}

func testFailNext(t *testing.T, k tseprovider.Kind) {
	f := New()
	f.FailNext(tseprovider.OpFinish, k)
	ev, r := f.Finish(providertest.FixtureSale)
	if r.Kind != k || !reflect.DeepEqual(ev, tseprovider.Evidence{}) {
		t.Fatalf("got %+v %+v", ev, r)
	}
	if _, r := f.Finish(providertest.FixtureSale); r.Kind != tseprovider.KindOK {
		t.Fatalf("one-shot did not clear: %+v", r)
	}
}

func TestFake_FailNextUnreachable(t *testing.T)     { testFailNext(t, tseprovider.KindUnreachable) }
func TestFake_FailNextCannotSign(t *testing.T)      { testFailNext(t, tseprovider.KindCannotSign) }
func TestFake_FailNextNotThisTerminal(t *testing.T) { testFailNext(t, tseprovider.KindNotThisTerminal) }

func TestFake_NetworkAuthDeviceFaultsAreUnreachableNeverCannotSign(t *testing.T) {
	for _, kind := range []string{"network", "auth", "device"} {
		f := New()
		f.Fault(kind)
		ev, r := f.Finish(providertest.FixtureSale)
		if r.Kind != tseprovider.KindUnreachable || r.Reason != kind || !reflect.DeepEqual(ev, tseprovider.Evidence{}) {
			t.Errorf("%s: %+v %+v", kind, ev, r)
		}
	}
}

func TestFake_DeregisteredFinishIsUnreachable(t *testing.T) {
	f := New()
	f.Deregister()
	_, r := f.Finish(providertest.FixtureSale)
	if r.Kind != tseprovider.KindUnreachable || r.Reason != "not_registered" {
		t.Fatalf("%+v", r)
	}
}

func TestFake_SignatureCarriesNoRealSignatureMarker(t *testing.T) {
	ev, _ := New().Finish(providertest.FixtureSale)
	if !strings.HasPrefix(ev.Signature, Marker) {
		t.Fatalf("signature %q lacks marker", ev.Signature)
	}
}

func TestFake_HasNoCredentialField(t *testing.T) {
	typ := reflect.TypeOf(Fake{})
	for i := 0; i < typ.NumField(); i++ {
		n := strings.ToLower(typ.Field(i).Name)
		for _, bad := range []string{"key", "secret", "token", "password", "pin"} {
			if strings.Contains(n, bad) {
				t.Errorf("field %s looks like a credential", typ.Field(i).Name)
			}
		}
	}
}
