package fiskaltrust

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
)

// Production against a scripted service (ut-docs#8921, #8923). No request
// leaves the test.

const (
	liveBox   = "11111111-2222-4333-8444-555555555555"
	livePosID = "99999999-2222-4333-8444-555555555555"
)

// queueDoer is a queue: stopped until it gets a start receipt.
type queueDoer struct {
	reqs    []Request
	running bool
	closed  bool // stopped for good: a start receipt does nothing
	lost    bool // the start receipt arrives, its answer does not
	status  int  // != 0: every answer
}

func caseOf(r Request) uint64 {
	var b struct {
		Case uint64 `json:"ftReceiptCase"`
	}
	_ = json.Unmarshal(r.Body, &b)
	return b.Case
}

func (q *queueDoer) Do(r Request) (Response, error) {
	q.reqs = append(q.reqs, r)
	if q.status != 0 {
		return Response{Status: q.status, Body: []byte(`{}`)}, nil
	}
	start := caseOf(r) == ReceiptCaseInitialOperation
	if start {
		q.running = !q.closed
		if q.lost {
			q.lost = false
			return Response{}, errors.New("lost")
		}
	}
	state := uint64(0x4445_0000_0000_0000)
	if !q.running {
		state |= 1
	}
	var b struct {
		Ref string `json:"cbReceiptReference"`
	}
	_ = json.Unmarshal(r.Body, &b)
	body, _ := json.Marshal(map[string]any{
		"ftQueueID": liveBox, "ftQueueItemID": liveBox, "ftQueueRow": 1, "ftCashBoxIdentification": "x",
		"cbReceiptReference": b.Ref, "ftReceiptIdentification": "ft1#", "ftReceiptMoment": "2026-12-03T10:00:00Z",
		"ftState": state, "ftSignatures": []any{},
	})
	return Response{Status: 201, Body: body}, nil
}

func (q *queueDoer) starts() (n int) {
	for _, r := range q.reqs {
		if caseOf(r) == ReceiptCaseInitialOperation {
			n++
		}
	}
	return n
}

func liveProvider(q *queueDoer, st Store, posID string) *Provider {
	return New(Config{Environment: EnvProduction, CashBoxID: liveBox, AccessToken: NewSecret("made-up"), PosSystemID: posID, Store: st,
		Now: func() time.Time { return time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC) }}, q)
}

// Each environment carries its own PosSystemId, and only its own. The live id
// is written out here, so that a change of it needs a second look.
func TestLive_OurPosSystemIDPerEnvironment(t *testing.T) {
	const live = "9051d1ed-2a01-4b70-97d0-b2ee897b6f36"
	if ProductionPosSystemID != live || SandboxPosSystemID == live {
		t.Fatalf("production id %q, sandbox id %q", ProductionPosSystemID, SandboxPosSystemID)
	}
	for env, want := range map[string]string{EnvProduction: live, EnvSandbox: SandboxPosSystemID} {
		q := &queueDoer{}
		New(Config{Environment: env, CashBoxID: liveBox, AccessToken: NewSecret("made-up")}, q).Status()
		if len(q.reqs) != 1 || q.reqs[0].Header[HeaderPosSystemID] != want {
			t.Errorf("%s: %d requests, wrong PosSystemId", env, len(q.reqs))
		}
	}
}

// Open in production is what the sandbox exports of 2026-12-27 have shown.
// Deposit refunds and corrections of earlier sales are not among it.
func TestLive_WhatIsOpenInProduction(t *testing.T) {
	if !ProductionReturnsProven || !ProductionRecordsProven {
		t.Error("returns, closed days and cash movements are proven but closed")
	}
	p := liveProvider(&queueDoer{running: true}, NewMemStore(), "")
	if MaySendDepositRefund(EnvProduction) || p.mayAmend() {
		t.Error("a deposit refund or a correction would go to production")
	}
}

func TestLive_AddressesNeverMix(t *testing.T) {
	q := &queueDoer{}
	liveProvider(q, NewMemStore(), livePosID).Status()
	New(Config{Environment: EnvSandbox, CashBoxID: liveBox, AccessToken: NewSecret("made-up")}, q).Status()
	if len(q.reqs) != 2 || !strings.HasPrefix(q.reqs[0].URL, "https://possystem-api.fiskaltrust.eu/") || q.reqs[0].Header[HeaderPosSystemID] != livePosID ||
		!strings.HasPrefix(q.reqs[1].URL, "https://possystem-api-sandbox.fiskaltrust.eu/") || q.reqs[1].Header[HeaderPosSystemID] != SandboxPosSystemID {
		t.Errorf("%d requests, wrong address or PosSystemId", len(q.reqs))
	}
}

// Only the explicit start sends the start receipt: not a sale, not a test.
func TestLive_StartReceiptOnlyWhenAsked(t *testing.T) {
	q := &queueDoer{}
	p := liveProvider(q, NewMemStore(), livePosID)
	p.Status()
	p.Register()
	p.ZeroReceipt("Z", time.Time{})
	if q.starts() != 0 {
		t.Fatal("started without being asked")
	}
	if res := p.StartQueue(); res.Kind != tseprovider.KindOK || q.starts() != 1 || p.QueueState() != QueueReady {
		t.Fatalf("start %+v, %d sent, state %q", res, q.starts(), p.QueueState())
	}
	if res := p.StartQueue(); res.Kind != tseprovider.KindOK || q.starts() != 1 {
		t.Errorf("again: %+v, %d sent", res, q.starts())
	}
}

// A wiped till or a second one has no note that the queue runs. It asks the
// queue first and sends no second start receipt.
func TestLive_WipedTillDoesNotStartTwice(t *testing.T) {
	q := &queueDoer{running: true}
	p := liveProvider(q, NewMemStore(), livePosID)
	if res := p.StartQueue(); res.Kind != tseprovider.KindOK || q.starts() != 0 || p.QueueState() != QueueReady {
		t.Errorf("%+v, %d sent, state %q", res, q.starts(), p.QueueState())
	}
}

func TestLive_LostAnswer(t *testing.T) {
	q := &queueDoer{lost: true}
	st := NewMemStore()
	if res := liveProvider(q, st, livePosID).StartQueue(); res.Kind == tseprovider.KindOK {
		t.Fatal("a lost answer passed")
	}
	if res := liveProvider(q, st, livePosID).StartQueue(); res.Kind != tseprovider.KindOK || q.starts() != 1 {
		t.Errorf("%+v, %d sent", res, q.starts())
	}
}

// A stopped queue answers like one that never started, and a second start
// receipt "does not start the Queue again" (fiskaltrust, Queue Lifecycle). The
// shop then needs a new CashBox; it must not look started.
func TestLive_StoppedForGood(t *testing.T) {
	q := &queueDoer{closed: true}
	p := liveProvider(q, NewMemStore(), livePosID)
	for range 2 {
		if res := p.StartQueue(); res.Kind != tseprovider.KindUnreachable || res.Reason != "queue_closed" || q.starts() != 1 ||
			p.QueueState() != QueueOutOfService || p.QueueReason() != "queue_closed" {
			t.Fatalf("%+v, %d sent, %q %q", res, q.starts(), p.QueueState(), p.QueueReason())
		}
	}
}

// When the queue cannot be asked, nothing is started.
func TestLive_NoStartWithoutAnAnswer(t *testing.T) {
	for _, status := range []int{401, 422, 503} {
		q := &queueDoer{status: status}
		if res := liveProvider(q, NewMemStore(), livePosID).StartQueue(); res.Kind == tseprovider.KindOK || q.starts() != 0 {
			t.Errorf("%d: %+v, %d sent", status, res, q.starts())
		}
	}
}

// The switch for closed days and cash movements works: closed sends nothing.
func TestLive_RecordSwitch(t *testing.T) {
	q := &queueDoer{running: true}
	rec := Record{ID: "z-1", Kind: RecordDayClose, At: time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC)}
	p := liveProvider(q, NewMemStore(), livePosID)
	if res := p.Record(rec); res.Kind != tseprovider.KindUnreachable || len(q.reqs) != 0 {
		t.Errorf("closed: %+v", res)
	}
	p.cfg.AllowProductionRecords = true
	if res := p.Record(rec); res.Kind != tseprovider.KindOK {
		t.Errorf("open: %+v", res)
	}
}
