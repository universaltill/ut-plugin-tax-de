package fiskaltrust

import (
	"encoding/json"
	"strings"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// askFlag is "receipt request" of the German ftReceiptCase table (read
// 2026-12-27): "Returns the stored response of an already processed receipt
// with the same cbReceiptReference, instead of signing it twice." In the
// sandbox a receipt that was never sent gave a 400 and no signature.
const askFlag = uint64(0x8000_0000)

// nothingStored is the detail of that 400. Its case is only in this text.
const nothingStored = "empty response from middleware"

// AskRecord asks for the stored answer to a cash movement, an order or a
// cleared basket that was sent before. rec must be unchanged: with other lines
// or times the service says that it has nothing (sandbox, 2027-01-02).
// It never has anything signed (ADR-0056, amendment 2, accepted by the
// owner on 2026-12-29 after a sandbox test). Where the account may not send
// one it may not ask either. OK with found false: the service does not
// have the movement.
func (p *Provider) AskRecord(rec Record) (found bool, res tseprovider.Result) {
	defer func() { p.logf("ask", res) }()
	if rec.Kind == RecordDayClose || !p.mayRecord(rec.Kind) {
		return false, tseprovider.NotSupported()
	}
	req, ok := p.recordRequest(rec, recordOperationID(rec.Kind, rec.ID))
	if !ok {
		if rec.Kind != RecordCash {
			return false, tseprovider.NotSupported()
		}
		return false, tseprovider.OK() // Record never sent such a movement
	}
	req.FtReceiptCase |= askFlag
	body, err := json.Marshal(req)
	if err != nil {
		return false, tseprovider.Fail(tseprovider.KindUnreachable, "ft_unmapped_record")
	}
	base, pos, bad, failed := p.precheck()
	if failed {
		return false, bad
	}
	resp, derr := p.call(base, pos, PathSign, askOperationID(rec.ID, p.cfg.Now().UnixNano()), body)
	if derr == nil && resp.Status == 400 && isNothingStored(resp.Body) {
		return false, tseprovider.OK()
	}
	// The answer is an old one, so it says nothing about the queue of today.
	o := MapRecorded(resp.Status, resp.Body, derr, rec.ID)
	p.keep(rec.Kind, rec.ID, resp.Body, o)
	return o.Result.Kind == tseprovider.KindOK, o.Result
}

func isNothingStored(body []byte) bool {
	var pd ProblemDetails
	return len(body) <= maxBodyBytes && json.Unmarshal(body, &pd) == nil && strings.Contains(strings.ToLower(pd.Detail), nothingStored)
}
