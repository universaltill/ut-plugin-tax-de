package fiskaltrust

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The provider-scoped net grant (ut-docs#7838, ADR-0226 amendment H1): only
// the sandbox host, only under provider_permissions.fiskaltrust, never in the
// plain permissions list, never a production host.
func TestManifestFiskaltrustGrantIsSandboxOnlyAndProviderScoped(t *testing.T) {
	raw, err := os.ReadFile("../../../../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Permissions         []string            `json:"permissions"`
		ProviderPermissions map[string][]string `json:"provider_permissions"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}

	want := "net:" + SandboxHost
	if len(m.ProviderPermissions) != 1 {
		t.Fatalf("provider_permissions keys = %v, want only fiskaltrust", m.ProviderPermissions)
	}
	got := m.ProviderPermissions["fiskaltrust"]
	if len(got) != 1 || got[0] != want {
		t.Fatalf("provider_permissions.fiskaltrust = %v, want exactly [%s]", got, want)
	}
	for _, p := range m.Permissions {
		if strings.Contains(strings.ToLower(p), "fiskaltrust") {
			t.Errorf("plain permissions must not carry a fiskaltrust grant: %q", p)
		}
	}
	// No production fiskaltrust host anywhere in the manifest: every
	// fiskaltrust host mentioned must be the sandbox one.
	text := strings.ToLower(string(raw))
	if n := strings.Count(text, "fiskaltrust.eu"); n != 1 {
		t.Errorf("manifest mentions fiskaltrust.eu %d times, want 1 (the sandbox grant)", n)
	}
	if strings.Contains(text, "possystem-api.fiskaltrust") || strings.Contains(text, "possystem.fiskaltrust") {
		t.Error("manifest carries a production fiskaltrust host")
	}
	if !strings.Contains(SandboxHost, "sandbox") {
		t.Errorf("SandboxHost %q is not a sandbox host", SandboxHost)
	}
}
