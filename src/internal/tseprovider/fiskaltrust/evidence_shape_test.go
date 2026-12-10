package fiskaltrust

import (
	"strings"
	"testing"
)

// The sandbox run of 2026-12-10 answered a /sign 200 that MapSign refused as
// ft_evidence_missing, and nothing said which check failed. EvidenceShape names
// the failed check and the signature item kinds, never any data.
func TestEvidenceShape_NamesTheFailedCheckAndNeverPrintsData(t *testing.T) {
	const ref = "sale-1"
	body := []byte(`{"ftQueueItemID":"q-1","ftState":4919338167972134913,"cbReceiptReference":"sale-1",
		"ftSignatures":[{"ftSignatureFormat":3,"ftSignatureType":4919338167972134913,"Caption":"x","Data":"SECRET-SIGNATURE-DATA"}]}`)
	got := EvidenceShape(body, ref)
	for _, want := range []string{"state=0x", "country_ok=", "item_id=true", "ref_match=true", "sigs=1", "type=0x", "fmt=0x", "len=21"} {
		if !strings.Contains(got, want) {
			t.Errorf("shape %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "SECRET") || strings.Contains(got, "q-1") || strings.Contains(got, ref) {
		t.Fatalf("shape leaked data: %q", got)
	}
}

func TestEvidenceShape_NotJSONAndEmpty(t *testing.T) {
	if got := EvidenceShape([]byte("<html>"), "r"); !strings.Contains(got, "json=false") {
		t.Errorf("got %q", got)
	}
	if got := EvidenceShape([]byte(`{}`), "r"); !strings.Contains(got, "state=absent") || !strings.Contains(got, "sigs=0") {
		t.Errorf("got %q", got)
	}
}
