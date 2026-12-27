package fiskaltrust

import (
	"testing"
	"time"
)

// The address of an export file (ut-docs#8977), as it worked in the sandbox on
// 2026-12-27: the parameter is "type" ("ftJournalType" is ignored without an
// error), and from and to are .NET ticks.
func TestExportRequest(t *testing.T) {
	from := time.Date(2026, 12, 26, 22, 0, 0, 0, time.FixedZone("CET", 3600))
	to := time.Date(2026, 12, 27, 21, 0, 0, 0, time.UTC)
	for _, c := range []struct{ env, export, url string }{
		{EnvSandbox, "closing", "https://cloudcashbox-sandbox.fiskaltrust.de/json/v1/Journal?type=4919338167972134914&from=639339156000000000&to=639340020000000000"},
		{EnvProduction, "device", "https://cloudcashbox.fiskaltrust.de/json/v1/Journal?type=4919338167972134915&from=639339156000000000&to=639340020000000000"},
	} {
		p := New(Config{Environment: c.env, CashBoxID: "box", AccessToken: NewSecret("tok")}, nil)
		r, ok := p.ExportRequest(c.export, from, to)
		if !ok || r.Method != "POST" || r.URL != c.url {
			t.Errorf("%s %s = %v %s %s", c.env, c.export, ok, r.Method, r.URL)
		}
		if len(r.Header) != 1 || r.Header["cashboxid"] != "box" || r.Token.Reveal() != "tok" {
			t.Errorf("%s: wrong header or token", c.env)
		}
	}
	for name, c := range map[string]struct {
		env, export string
		from, to    time.Time
	}{
		"unknown export":      {EnvSandbox, "other", from, to},
		"unknown environment": {"", "closing", from, to},
		"no start":            {EnvSandbox, "closing", time.Time{}, to},
		"end before start":    {EnvSandbox, "closing", to, from},
	} {
		if _, ok := New(Config{Environment: c.env, CashBoxID: "box", AccessToken: NewSecret("tok")}, nil).ExportRequest(c.export, c.from, c.to); ok {
			t.Errorf("%s: got a request", name)
		}
	}
}
