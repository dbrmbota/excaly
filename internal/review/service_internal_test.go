package review

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeliverSkipsCancelledAndExpiredBeforeSelectRetire(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("EXCALY_CACHE_DIR", filepath.Join(dir, "cache"))
	diagram := filepath.Join(dir, "scene.excalidraw")
	if err := os.WriteFile(diagram, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(diagram, "")
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store)
	defer svc.Close()

	joined := make(chan struct{}, 2)
	svc.onWaitJoined = func() { joined <- struct{}{} }

	ctx, cancel := context.WithCancel(t.Context())
	resCh := make(chan error, 1)
	go func() {
		_, waitErr := svc.Wait(ctx, time.Second)
		resCh <- waitErr
	}()
	<-joined

	cancel()
	if svc.Deliver(Result{Verdict: VerdictApproved}) {
		t.Fatal("Deliver claimed cancelled waiter")
	}
	if err := <-resCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait error = %v, want context.Canceled", err)
	}

	expiredW := &waiter{
		ctx:      t.Context(),
		deadline: time.Now().Add(-time.Millisecond),
		ch:       make(chan waitOutcome, 1),
	}
	svc.mu.Lock()
	svc.waiters[expiredW] = struct{}{}
	svc.mu.Unlock()
	if svc.Deliver(Result{Verdict: VerdictApproved}) {
		t.Fatal("Deliver claimed expired waiter")
	}
	if _, err := svc.retireWaiter(expiredW, ErrWaitTimeout); !errors.Is(err, ErrWaitTimeout) {
		t.Fatalf("retireWaiter(expired) = %v, want ErrWaitTimeout", err)
	}
}
