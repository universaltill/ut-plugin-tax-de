package fiskaltrust_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust/ftstub"
)

// Initial-operation receipt (a fresh sandbox queue answers ftState
// 0x4445000000000001 until it got its start receipt). All against ftstub.

const wantInitCase = uint64(0x4445_2000_0000_4001)

func initKey() string { return fiskaltrust.InitSentKey(fiskaltrust.EnvSandbox, testBox) }

func stateKey() string { return fiskaltrust.QueueStateKey(fiskaltrust.EnvSandbox, testBox) }

func isInit(t *testing.T, req fiskaltrust.Request) bool {
	t.Helper()
	return strings.HasSuffix(req.URL, "/sign") && u64(t, decodeSign(t, req)["ftReceiptCase"]) == wantInitCase
}

func countInit(t *testing.T, r *rig) int {
	n := 0
	for _, q := range r.stub.Requests() {
		if isInit(t, q) {
			n++
		}
	}
	return n
}

func countSign(r *rig) int {
	n := 0
	for _, q := range r.stub.Requests() {
		if strings.HasSuffix(q.URL, "/sign") {
			n++
		}
	}
	return n
}

func TestInitConstant(t *testing.T) {
	if fiskaltrust.ReceiptCaseInitialOperation != wantInitCase {
		t.Fatalf("case = %#x, want %#x", fiskaltrust.ReceiptCaseInitialOperation, wantInitCase)
	}
}

func TestInit_OutOfServiceInitSentOnceThenSaleResentOnceSigned(t *testing.T) {
	r := newRig()
	r.stub.SetOutOfService(true)
	ev, res := r.p.Finish(sale())
	if res.Kind != tseprovider.KindOK {
		t.Fatalf("res = %+v", res)
	}
	if ev != ftstub.WantEvidence(1) {
		t.Errorf("evidence %+v", ev)
	}
	var cases []uint64
	var ops []string
	for _, q := range r.stub.Requests() {
		cases = append(cases, u64(t, decodeSign(t, q)["ftReceiptCase"]))
		ops = append(ops, q.Header[fiskaltrust.HeaderOperationID])
	}
	if len(cases) != 3 || cases[0] != fiskaltrust.ReceiptCasePOS || cases[1] != wantInitCase || cases[2] != fiskaltrust.ReceiptCasePOS {
		t.Fatalf("sequence of cases = %#x", cases)
	}
	if ops[0] == ops[2] || ops[0] == ops[1] || ops[1] == ops[2] {
		t.Errorf("operation ids must be distinct (retry gets a new id): %v", ops)
	}
	if v, ok := r.st.Get(initKey()); !ok || v == "" {
		t.Error("init_sent key not stored")
	}
	if v, _ := r.st.Get(stateKey()); v != fiskaltrust.QueueReady {
		t.Errorf("queue state = %q", v)
	}
}

func TestInit_SecondSaleDoesNotReInit(t *testing.T) {
	r := newRig()
	r.stub.SetOutOfService(true)
	r.p.Finish(sale())
	s2 := sale()
	s2.SaleID, s2.ReceiptRef = "sale-2", "R-2"
	if _, res := r.p.Finish(s2); res.Kind != tseprovider.KindOK {
		t.Fatalf("second sale: %+v", res)
	}
	if n := countInit(t, r); n != 1 {
		t.Errorf("init sent %d times", n)
	}
}

func TestInit_NotHealingReportsQueueStoppedNoLoop(t *testing.T) {
	r := newRig()
	r.stub.SetOutOfService(true)
	r.stub.SetInitDoesNotHeal(true)
	ev, res := r.p.Finish(sale())
	if res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_queue_stopped" || ev != (tseprovider.Evidence{}) {
		t.Fatalf("res = %+v ev=%+v", res, ev)
	}
	if got := countSign(r); got != 2 { // sale, init: no re-send of the sale, no third call
		t.Errorf("sign calls = %d, want 2", got)
	}
	// init_sent was set (it reached fiskaltrust): the next sale does not init again
	s2 := sale()
	s2.SaleID, s2.ReceiptRef = "sale-2", "R-2"
	_, res = r.p.Finish(s2)
	if res.Reason != "ft_queue_stopped" || countInit(t, r) != 1 {
		t.Errorf("second sale: %+v inits=%d", res, countInit(t, r))
	}
	if v, _ := r.st.Get(stateKey()); v != fiskaltrust.QueueOutOfService {
		t.Errorf("queue state = %q", v)
	}
	h, _ := r.p.Status()
	if !contains(h.Warnings, "queue_stopped") {
		t.Errorf("status warnings %v", h.Warnings)
	}
}

func TestInit_TransportErrorNotMarkedSoALaterSaleMayRetry(t *testing.T) {
	r := newRig()
	r.stub.SetOutOfService(true)
	r.stub.Next(ftstub.Reply{Status: 201, Body: ftstub.DEResponse(0x4445_2000_0000_0001)}) // sale: stopped
	r.stub.Next(ftstub.Reply{Err: errors.New("dial tcp: boom " + testToken)})              // init: lost
	_, res := r.p.Finish(sale())
	if res.Reason != "ft_queue_stopped" {
		t.Fatalf("res = %+v", res)
	}
	if _, ok := r.st.Get(initKey()); ok {
		t.Error("init_sent set after a transport error")
	}
	if got := countSign(r); got != 2 {
		t.Errorf("sign calls = %d, want 2 (no sale re-send)", got)
	}
	// the next sale may init and then signs
	s2 := sale()
	s2.SaleID, s2.ReceiptRef = "sale-2", "R-2"
	if _, res := r.p.Finish(s2); res.Kind != tseprovider.KindOK {
		t.Errorf("later sale: %+v", res)
	}
}

func TestInit_OnlyTheStoppedFlagTriggersIt(t *testing.T) {
	for _, state := range []uint64{0x4445_2000_0000_0002, 0x4445_2000_0000_0003, 0x4445_2000_0000_0100, 0x4445_2000_0000_0008, 0x4445_2000_0000_0009, 0x4445_2000_EEEE_EEEE} {
		r := newRig()
		r.stub.Next(ftstub.Reply{Status: 201, Body: ftstub.DEResponse(state)})
		r.p.Finish(sale())
		if n := countInit(t, r); n != 0 || len(r.stub.Requests()) != 1 {
			t.Errorf("state %#x: %d inits, %d requests", state, n, len(r.stub.Requests()))
		}
	}
}

func TestInit_NeverSentForHealthySignOrOtherFailures(t *testing.T) {
	r := newRig()
	r.p.Finish(sale())
	r.stub.Next(ftstub.Reply{Status: 503})
	s2 := sale()
	s2.SaleID, s2.ReceiptRef = "sale-2", "R-2"
	r.p.Finish(s2)
	if countInit(t, r) != 0 {
		t.Error("init sent")
	}
}

// The plugin leaves AllowProductionInit off, so neither a sale nor a test
// starts a production queue. Only StartQueue does (live_internal_test.go).
func TestInit_ProductionNeverStartsByItself(t *testing.T) {
	stub := ftstub.New(testBox, testToken)
	stub.SetOutOfService(true)
	p := fiskaltrust.New(fiskaltrust.Config{Environment: fiskaltrust.EnvProduction, CashBoxID: testBox,
		AccessToken: fiskaltrust.NewSecret(testToken)}, stub)
	if _, res := p.Finish(sale()); res.Kind == tseprovider.KindOK {
		t.Errorf("finish: %+v", res)
	}
	if res := p.Register(); res.Kind != tseprovider.KindNotSupported {
		t.Errorf("register: %+v", res)
	}
	for _, r := range stub.Requests() {
		if u64(t, decodeSign(t, r)["ftReceiptCase"]) == wantInitCase {
			t.Error("a start receipt was sent")
		}
	}
}

func TestInit_RequestBodyShape(t *testing.T) {
	r := newRig()
	r.stub.SetOutOfService(true)
	if res := r.p.Register(); res.Kind != tseprovider.KindOK {
		t.Fatalf("register: %+v", res)
	}
	reqs := r.stub.Requests()
	if len(reqs) != 1 {
		t.Fatalf("requests %d", len(reqs))
	}
	body := decodeSign(t, reqs[0])
	if u64(t, body["ftReceiptCase"]) != wantInitCase {
		t.Errorf("case %v", body["ftReceiptCase"])
	}
	ci, ok1 := body["cbChargeItems"].([]any)
	pi, ok2 := body["cbPayItems"].([]any)
	if !ok1 || !ok2 || len(ci) != 0 || len(pi) != 0 {
		t.Errorf("arrays not empty: %s", reqs[0].Body)
	}
	if ref, _ := body["cbReceiptReference"].(string); !strings.HasPrefix(ref, "init-") || len(ref) < 10 {
		t.Errorf("reference %q", ref)
	}
	if u64(t, body["ftReceiptCase"])&fiskaltrust.LateSigningFlag != 0 {
		t.Error("late signing flag sent")
	}
	if m, _ := body["cbReceiptMoment"].(string); m != fixedNow.Format(time.RFC3339) {
		t.Errorf("moment %q", m)
	}
}

func TestRegister_IdempotentAndMarksStore(t *testing.T) {
	r := newRig()
	r.stub.SetOutOfService(true)
	if res := r.p.Register(); res.Kind != tseprovider.KindOK {
		t.Fatalf("first: %+v", res)
	}
	if res := r.p.Register(); res.Kind != tseprovider.KindOK {
		t.Fatalf("second: %+v", res)
	}
	if countInit(t, r) != 1 {
		t.Errorf("inits %d", countInit(t, r))
	}
	if v, _ := r.st.Get(stateKey()); v != fiskaltrust.QueueInitialOperationSent {
		t.Errorf("state %q", v)
	}
}

func TestRegister_NotHealingIsQueueStoppedAndMarked(t *testing.T) {
	r := newRig()
	r.stub.SetOutOfService(true)
	r.stub.SetInitDoesNotHeal(true)
	res := r.p.Register()
	if res.Kind != tseprovider.KindUnreachable || res.Reason != "ft_queue_stopped" {
		t.Fatalf("%+v", res)
	}
	if _, ok := r.st.Get(initKey()); !ok {
		t.Error("not marked")
	}
}

func TestRegister_TransportErrorNotMarked(t *testing.T) {
	r := newRig()
	r.stub.Next(ftstub.Reply{Err: errors.New("x")})
	if res := r.p.Register(); res.Reason != "ft_transport" {
		t.Fatalf("%+v", res)
	}
	if _, ok := r.st.Get(initKey()); ok {
		t.Error("marked after transport error")
	}
}

func TestInit_NoTokenInLogsStoreOrResults(t *testing.T) {
	r := newRig()
	r.stub.SetOutOfService(true)
	r.stub.Next(ftstub.Reply{Status: 201, Body: ftstub.DEResponse(0x4445_2000_0000_0001)})
	r.stub.Next(ftstub.Reply{Status: 401, Body: ftstub.Problem(401, "bad "+testToken, "", testToken)})
	_, res := r.p.Finish(sale())
	all := []string{res.Reason, string(res.Kind)}
	all = append(all, r.log.lines...)
	r2 := newRig()
	r2.stub.SetOutOfService(true)
	r2.p.Finish(sale())
	r2.p.Register()
	all = append(all, r2.log.lines...)
	for _, k := range []string{initKey(), stateKey(), fiskaltrust.QueueReasonKey(fiskaltrust.EnvSandbox, testBox), fiskaltrust.FailedModeKey} {
		for _, st := range []*fiskaltrust.MemStore{r.st, r2.st} {
			v, _ := st.Get(k)
			all = append(all, k, v)
		}
	}
	for _, s := range all {
		if strings.Contains(s, testToken) || strings.Contains(s, "SECRET") {
			t.Fatalf("token leaked: %q", s)
		}
	}
}

func TestClassifyState_StoppedOnlyForTheBareFlag(t *testing.T) {
	// unchanged table; the init trigger is stricter than the classification
	if r, _ := fiskaltrust.ClassifyState(0x4445_2000_0000_0002); r != "ft_failed_mode" {
		t.Error(r)
	}
	if r, _ := fiskaltrust.ClassifyState(0x4445_0000_0000_0001); r != "ft_queue_stopped" {
		t.Error(r)
	}
}

// advancing clock: each Now() call moves 700ms.
type tickClock struct {
	t    time.Time
	step time.Duration
}

func (c *tickClock) Now() time.Time { c.t = c.t.Add(c.step); return c.t }

func TestInit_SlowInitSkipsResendButStillInits(t *testing.T) {
	r := newRig()
	r.stub.SetOutOfService(true)
	clk := &tickClock{t: fixedNow, step: 700 * time.Millisecond}
	r.p = fiskaltrust.New(fiskaltrust.Config{Environment: fiskaltrust.EnvSandbox, CashBoxID: testBox,
		AccessToken: fiskaltrust.NewSecret(testToken), Logger: r.log, Store: r.st, Now: clk.Now}, r.stub)
	_, res := r.p.Finish(sale())
	if res.Reason != "ft_queue_stopped" || res.Kind != tseprovider.KindUnreachable {
		t.Fatalf("res = %+v", res)
	}
	if countInit(t, r) != 1 || countSign(r) != 2 {
		t.Errorf("inits=%d signs=%d, want 1 init and no re-send", countInit(t, r), countSign(r))
	}
	// the queue is healed now: the NEXT sale signs without another init
	s2 := sale()
	s2.SaleID, s2.ReceiptRef = "sale-2", "R-2"
	clk.step = time.Millisecond
	if _, res := r.p.Finish(s2); res.Kind != tseprovider.KindOK || countInit(t, r) != 1 {
		t.Errorf("next sale: %+v inits=%d", res, countInit(t, r))
	}
	if fiskaltrust.ResendBudget != 1300*time.Millisecond {
		t.Errorf("budget %v", fiskaltrust.ResendBudget)
	}
}

func TestInit_OnlyHTTP409CountsAsProcessed(t *testing.T) {
	for _, c := range []struct {
		status int
		marked bool
	}{{409, true}, {422, false}, {401, false}, {500, false}} {
		r := newRig()
		r.stub.Next(ftstub.Reply{Status: c.status, Body: ftstub.Problem(c.status, "x", "", testToken)})
		res := r.p.Register()
		if res.Kind != tseprovider.KindUnreachable {
			t.Errorf("%d: %+v", c.status, res)
		}
		if _, ok := r.st.Get(initKey()); ok != c.marked {
			t.Errorf("%d: marked=%v want %v", c.status, ok, c.marked)
		}
	}
}

func TestInit_OperationIDAndKeyCarryTheCase(t *testing.T) {
	r := newRig()
	r.p.Register()
	if !strings.Contains(fiskaltrust.InitSentKey(fiskaltrust.EnvSandbox, testBox), "4445200000004001") || !strings.HasSuffix(fiskaltrust.InitSentKey(fiskaltrust.EnvSandbox, testBox), testBox) {
		t.Errorf("key %q", fiskaltrust.InitSentKey(fiskaltrust.EnvSandbox, testBox))
	}
	if !strings.HasPrefix(fiskaltrust.InitSentKey(fiskaltrust.EnvSandbox, testBox), fiskaltrust.InitSentKeyPrefix) {
		t.Error("prefix")
	}
	if len(r.stub.Requests()) != 1 {
		t.Fatal("no init")
	}
}

func TestInit_ReplayAfterTransportErrorSendsIdenticalBody(t *testing.T) {
	r := newRig()
	now := fixedNow
	r.p = fiskaltrust.New(fiskaltrust.Config{Environment: fiskaltrust.EnvSandbox, CashBoxID: testBox,
		AccessToken: fiskaltrust.NewSecret(testToken), Logger: r.log, Store: r.st,
		Now: func() time.Time { now = now.Add(time.Minute); return now }}, r.stub)
	r.stub.Next(ftstub.Reply{Err: errors.New("lost")})
	r.p.Register()
	r.p.Register()
	reqs := r.stub.Requests()
	if len(reqs) != 2 || string(reqs[0].Body) != string(reqs[1].Body) {
		t.Fatalf("bodies differ: %s | %s", reqs[0].Body, reqs[1].Body)
	}
	if reqs[0].Header[fiskaltrust.HeaderOperationID] != reqs[1].Header[fiskaltrust.HeaderOperationID] {
		t.Error("operation ids differ")
	}
}

func TestRegister_SkippedWhenQueueAlreadyReady(t *testing.T) {
	r := newRig()
	if _, res := r.p.Finish(sale()); res.Kind != tseprovider.KindOK {
		t.Fatal(res)
	}
	before := len(r.stub.Requests())
	if res := r.p.Register(); res.Kind != tseprovider.KindOK {
		t.Fatalf("%+v", res)
	}
	if len(r.stub.Requests()) != before {
		t.Error("init sent to a running queue")
	}
}

// ut-docs#8956: the queue state belongs to one account in one environment.
func TestQueueState_PerAccountAndEnvironment(t *testing.T) {
	r := newRig()
	if _, res := r.p.Finish(sale()); res.Kind != tseprovider.KindOK {
		t.Fatal(res)
	}
	other := func(env, box string) *fiskaltrust.Provider {
		return fiskaltrust.New(fiskaltrust.Config{Environment: env, CashBoxID: box, AccessToken: fiskaltrust.NewSecret(testToken),
			Store: r.st, Now: func() time.Time { return fixedNow }}, r.stub)
	}
	const box2 = "9b2f8c1a-0d4e-4a7b-9c11-5e6d7f8a9b0d"
	if got := r.p.QueueState(); got != fiskaltrust.QueueReady {
		t.Fatalf("own state %q", got)
	}
	if got := other(fiskaltrust.EnvSandbox, box2).QueueState(); got != "" {
		t.Errorf("another account inherited %q", got)
	}
	if got := other(fiskaltrust.EnvProduction, testBox).QueueState(); got != "" {
		t.Errorf("production inherited the sandbox state %q", got)
	}
	// The new account sends its own start receipt; the first one's stays.
	before := len(r.stub.Requests())
	other(fiskaltrust.EnvSandbox, box2).Register()
	if n := len(r.stub.Requests()) - before; n != 1 {
		t.Errorf("start receipts for the new account = %d, want 1", n)
	}
	if got := r.p.QueueState(); got != fiskaltrust.QueueReady {
		t.Errorf("the first account's state changed to %q", got)
	}
}

// The single value older releases wrote names no account, so it counts for none.
func TestQueueState_OldSharedValueIsUnknown(t *testing.T) {
	r := newRig()
	r.st.Set("ft.queue_state", fiskaltrust.QueueReady)
	if got := r.p.QueueState(); got != "" {
		t.Errorf("state %q, want unknown", got)
	}
	if res := r.p.Register(); res.Kind != tseprovider.KindOK || countInit(t, r) != 1 {
		t.Errorf("register %+v, start receipts %d: the old value skipped it", res, countInit(t, r))
	}
}

// ut-docs#8606: a start receipt that failed is reported, with its reason. The
// next accepted one clears both.
func TestRegister_FailureLeavesStateAndReason(t *testing.T) {
	for name, tc := range map[string]struct {
		reply  ftstub.Reply
		reason string
	}{
		"transport": {ftstub.Reply{Err: errors.New("x")}, "ft_transport"},
		"refused":   {ftstub.Reply{Status: 401, Body: ftstub.Problem(401, "no", "", "")}, "ft_auth"},
		"server":    {ftstub.Reply{Status: 503, Body: []byte("x")}, "ft_http_5xx"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig()
			r.stub.Next(tc.reply)
			r.p.Register()
			if s, why := r.p.QueueState(), r.p.QueueReason(); s != fiskaltrust.QueueOutOfService || why != tc.reason {
				t.Fatalf("state %q reason %q, want out_of_service %q", s, why, tc.reason)
			}
			if res := r.p.Register(); res.Kind != tseprovider.KindOK {
				t.Fatalf("second try %+v", res)
			}
			if s, why := r.p.QueueState(), r.p.QueueReason(); s != fiskaltrust.QueueInitialOperationSent || why != "" {
				t.Errorf("after success: state %q reason %q", s, why)
			}
		})
	}
}

// The note "start receipt sent" of the sandbox never counts for production,
// and the notes tills already hold (all from the sandbox) stay valid.
func TestInitSentKey_PerEnvironment(t *testing.T) {
	const old = "ft.init_sent.4445200000004001." + testBox
	if got := fiskaltrust.InitSentKey(fiskaltrust.EnvSandbox, testBox); got != old {
		t.Errorf("sandbox key %q, want the one already stored, %q", got, old)
	}
	if got := fiskaltrust.InitSentKey(fiskaltrust.EnvProduction, testBox); got == old || !strings.HasSuffix(got, testBox) {
		t.Errorf("production key %q", got)
	}
}
