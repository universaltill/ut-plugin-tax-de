//go:build tsefake

// Package tsefake is a deterministic in-memory tseprovider.Provider for
// tests. It produces no real signature; it exists in test builds only, is
// never in a release, and cannot be selected. No network, no host function,
// no credential field.
package tsefake

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// Marker starts every signature this package produces; the release guard
// greps the built wasm for it.
const Marker = "UT-TSE-FAKE-PROVIDER-NO-REAL-SIGNATURE"

const (
	fixedTime = "2026-01-01T00:00:00Z"
	serial    = "FAKE-TSE-0001"
	clientID  = "FAKE-CLIENT-0001"
	algorithm = "FAKE-NONE"
	exportFmt = "fake-json"
)

type finished struct {
	Tx     int64  `json:"tx"`
	SaleID string `json:"sale_id"`
}

// Fake is the in-memory provider.
type Fake struct {
	registered bool
	open       map[string]bool
	done       []finished
	nextTx     int64
	now        string
	failNext   map[tseprovider.Op]tseprovider.Kind
	fault      string
}

// New returns a registered fake with no history.
func New() *Fake {
	return &Fake{registered: true, open: map[string]bool{}, nextTx: 1, now: fixedTime,
		failNext: map[tseprovider.Op]tseprovider.Kind{}}
}

// FailNext makes the next call of op answer kind k (one-shot).
func (f *Fake) FailNext(op tseprovider.Op, k tseprovider.Kind) { f.failNext[op] = k }

// Fault makes the next call of any op answer unreachable with the reason
// "network", "auth" or "device" (one-shot).
func (f *Fake) Fault(kind string) { f.fault = kind }

// injected returns a failure for op if one is armed.
func (f *Fake) injected(op tseprovider.Op) (tseprovider.Result, bool) {
	if f.fault != "" {
		r := tseprovider.Fail(tseprovider.KindUnreachable, f.fault)
		f.fault = ""
		return r, true
	}
	if k, ok := f.failNext[op]; ok {
		delete(f.failNext, op)
		return tseprovider.Fail(k, "injected"), true
	}
	return tseprovider.Result{}, false
}

func (f *Fake) Capabilities() tseprovider.Capabilities {
	return tseprovider.Capabilities{
		CanSignOffline: true,
		ExportFormats:  []string{exportFmt},
		Supports:       tseprovider.Operations(),
	}
}

func (f *Fake) Start(saleID string) tseprovider.Result {
	if r, ok := f.injected(tseprovider.OpStart); ok {
		return r
	}
	f.open[saleID] = true
	return tseprovider.OK()
}

func (f *Fake) Update(sale tseprovider.Sale) tseprovider.Result {
	if r, ok := f.injected(tseprovider.OpUpdate); ok {
		return r
	}
	return tseprovider.OK()
}

func (f *Fake) Finish(sale tseprovider.Sale) (tseprovider.Evidence, tseprovider.Result) {
	if r, ok := f.injected(tseprovider.OpFinish); ok {
		return tseprovider.Evidence{}, r
	}
	if !f.registered {
		return tseprovider.Evidence{}, tseprovider.Fail(tseprovider.KindUnreachable, "not_registered")
	}
	tx := f.nextTx
	f.nextTx++
	delete(f.open, sale.SaleID)
	f.done = append(f.done, finished{Tx: tx, SaleID: sale.SaleID})
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%v|%v", sale.SaleID, sale.SaleType, sale.VAT, sale.Payments)))
	return tseprovider.Evidence{
		TransactionNumber:  tx,
		SignatureCounter:   2 * tx,
		StartTime:          f.now,
		LogTime:            f.now,
		Signature:          Marker + "-" + hex.EncodeToString(h[:])[:16],
		SignatureAlgorithm: algorithm,
		SerialNumber:       serial,
		ClientID:           clientID,
	}, tseprovider.OK()
}

func (f *Fake) Cancel(saleID string) tseprovider.Result {
	if r, ok := f.injected(tseprovider.OpCancel); ok {
		return r
	}
	delete(f.open, saleID)
	return tseprovider.OK()
}

func (f *Fake) Export(r tseprovider.ExportRange) (tseprovider.Export, tseprovider.Result) {
	if res, ok := f.injected(tseprovider.OpExport); ok {
		return tseprovider.Export{}, res
	}
	in := []finished{}
	for _, d := range f.done {
		if d.Tx >= r.FromTx && d.Tx <= r.ToTx {
			in = append(in, d)
		}
	}
	sort.Slice(in, func(i, j int) bool { return in[i].Tx < in[j].Tx })
	b, _ := json.Marshal(in)
	return tseprovider.Export{Format: exportFmt, Data: b}, tseprovider.OK()
}

func (f *Fake) Status() (tseprovider.Health, tseprovider.Result) {
	if r, ok := f.injected(tseprovider.OpStatus); ok {
		return tseprovider.Health{}, r
	}
	return tseprovider.Health{Registered: f.registered, Usable: f.registered,
		OpenTransactions: len(f.open), SerialNumber: serial}, tseprovider.OK()
}

func (f *Fake) SyncTime(now time.Time) tseprovider.Result {
	if r, ok := f.injected(tseprovider.OpSyncTime); ok {
		return r
	}
	f.now = now.UTC().Format(time.RFC3339)
	return tseprovider.OK()
}

func (f *Fake) Register() tseprovider.Result {
	if r, ok := f.injected(tseprovider.OpRegister); ok {
		return r
	}
	f.registered = true
	return tseprovider.OK()
}

func (f *Fake) Deregister() tseprovider.Result {
	if r, ok := f.injected(tseprovider.OpDeregister); ok {
		return r
	}
	f.registered = false
	return tseprovider.OK()
}
