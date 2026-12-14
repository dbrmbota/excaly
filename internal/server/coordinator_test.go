package server

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const coordinatorWait = 2 * time.Second

func farDeadline() time.Time { return time.Now().Add(time.Minute) }

func mustEnqueue(t *testing.T, c *renderCoordinator) *renderJob {
	t.Helper()
	job, err := c.enqueue([]byte(`{"scene":{}}`), "image/png", farDeadline())
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	return job
}

func requireRenderError(t *testing.T, err error, want *renderError) {
	t.Helper()
	var got *renderError
	if !errors.As(err, &got) || got.Code != want.Code {
		t.Fatalf("error = %v, want code %q", err, want.Code)
	}
}

func requireDone(t *testing.T, job *renderJob) renderResult {
	t.Helper()
	select {
	case <-job.done:
		return job.result
	case <-time.After(coordinatorWait):
		t.Fatal("job did not finish")
		return renderResult{}
	}
}

func requireNotDone(t *testing.T, job *renderJob) {
	t.Helper()
	select {
	case <-job.done:
		t.Fatal("job finished early")
	default:
	}
}

func requireWake(t *testing.T, s *renderStream) {
	t.Helper()
	select {
	case <-s.wake:
	case <-time.After(coordinatorWait):
		t.Fatal("stream was not woken")
	}
}

func requireNoWake(t *testing.T, s *renderStream) {
	t.Helper()
	select {
	case <-s.wake:
		t.Fatal("unexpected wake")
	default:
	}
}

func TestRenderErrorStatuses(t *testing.T) {
	cases := map[*renderError]int{
		errRenderNoTab:           409,
		errRenderBusy:            409,
		{Code: "export_failed"}:  422,
		errRenderTabDisconnected: 502,
		{Code: "invalid_result"}: 502,
		errRenderTimeout:         504,
		errRenderShuttingDown:    503,
	}
	for err, want := range cases {
		if got := err.status(); got != want {
			t.Errorf("%s status = %d, want %d", err.Code, got, want)
		}
	}
}

func TestEnqueueWithoutStreamsIsNoTab(t *testing.T) {
	c := newRenderCoordinator()
	_, err := c.enqueue(nil, "image/png", farDeadline())
	requireRenderError(t, err, errRenderNoTab)
}

func TestEnqueueWakesOnlyTargetAndDispatchesOnce(t *testing.T) {
	c := newRenderCoordinator()
	a, b := c.connect(), c.connect()
	job := mustEnqueue(t, c)

	requireWake(t, a)
	requireNoWake(t, b)
	if id, ok := c.takeDispatch(b); ok {
		t.Fatalf("non-target took dispatch %q", id)
	}
	id, ok := c.takeDispatch(a)
	if !ok || id != job.id {
		t.Fatalf("takeDispatch = %q, %v; want %q", id, ok, job.id)
	}
	if id, ok := c.takeDispatch(a); ok {
		t.Fatalf("second takeDispatch returned %q", id)
	}
}

func TestStaleWakeCannotReplayOrStealNextRequest(t *testing.T) {
	c := newRenderCoordinator()
	a := c.connect()
	first := mustEnqueue(t, c)
	if _, ok := c.takeDispatch(a); !ok {
		t.Fatal("first dispatch missing")
	}
	c.finish(first, renderResult{image: renderImage{Data: []byte("x")}})
	if _, ok := c.takeDispatch(a); ok {
		t.Fatal("finished job dispatched again")
	}

	second := mustEnqueue(t, c)
	requireWake(t, a)
	id, ok := c.takeDispatch(a)
	if !ok || id != second.id || id == first.id {
		t.Fatalf("takeDispatch = %q, %v; want second %q", id, ok, second.id)
	}
}

func TestWakeBuffersWhileSSEWriterBusy(t *testing.T) {
	c := newRenderCoordinator()
	a := c.connect()
	job := mustEnqueue(t, c)
	requireWake(t, a)
	c.finish(job, renderResult{err: errRenderTimeout})
	next := mustEnqueue(t, c)
	requireWake(t, a)
	if id, ok := c.takeDispatch(a); !ok || id != next.id {
		t.Fatalf("takeDispatch = %q, %v; want %q", id, ok, next.id)
	}
}

func TestOverlappingEnqueueIsBusyAndDoesNotAdvanceRotation(t *testing.T) {
	c := newRenderCoordinator()
	a, b := c.connect(), c.connect()
	first := mustEnqueue(t, c)
	if first.target != a {
		t.Fatal("first request not sent to A")
	}
	_, err := c.enqueue(nil, "image/png", farDeadline())
	requireRenderError(t, err, errRenderBusy)

	c.finish(first, renderResult{err: errRenderTimeout})
	if second := mustEnqueue(t, c); second.target != b {
		t.Fatal("second request not sent to B after busy rejection")
	}
}

func TestRoundRobinWrapsOverStreams(t *testing.T) {
	c := newRenderCoordinator()
	streams := []*renderStream{c.connect(), c.connect(), c.connect()}
	for i := range 7 {
		job := mustEnqueue(t, c)
		if want := streams[i%3]; job.target != want {
			t.Fatalf("request %d target conn %d, want %d", i, job.target.conn, want.conn)
		}
		c.finish(job, renderResult{err: errRenderTimeout})
	}
}

func TestRotationUnderChurn(t *testing.T) {
	c := newRenderCoordinator()
	a, b, cc := c.connect(), c.connect(), c.connect()

	r1 := mustEnqueue(t, c)
	if r1.target != a {
		t.Fatal("R1 not on A")
	}
	c.disconnect(a, nil)
	requireRenderError(t, requireDone(t, r1).err, errRenderTabDisconnected)

	r2 := mustEnqueue(t, c)
	if r2.target != b {
		t.Fatal("R2 not on B")
	}
	c.finish(r2, renderResult{err: errRenderTimeout})
	c.disconnect(b, nil)
	d := c.connect()

	r3 := mustEnqueue(t, c)
	if r3.target != cc {
		t.Fatal("R3 not on C")
	}
	c.finish(r3, renderResult{err: errRenderTimeout})
	if r4 := mustEnqueue(t, c); r4.target != d {
		t.Fatal("R4 not on new stream D")
	}
}

func TestReconnectIsNewStreamWithoutReplay(t *testing.T) {
	c := newRenderCoordinator()
	a := c.connect()
	job := mustEnqueue(t, c)
	c.disconnect(a, nil)
	requireRenderError(t, requireDone(t, job).err, errRenderTabDisconnected)

	reconnected := c.connect()
	requireNoWake(t, reconnected)
	if id, ok := c.takeDispatch(reconnected); ok {
		t.Fatalf("reconnected stream replayed %q", id)
	}
	if reconnected.conn <= a.conn {
		t.Fatal("reconnect reused connection number")
	}
}

func TestDisconnectOfNonTargetKeepsPendingRequest(t *testing.T) {
	c := newRenderCoordinator()
	a, b := c.connect(), c.connect()
	job := mustEnqueue(t, c)
	c.disconnect(b, nil)
	requireNotDone(t, job)
	if job.target != a {
		t.Fatal("unexpected target")
	}
	c.disconnect(a, nil)
	requireRenderError(t, requireDone(t, job).err, errRenderTabDisconnected)
}

func TestDisconnectWhileReceivingFailsWaiter(t *testing.T) {
	c := newRenderCoordinator()
	a := c.connect()
	job := mustEnqueue(t, c)
	if _, ok := c.reserveResult(job.id); !ok {
		t.Fatal("reserve failed")
	}
	c.disconnect(a, nil)
	requireRenderError(t, requireDone(t, job).err, errRenderTabDisconnected)
	if c.finish(job, renderResult{image: renderImage{Data: []byte("late")}}) {
		t.Fatal("late completion reported terminal transition")
	}
}

func TestInputAndReserveRequireActiveMatchingID(t *testing.T) {
	c := newRenderCoordinator()
	c.connect()
	job := mustEnqueue(t, c)

	if _, ok := c.input("other"); ok {
		t.Fatal("input served for unknown ID")
	}
	got, ok := c.input(job.id)
	if !ok || string(got) != `{"scene":{}}` {
		t.Fatalf("input = %q, %v", got, ok)
	}
	if _, ok := c.reserveResult("other"); ok {
		t.Fatal("reserved unknown ID")
	}
	if _, ok := c.reserveResult(job.id); !ok {
		t.Fatal("first reserve failed")
	}
	if _, ok := c.reserveResult(job.id); ok {
		t.Fatal("second reserve succeeded")
	}
	c.finish(job, renderResult{})
	if _, ok := c.input(job.id); ok {
		t.Fatal("input served after retirement")
	}
	if _, ok := c.reserveResult(job.id); ok {
		t.Fatal("reserve succeeded after retirement")
	}
}

func TestWaitReturnsResult(t *testing.T) {
	c := newRenderCoordinator()
	c.connect()
	job := mustEnqueue(t, c)
	go c.finish(job, renderResult{image: renderImage{Data: []byte("png")}})

	res, err := c.wait(t.Context(), job)
	if err != nil || string(res.image.Data) != "png" {
		t.Fatalf("wait = %+v, %v", res, err)
	}
}

func TestWaitCancellationRetiresAndFreesSlot(t *testing.T) {
	c := newRenderCoordinator()
	c.connect()
	job := mustEnqueue(t, c)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := c.wait(ctx, job); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait error = %v, want context.Canceled", err)
	}
	if _, ok := c.reserveResult(job.id); ok {
		t.Fatal("canceled job still reservable")
	}
	mustEnqueue(t, c)
}

func TestWaitDeadlineTimesOutAndLateResultCannotRetireSuccessor(t *testing.T) {
	c := newRenderCoordinator()
	a, b := c.connect(), c.connect()
	r1, err := c.enqueue(nil, "image/png", time.Now().Add(20*time.Millisecond))
	if err != nil || r1.target != a {
		t.Fatalf("R1 = %v, %v", r1, err)
	}
	if _, err := c.enqueue(nil, "image/png", farDeadline()); err == nil {
		t.Fatal("overlapping R2 accepted")
	}
	res, err := c.wait(t.Context(), r1)
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	requireRenderError(t, res.err, errRenderTimeout)

	r3 := mustEnqueue(t, c)
	if r3.target != b {
		t.Fatal("R3 not on B")
	}
	if _, ok := c.reserveResult(r1.id); ok {
		t.Fatal("late R1 reservation accepted")
	}
	if c.finish(r1, renderResult{image: renderImage{Data: []byte("late")}}) {
		t.Fatal("late R1 completion accepted")
	}
	c.disconnect(a, nil)
	requireNotDone(t, r3)
}

func TestCloseFailsPendingAndRejectsNewRequests(t *testing.T) {
	c := newRenderCoordinator()
	c.connect()
	job := mustEnqueue(t, c)
	c.close()
	requireRenderError(t, requireDone(t, job).err, errRenderShuttingDown)
	_, err := c.enqueue(nil, "image/png", farDeadline())
	requireRenderError(t, err, errRenderShuttingDown)
	c.close()
}

func TestFinishIsExactlyOnceUnderRace(t *testing.T) {
	c := newRenderCoordinator()
	a := c.connect()
	job := mustEnqueue(t, c)
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	attempts := []func(){
		func() { c.disconnect(a, nil) },
		func() { c.close() },
		func() { c.finish(job, renderResult{image: renderImage{Data: []byte("img")}}) },
		func() { c.finish(job, renderResult{err: errRenderTimeout}) },
	}
	for range 4 {
		attempts = append(attempts, func() {
			if _, ok := c.reserveResult(job.id); ok {
				wins.Add(1)
			}
		})
	}
	for _, attempt := range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			attempt()
		}()
	}
	close(start)
	wg.Wait()
	requireDone(t, job)
	if wins.Load() > 1 {
		t.Fatalf("%d reservations succeeded", wins.Load())
	}
	if c.finish(job, renderResult{}) {
		t.Fatal("job finished twice")
	}
	if _, err := c.enqueue(nil, "image/png", farDeadline()); err == nil || errors.Is(err, errRenderBusy) {
		t.Fatalf("slot not released or coordinator not closed: %v", err)
	}
}

func TestTabAccountingUnderConcurrentChurn(t *testing.T) {
	c := newRenderCoordinator()
	var resets atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			for range 50 {
				s := c.connect()
				c.disconnect(s, func() { resets.Add(1) })
			}
		})
	}
	wg.Wait()
	if got := c.tabCount(); got != 0 {
		t.Fatalf("tabCount = %d, want 0", got)
	}
	if resets.Load() == 0 {
		t.Fatal("last-tab reset never ran")
	}
}

func TestLastTabResetRunsOnlyWhenEmpty(t *testing.T) {
	c := newRenderCoordinator()
	a, b := c.connect(), c.connect()
	var resets int
	reset := func() { resets++ }

	c.disconnect(a, reset)
	if resets != 0 || c.tabCount() != 1 {
		t.Fatalf("resets = %d, tabs = %d after first disconnect", resets, c.tabCount())
	}
	c.disconnect(b, reset)
	if resets != 1 || c.tabCount() != 0 {
		t.Fatalf("resets = %d, tabs = %d after last disconnect", resets, c.tabCount())
	}
}

func TestConcurrentEnqueueAdmitsExactlyOne(t *testing.T) {
	c := newRenderCoordinator()
	c.connect()
	c.connect()
	var admitted, busy atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 16 {
		wg.Go(func() {
			<-start
			_, err := c.enqueue(nil, "image/png", farDeadline())
			switch {
			case err == nil:
				admitted.Add(1)
			case errors.Is(err, errRenderBusy):
				busy.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if admitted.Load() != 1 || busy.Load() != 15 {
		t.Fatalf("admitted = %d, busy = %d", admitted.Load(), busy.Load())
	}
}
