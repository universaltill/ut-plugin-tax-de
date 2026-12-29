package fiskaltrust

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The provider-scoped net grant (ut-docs#7838, #8921): exactly these hosts,
// only under provider_permissions.fiskaltrust, never as a plain permission,
// and only with a till that knows all of them.
func TestManifestFiskaltrustGrantIsProviderScoped(t *testing.T) {
	raw, err := os.ReadFile("../../../../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		MinPOSVersion       string              `json:"min_pos_version"`
		Permissions         []string            `json:"permissions"`
		ProviderPermissions map[string][]string `json:"provider_permissions"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"fiskaltrust": {"net:" + SandboxHost, "net:" + ProductionHost, "net:" + SandboxExportHost, "net:" + ProductionExportHost}}
	if !reflect.DeepEqual(m.ProviderPermissions, want) {
		t.Errorf("provider_permissions = %v, want %v", m.ProviderPermissions, want)
	}
	for _, p := range m.Permissions {
		if strings.Contains(strings.ToLower(p), "fiskaltrust") {
			t.Errorf("plain permission %q", p)
		}
	}
	if m.MinPOSVersion != "0.48.0" {
		t.Errorf("min_pos_version %q: an older till refuses the export hosts", m.MinPOSVersion)
	}
	if SandboxBaseURL != "https://"+SandboxHost+"/v2" || ProductionBaseURL != "https://"+ProductionHost+"/v2" {
		t.Error("a base address is not on its granted host")
	}
}
