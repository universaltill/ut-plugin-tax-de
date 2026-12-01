package tseprovider

import (
	"reflect"
	"testing"

	"github.com/universaltill/ut-plugin-tax-de/src/fiscalsign"
)

func TestOperations_ExactlyNineInADROrder(t *testing.T) {
	want := []Op{"start", "update", "finish", "cancel", "export", "status", "sync_time", "register", "deregister"}
	if got := Operations(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Operations() = %v, want %v", got, want)
	}
}

func TestKind_OnlyFiveValid(t *testing.T) {
	for _, k := range []Kind{KindOK, KindNotSupported, KindUnreachable, KindCannotSign, KindNotThisTerminal} {
		if !k.Valid() {
			t.Errorf("%q should be valid", k)
		}
	}
	for _, k := range []Kind{"approved", "declined", ""} {
		if k.Valid() {
			t.Errorf("%q should be invalid", k)
		}
	}
}

func TestKind_SignStatusMatchesFiscalsignConstants(t *testing.T) {
	cases := map[Kind]string{
		KindOK:              fiscalsign.StatusApproved,
		KindUnreachable:     "unreachable",
		KindCannotSign:      "cannot-sign",
		KindNotThisTerminal: "not-this-terminal",
		KindNotSupported:    "unreachable",
	}
	if cases[KindOK] != "approved" {
		t.Fatal("approved constant drifted")
	}
	for k, want := range cases {
		if got := k.SignStatus(); got != want {
			t.Errorf("%q.SignStatus() = %q, want %q", k, got, want)
		}
	}
}

func TestCapabilities_HasExactlyTheSevenADRFlagsPlusSupports(t *testing.T) {
	typ := reflect.TypeOf(Capabilities{})
	want := []string{"NeedsInternet", "CanSignOffline", "ExportFormats", "ManagedByUs", "ExplicitPhases", "LocalComponent", "MonthlyReceiptCap", "Supports"}
	if typ.NumField() != 8 {
		t.Fatalf("fields = %d, want 8", typ.NumField())
	}
	for i, n := range want {
		if typ.Field(i).Name != n {
			t.Errorf("field %d = %s, want %s", i, typ.Field(i).Name, n)
		}
	}
}

func TestProviderInterface_HasNineOpsPlusCapabilities(t *testing.T) {
	if n := reflect.TypeOf((*Provider)(nil)).Elem().NumMethod(); n != 10 {
		t.Fatalf("methods = %d, want 10", n)
	}
}
