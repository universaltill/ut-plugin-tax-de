package fiskaltrust

import "github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"

// KeptReceipt is one accepted receipt that is not a sale, for the till to keep
// (contract 1.27.0). Signatures is fiskaltrust's list as it came.
type KeptReceipt struct {
	Ref        string          `json:"receipt_ref"`
	Kind       string          `json:"kind"` // start, check, day_close or cash_movement
	ReceiptNo  string          `json:"receipt_no"`
	QueueID    string          `json:"queue_id"`
	SignedAt   string          `json:"signed_at"`
	Signatures []KeptSignature `json:"signatures"`
}

// KeptSignature is one entry of ftSignatures.
type KeptSignature struct {
	Format  uint64 `json:"format"`
	Type    uint64 `json:"type"`
	Caption string `json:"caption"`
	Data    string `json:"data"`
}

const (
	KeptStart = "start"
	KeptCheck = "check"
)

// keep notes the receipt in body when fiskaltrust accepted it.
func (p *Provider) keep(kind, ref string, body []byte, o Outcome) {
	if o.Result.Kind != tseprovider.KindOK {
		return
	}
	rr, ok := decodeReceipt(body, ref)
	if !ok {
		return
	}
	k := KeptReceipt{Ref: ref, Kind: kind, ReceiptNo: rr.FtReceiptIdentification, QueueID: rr.FtQueueID, SignedAt: rr.FtReceiptMoment, Signatures: []KeptSignature{}}
	for _, s := range rr.FtSignatures {
		k.Signatures = append(k.Signatures, KeptSignature{Format: s.FtSignatureFormat, Type: s.FtSignatureType, Caption: s.Caption, Data: s.Data})
	}
	p.kept = append(p.kept, k)
}

// Kept lists the accepted receipts of this call that are not a sale.
func (p *Provider) Kept() []KeptReceipt { return p.kept }
