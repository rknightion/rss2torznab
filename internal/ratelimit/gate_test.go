package ratelimit_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/testutil"
)

var t0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

const gap = 10 * time.Second

func newGate(t *testing.T, clk *testutil.FakeClock, st *testutil.MemGateStore, fp string, rnd float64) *ratelimit.Gate {
	t.Helper()
	g, err := ratelimit.New(context.Background(), gap, clk, st, fp, ratelimit.WithRand(func() float64 { return rnd }))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestConcurrentRequestsAreSpaced(t *testing.T) {
	clk := testutil.NewFakeClock(t0)
	st := &testutil.MemGateStore{}
	g := newGate(t, clk, st, "fp", 0)

	var mu sync.Mutex
	var order []int
	starts := map[int]time.Time{}
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := g.Acquire(context.Background(), 0); err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			order = append(order, i)
			starts[i] = clk.Now()
			mu.Unlock()
		}()
		// Queue the goroutines one at a time so first-come order is known.
		if i > 0 {
			clk.WaitForWaiters(t, i)
		} else {
			time.Sleep(20 * time.Millisecond)
		}
	}
	for range 2 {
		clk.Advance(gap)
		time.Sleep(20 * time.Millisecond)
	}
	wg.Wait()
	if len(order) != 3 || order[0] != 0 || order[1] != 1 || order[2] != 2 {
		t.Fatalf("order = %v, want FIFO [0 1 2]", order)
	}
	for i := 1; i < 3; i++ {
		if d := starts[i].Sub(starts[i-1]); d < gap {
			t.Errorf("request %d started %s after the previous, want at least %s", i, d, gap)
		}
	}
	if got := st.State().LastRequestAt; !got.Equal(t0.Add(2 * gap)) {
		t.Errorf("persisted LastRequestAt = %s, want %s", got, t0.Add(2*gap))
	}
}

// slowStore stalls its first save until released, as a busy single-writer database does.
type slowStore struct {
	*testutil.MemGateStore
	once    sync.Once
	inSave  chan struct{}
	release chan struct{}
	clk     *testutil.FakeClock
	stall   time.Duration
}

func (s *slowStore) SaveGate(ctx context.Context, st ratelimit.GateState) error {
	s.once.Do(func() {
		close(s.inSave)
		<-s.release
		s.clk.Advance(s.stall)
	})
	return s.MemGateStore.SaveGate(ctx, st)
}

// A slow save must not shorten the gap: the next send is measured from when the earlier request
// left the gate, after its state was persisted.
func TestSlowSaveDoesNotShortenGap(t *testing.T) {
	clk := testutil.NewFakeClock(t0)
	st := &slowStore{MemGateStore: &testutil.MemGateStore{}, inSave: make(chan struct{}), release: make(chan struct{}), clk: clk, stall: 12 * time.Second}
	g, err := ratelimit.New(context.Background(), gap, clk, st, "fp", ratelimit.WithRand(func() float64 { return 0 }))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	sent := map[string]time.Time{}
	acquire := func(name string, done chan<- struct{}) {
		if err := g.Acquire(context.Background(), 0); err != nil {
			t.Error(err)
		}
		mu.Lock()
		sent[name] = clk.Now()
		mu.Unlock()
		close(done)
	}
	doneA, doneB := make(chan struct{}), make(chan struct{})
	go acquire("a", doneA)
	<-st.inSave // A has stamped and is stuck persisting
	go acquire("b", doneB)
	time.Sleep(50 * time.Millisecond) // B is blocked on the gate's lock, which A holds while saving
	close(st.release)                 // the save returns 12 s later, past B's slot
	<-doneA
	deadline := time.Now().Add(10 * time.Second)
	for done := false; !done; {
		select {
		case <-doneB:
			done = true
		default:
			if time.Now().After(deadline) {
				t.Fatal("B never left the gate")
			}
			time.Sleep(5 * time.Millisecond)
			clk.Advance(time.Second)
		}
	}
	if d := sent["b"].Sub(sent["a"]); d < gap {
		t.Fatalf("B left %s after A, want at least %s", d, gap)
	}
}

func TestPersistedLastRequestDelaysFirstRequest(t *testing.T) {
	clk := testutil.NewFakeClock(t0)
	st := &testutil.MemGateStore{}
	st.Set(ratelimit.GateState{LastRequestAt: t0.Add(-3 * time.Second)})
	g := newGate(t, clk, st, "fp", 0)

	if got, want := g.ExpectedStart(), t0.Add(7*time.Second); !got.Equal(want) {
		t.Fatalf("ExpectedStart = %s, want %s", got, want)
	}
	done := make(chan error, 1)
	go func() { done <- g.Acquire(context.Background(), 0) }()
	clk.WaitForWaiters(t, 1)
	clk.Advance(6 * time.Second)
	select {
	case err := <-done:
		t.Fatalf("released after 6s (err %v), want a 7s wait", err)
	case <-time.After(30 * time.Millisecond):
	}
	clk.Advance(time.Second)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAcquireRefusesWhenWaitTooLong(t *testing.T) {
	clk := testutil.NewFakeClock(t0)
	st := &testutil.MemGateStore{}
	st.Set(ratelimit.GateState{LastRequestAt: t0})
	g := newGate(t, clk, st, "fp", 0)

	err := g.Acquire(context.Background(), 5*time.Second)
	var wtl *ratelimit.WaitTooLongError
	if !errors.As(err, &wtl) {
		t.Fatalf("err = %v, want WaitTooLongError", err)
	}
	if !wtl.ExpectedStart.Equal(t0.Add(gap)) {
		t.Errorf("ExpectedStart = %s, want %s", wtl.ExpectedStart, t0.Add(gap))
	}
	if clk.Waiters() != 0 {
		t.Error("a refused request must not wait")
	}
	if !st.State().LastRequestAt.Equal(t0) {
		t.Error("a refused request must not move LastRequestAt")
	}
}

func TestRateLimitedBlocksEveryRequest(t *testing.T) {
	clk := testutil.NewFakeClock(t0)
	st := &testutil.MemGateStore{}
	g := newGate(t, clk, st, "fp", 0)

	until := g.RateLimited(context.Background(), time.Hour)
	if !until.Equal(t0.Add(time.Hour)) {
		t.Fatalf("until = %s", until)
	}
	for _, maxWait := range []time.Duration{0, time.Minute} {
		err := g.Acquire(context.Background(), maxWait)
		var be *ratelimit.BlockedError
		if !errors.As(err, &be) || !be.Until.Equal(until) {
			t.Fatalf("Acquire(%s) = %v, want BlockedError until %s", maxWait, err, until)
		}
	}
	if !st.State().BlockedUntil.Equal(until) {
		t.Errorf("persisted BlockedUntil = %s", st.State().BlockedUntil)
	}
	// A new gate on the same store (a restart) is still blocked.
	g2 := newGate(t, clk, st, "fp", 0)
	if err := g2.Acquire(context.Background(), 0); err == nil {
		t.Error("restarted gate admitted a request during a block")
	}
	clk.Advance(time.Hour)
	if err := g.Acquire(context.Background(), 0); err != nil {
		t.Errorf("after the block: %v", err)
	}
}

func TestBackoffBounds(t *testing.T) {
	cases := []struct {
		n int
		d time.Duration
	}{
		{1, 30 * time.Minute}, {2, time.Hour}, {3, 2 * time.Hour}, {4, 4 * time.Hour},
		{5, 6 * time.Hour}, {6, 6 * time.Hour}, {40, 6 * time.Hour}, {1 << 30, 6 * time.Hour},
	}
	for _, c := range cases {
		for _, r := range []float64{0, 0.25, 0.5, 0.999999} {
			got := ratelimit.Backoff(c.n, func() float64 { return r })
			if got < c.d/2 || got > c.d {
				t.Errorf("Backoff(%d) with rnd %v = %s, want within [%s, %s]", c.n, r, got, c.d/2, c.d)
			}
		}
	}
	if got := ratelimit.Backoff(1, func() float64 { return 0 }); got != 30*time.Minute {
		t.Errorf("rnd 0 should give the full d, got %s", got)
	}
}

func TestConsecutiveFailuresBackOffAndSuccessResets(t *testing.T) {
	clk := testutil.NewFakeClock(t0)
	st := &testutil.MemGateStore{}
	g := newGate(t, clk, st, "fp", 0.5)

	ctx := context.Background()
	want := []time.Duration{22*time.Minute + 30*time.Second, 45 * time.Minute, 90 * time.Minute}
	for i, w := range want {
		until := g.Fail(ctx, "block_page")
		if got := until.Sub(clk.Now()); got != w {
			t.Fatalf("failure %d blocks for %s, want %s", i+1, got, w)
		}
		clk.Advance(w)
	}
	if got := g.State().Failures; got != 3 {
		t.Fatalf("Failures = %d", got)
	}
	g.Success(ctx)
	if got := st.State().Failures; got != 0 {
		t.Fatalf("persisted Failures after success = %d", got)
	}
	if got := g.Fail(ctx, "challenge").Sub(clk.Now()); got != 22*time.Minute+30*time.Second {
		t.Errorf("first failure after a success blocks for %s", got)
	}
}

func TestAuthFailureLatchClearsOnlyWithNewFingerprint(t *testing.T) {
	clk := testutil.NewFakeClock(t0)
	st := &testutil.MemGateStore{}
	g := newGate(t, clk, st, "key-one", 0)
	g.AuthFail(context.Background())

	var af *ratelimit.AuthFailedError
	if err := g.Acquire(context.Background(), 0); !errors.As(err, &af) {
		t.Fatalf("Acquire after auth failure = %v", err)
	}
	clk.Advance(48 * time.Hour)
	if err := g.Acquire(context.Background(), 0); !errors.As(err, &af) {
		t.Fatalf("auth latch expired with time: %v", err)
	}
	same := newGate(t, clk, st, "key-one", 0)
	if err := same.Acquire(context.Background(), 0); !errors.As(err, &af) {
		t.Fatalf("restart with the same key = %v, want still latched", err)
	}
	changed := newGate(t, clk, st, "key-two", 0)
	if err := changed.Acquire(context.Background(), 0); err != nil {
		t.Fatalf("restart with a new key = %v, want admitted", err)
	}
	if st.State().AuthFailed {
		t.Error("cleared latch was not persisted")
	}
}

func TestBlockDuringQueueRefusesWaiters(t *testing.T) {
	clk := testutil.NewFakeClock(t0)
	st := &testutil.MemGateStore{}
	st.Set(ratelimit.GateState{LastRequestAt: t0})
	g := newGate(t, clk, st, "fp", 0)

	done := make(chan error, 1)
	go func() { done <- g.Acquire(context.Background(), 0) }()
	clk.WaitForWaiters(t, 1)
	g.RateLimited(context.Background(), time.Hour)
	clk.Advance(gap)
	var be *ratelimit.BlockedError
	if err := <-done; !errors.As(err, &be) {
		t.Fatalf("queued request after a block = %v, want BlockedError", err)
	}
}

func TestOverdueWaitersStillRespectMinGap(t *testing.T) {
	clk := testutil.NewFakeClock(t0)
	st := &testutil.MemGateStore{}
	st.Set(ratelimit.GateState{LastRequestAt: t0})
	g := newGate(t, clk, st, "fp", 0)

	var mu sync.Mutex
	var order []int
	starts := map[int]time.Time{}
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := g.Acquire(context.Background(), 0); err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			order = append(order, i)
			starts[i] = clk.Now()
			mu.Unlock()
		}()
		clk.WaitForWaiters(t, i+1)
	}
	// The process was suspended: both slots (t0+10s and t0+20s) are overdue when it resumes.
	clk.Advance(25 * time.Second)
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	got := len(order)
	mu.Unlock()
	if got != 1 {
		t.Fatalf("%d requests released at once after the resume, want 1", got)
	}
	clk.Advance(gap)
	wg.Wait()
	if len(order) != 2 || order[0] != 0 || order[1] != 1 {
		t.Fatalf("order = %v, want FIFO [0 1]", order)
	}
	if d := starts[1].Sub(starts[0]); d < gap {
		t.Errorf("second request started %s after the first, want at least %s", d, gap)
	}
	if got := st.State().LastRequestAt; !got.Equal(starts[1]) {
		t.Errorf("persisted LastRequestAt = %s, want %s", got, starts[1])
	}
}
