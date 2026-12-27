package fiskaltrust

import (
	"fmt"
	"time"
)

// Journal types of the classic Middleware API for Germany: the DSFinV-K export
// as a ZIP, and the signing device's complete log as a TAR. The TAR ignores the
// time range. Both proven in the sandbox on 2026-12-27 (ADR-0296 decision 7).
const (
	journalDSFinVK = 0x4445_0000_0000_0002
	journalTAR     = 0x4445_0000_0000_0003
)

// HeaderExportToken carries the access token on this API.
const HeaderExportToken = "accesstoken"

// Exports a till may ask for (contract fiscal.export.ask).
const (
	ExportClosing = "closing"
	ExportDevice  = "device"
)

// ticks is t as .NET counts time: 100 ns steps since the year 1.
func ticks(t time.Time) int64 { return t.Unix()*1e7 + int64(t.Nanosecond())/100 + 621355968000000000 }

// ExportRequest describes the download of an export file. The till makes it: a
// plugin can only hold a small answer, and these files are large. False when there is no such export for this account.
func (p *Provider) ExportRequest(export string, from, to time.Time) (Request, bool) {
	host := map[string]string{EnvSandbox: SandboxExportHost, EnvProduction: ProductionExportHost}[p.cfg.Environment]
	kind := map[string]int64{ExportClosing: journalDSFinVK, ExportDevice: journalTAR}[export]
	if host == "" || kind == 0 || from.IsZero() || !to.After(from) {
		return Request{}, false
	}
	return Request{
		Method: "POST",
		URL:    fmt.Sprintf("https://%s/json/v1/Journal?type=%d&from=%d&to=%d", host, kind, ticks(from), ticks(to)),
		Header: map[string]string{"cashboxid": p.cfg.CashBoxID},
		Token:  p.cfg.AccessToken, // goes out as HeaderExportToken
	}, true
}
