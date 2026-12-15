package review_test

import (
	"context"
	"errors"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/inspect"
	"github.com/dbrmbota/excaly/internal/review"
)

const sampleScene = "{\"elements\":[{\"id\":\"f1\",\"type\":\"frame\",\"name\":\"Auth\"},{\"id\":\"r1\",\"type\":\"rectangle\",\"x\":0,\"y\":0,\"width\":10,\"height\":10},{\"id\":\"t1\",\"type\":\"text\",\"containerId\":\"r1\",\"text\":\"Box\"}]}"

func waitForWaiters(t *testing.T, svc *review.Service, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for svc.WaiterCount() < want {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d waiters (have %d)", want, svc.WaiterCount())
		}
		time.Sleep(time.Millisecond)
	}
}

func TestServiceSubscribeCoalesceSlowAndUnsubscribe(t *testing.T) {
	_, diagram, _ := setupDiagram(t)
	store, err := review.NewStore(diagram, "")
	if err != nil {
		t.Fatal(err)
	}
	svc := review.NewService(store)
	t.Cleanup(svc.Close)

	fast, unsubFast := svc.Subscribe()
	slow, unsubSlow := svc.Subscribe()

	for range 5 {
		svc.Notify()
	}

	select {
	case _, ok := <-fast:
		if !ok {
			t.Fatal("fast channel closed unexpectedly")
		}
	case <-time.After(time.Second):
		t.Fatal("fast subscriber missed wake")
	}

	svc.Notify()
	select {
	case _, ok := <-fast:
		if !ok {
			t.Fatal("fast channel closed")
		}
	case <-time.After(time.Second):
		t.Fatal("fast subscriber missed second wake")
	}
	select {
	case _, ok := <-slow:
		if !ok {
			t.Fatal("slow channel closed")
		}
	case <-time.After(time.Second):
		t.Fatal("slow subscriber missed coalesced wake")
	}
	select {
	case <-slow:
		t.Fatal("slow subscriber had extra wake beyond capacity 1")
	default:
	}

	unsubFast()
	unsubFast()
	if _, ok := <-fast; ok {
		t.Fatal("unsubscribed fast channel still open")
	}

	svc.Notify()
	select {
	case _, ok := <-slow:
		if !ok {
			t.Fatal("remaining slow subscriber closed prematurely")
		}
	case <-time.After(time.Second):
		t.Fatal("remaining slow subscriber missed wake")
	}

	unsubSlow()
	svc.Close()
	svc.Close()
	svc.Notify()

	afterClose, unsubAfter := svc.Subscribe()
	if _, ok := <-afterClose; ok {
		t.Fatal("Subscribe after Close returned open channel")
	}
	unsubAfter()
}

func TestServiceSubmitCompositionAndErrors(t *testing.T) {
	_, diagram, _ := setupDiagram(t)
	store, err := review.NewStore(diagram, "")
	if err != nil {
		t.Fatal(err)
	}
	svc := review.NewService(store)
	t.Cleanup(svc.Close)

	if _, err := store.Add(t.Context(), review.AddInput{ElementIDs: []string{"t1", "missing", "t1"}, Body: "fix label"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(t.Context(), review.AddInput{ElementIDs: []string{"f1", "r1"}, Body: "frame check"}); err != nil {
		t.Fatal(err)
	}

	for _, d := range []time.Duration{0, -time.Millisecond, review.MaxWaitTimeout + time.Millisecond} {
		if _, err := svc.Wait(t.Context(), d); !errors.Is(err, review.ErrInvalidWaitTimeout) {
			t.Errorf("Wait(%s) error = %v, want ErrInvalidWaitTimeout", d, err)
		}
	}
	if _, err := svc.Submit(review.SubmitInput{Verdict: "bogus"}, review.SceneSnapshot{Valid: true, Revision: 1, Content: []byte(sampleScene)}); !errors.Is(err, review.ErrInvalidVerdict) {
		t.Fatalf("Submit(bogus) = %v, want ErrInvalidVerdict", err)
	}

	delivered, err := svc.Submit(review.SubmitInput{Verdict: review.VerdictApproved}, review.SceneSnapshot{
		Valid:    true,
		Revision: 3,
		Content:  []byte(sampleScene),
	})
	if err != nil || delivered {
		t.Fatalf("Submit(no waiters) = %v, %v; want false, nil", delivered, err)
	}

	type waitRes struct {
		res review.Result
		err error
	}
	waitCh := make(chan waitRes, 1)
	go func() {
		res, err := svc.Wait(t.Context(), 2*time.Second)
		waitCh <- waitRes{res: res, err: err}
	}()
	waitForWaiters(t, svc, 1)

	select {
	case got := <-waitCh:
		t.Fatalf("Wait returned replayed result %+v", got)
	case <-time.After(20 * time.Millisecond):
	}

	delivered, err = svc.Submit(review.SubmitInput{
		Verdict:    review.VerdictChangesRequested,
		GlobalNote: "please fix",
	}, review.SceneSnapshot{
		Valid:    true,
		Revision: 7,
		Content:  []byte(sampleScene),
	})
	if err != nil || !delivered {
		t.Fatalf("Submit() = %v, %v; want true, nil", delivered, err)
	}

	got := <-waitCh
	if got.err != nil {
		t.Fatalf("Wait() err = %v", got.err)
	}
	if got.res.Verdict != review.VerdictChangesRequested || got.res.GlobalNote != "please fix" || got.res.Revision != 7 {
		t.Fatalf("Result header = %+v", got.res)
	}
	if len(got.res.Notes) != 2 {
		t.Fatalf("len(Notes) = %d, want 2", len(got.res.Notes))
	}
	wantElems := []inspect.Target{
		{ID: "t1", Type: "text", Label: "Box", ContainerID: "r1"},
		{ID: "f1", Type: "frame", Label: "Auth"},
		{ID: "r1", Type: "rectangle", Label: "Box"},
	}
	if !reflect.DeepEqual(got.res.Elements, wantElems) {
		t.Fatalf("Elements = %+v, want %+v", got.res.Elements, wantElems)
	}
	if !reflect.DeepEqual(got.res.UnresolvedIDs, []string{"missing"}) || got.res.ContextError != "" {
		t.Fatalf("UnresolvedIDs=%v ContextError=%q", got.res.UnresolvedIDs, got.res.ContextError)
	}

	waitCh2 := make(chan waitRes, 1)
	go func() {
		res, err := svc.Wait(t.Context(), 2*time.Second)
		waitCh2 <- waitRes{res: res, err: err}
	}()
	waitForWaiters(t, svc, 1)

	delivered, err = svc.Submit(review.SubmitInput{Verdict: review.VerdictApprovedWithNotes}, review.SceneSnapshot{
		Valid:    false,
		Revision: 8,
		Error:    "invalid scene JSON",
	})
	if err != nil || !delivered {
		t.Fatalf("Submit(invalid scene) = %v, %v", delivered, err)
	}
	got2 := <-waitCh2
	if got2.err != nil || got2.res.ContextError != "invalid scene JSON" || len(got2.res.Elements) != 0 {
		t.Fatalf("invalid scene Result = %+v, err=%v", got2.res, got2.err)
	}
	if !reflect.DeepEqual(got2.res.UnresolvedIDs, []string{"t1", "missing", "f1", "r1"}) {
		t.Fatalf("invalid scene UnresolvedIDs = %v", got2.res.UnresolvedIDs)
	}
}

func TestServiceBrokenNotesEntryAndSubmitPreservesWaiters(t *testing.T) {
	_, diagram, _ := setupDiagram(t)
	store, err := review.NewStore(diagram, "")
	if err != nil {
		t.Fatal(err)
	}
	svc := review.NewService(store)
	t.Cleanup(svc.Close)

	if err := store.EnsureDir(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Wait(t.Context(), time.Second); !errors.Is(err, review.ErrUnavailable) {
		t.Fatalf("Wait(corrupt notes) = %v, want ErrUnavailable", err)
	}
	if svc.WaiterCount() != 0 {
		t.Fatalf("WaiterCount = %d, want 0", svc.WaiterCount())
	}

	if err := os.Remove(store.Path()); err != nil {
		t.Fatal(err)
	}
	type waitRes struct {
		res review.Result
		err error
	}
	waitCh := make(chan waitRes, 1)
	go func() {
		res, err := svc.Wait(t.Context(), 2*time.Second)
		waitCh <- waitRes{res: res, err: err}
	}()
	waitForWaiters(t, svc, 1)

	if err := os.WriteFile(store.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if delivered, err := svc.Submit(review.SubmitInput{Verdict: review.VerdictApproved}, review.SceneSnapshot{Valid: true, Revision: 1, Content: []byte(sampleScene)}); !errors.Is(err, review.ErrUnavailable) || delivered {
		t.Fatalf("Submit(corrupt) = %v, %v; want false, ErrUnavailable", delivered, err)
	}
	if svc.WaiterCount() != 1 {
		t.Fatalf("failed submit consumed waiter: count=%d", svc.WaiterCount())
	}

	if err := os.Remove(store.Path()); err != nil {
		t.Fatal(err)
	}
	delivered, err := svc.Submit(review.SubmitInput{Verdict: review.VerdictApproved}, review.SceneSnapshot{Valid: true, Revision: 2, Content: []byte(sampleScene)})
	if err != nil || !delivered {
		t.Fatalf("Submit(recovered) = %v, %v", delivered, err)
	}
	got := <-waitCh
	if got.err != nil || got.res.Verdict != review.VerdictApproved || got.res.Revision != 2 {
		t.Fatalf("recovered Wait = %+v, %v", got.res, got.err)
	}
}

func TestServiceConcurrentWaitersCompetingSubmitsCancelExpiryAndShutdown(t *testing.T) {
	_, diagram, _ := setupDiagram(t)
	store, err := review.NewStore(diagram, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(t.Context(), review.AddInput{ElementIDs: []string{"r1"}, Body: "note"}); err != nil {
		t.Fatal(err)
	}

	t.Run("multiple concurrent waiters and competing submits", func(t *testing.T) {
		svc := review.NewService(store)
		t.Cleanup(svc.Close)

		const nWaiters = 4
		results := make(chan review.Result, nWaiters)
		var wg sync.WaitGroup
		wg.Add(nWaiters)
		for range nWaiters {
			go func() {
				defer wg.Done()
				res, err := svc.Wait(t.Context(), 2*time.Second)
				if err != nil {
					t.Errorf("Wait error: %v", err)
					return
				}
				results <- res
			}()
		}
		waitForWaiters(t, svc, nWaiters)

		var deliveredCount sync.Mutex
		wins := 0
		var subWG sync.WaitGroup
		subWG.Add(2)
		submitOnce := func(verdict string) {
			defer subWG.Done()
			del, err := svc.Submit(review.SubmitInput{Verdict: verdict}, review.SceneSnapshot{
				Valid:    true,
				Revision: 5,
				Content:  []byte(sampleScene),
			})
			if err != nil {
				t.Errorf("Submit(%s) error: %v", verdict, err)
				return
			}
			if del {
				deliveredCount.Lock()
				wins++
				deliveredCount.Unlock()
			}
		}
		go submitOnce(review.VerdictApproved)
		go submitOnce(review.VerdictChangesRequested)
		subWG.Wait()
		wg.Wait()
		close(results)

		if wins != 1 {
			t.Fatalf("winning submits = %d, want 1", wins)
		}
		var firstVerdict string
		count := 0
		for res := range results {
			count++
			if firstVerdict == "" {
				firstVerdict = res.Verdict
			} else if res.Verdict != firstVerdict {
				t.Errorf("waiter got %q, want same %q", res.Verdict, firstVerdict)
			}
			res.Notes[0].Body = "mutated"
		}
		if count != nWaiters {
			t.Fatalf("results count = %d, want %d", count, nWaiters)
		}
	})

	t.Run("cancellation and expiry retire waiters", func(t *testing.T) {
		svc := review.NewService(store)
		t.Cleanup(svc.Close)

		cctx, cancel := context.WithCancel(t.Context())
		cancelErr := make(chan error, 1)
		go func() {
			_, err := svc.Wait(cctx, 2*time.Second)
			cancelErr <- err
		}()
		waitForWaiters(t, svc, 1)
		cancel()
		if err := <-cancelErr; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled Wait = %v, want context.Canceled", err)
		}

		if _, err := svc.Wait(t.Context(), 10*time.Millisecond); !errors.Is(err, review.ErrWaitTimeout) {
			t.Fatalf("expired Wait = %v, want ErrWaitTimeout", err)
		}

		del, err := svc.Submit(review.SubmitInput{Verdict: review.VerdictApproved}, review.SceneSnapshot{Valid: true, Revision: 1, Content: []byte(sampleScene)})
		if err != nil || del {
			t.Fatalf("Submit after cancel+expiry = %v, %v; want false, nil", del, err)
		}
	})

	t.Run("shutdown wakes waiters and rejects subsequent calls", func(t *testing.T) {
		svc := review.NewService(store)
		errCh := make(chan error, 1)
		go func() {
			_, err := svc.Wait(t.Context(), 2*time.Second)
			errCh <- err
		}()
		waitForWaiters(t, svc, 1)

		svc.Close()
		svc.Close()
		if err := <-errCh; !errors.Is(err, review.ErrServiceClosed) {
			t.Fatalf("Wait on Close = %v, want ErrServiceClosed", err)
		}
		if _, err := svc.Wait(t.Context(), time.Second); !errors.Is(err, review.ErrServiceClosed) {
			t.Fatalf("Wait after Close = %v, want ErrServiceClosed", err)
		}
		if svc.Deliver(review.Result{Verdict: review.VerdictApproved}) {
			t.Fatal("Deliver after Close = true, want false")
		}
		if del, err := svc.Submit(review.SubmitInput{Verdict: review.VerdictApproved}, review.SceneSnapshot{Valid: true}); !errors.Is(err, review.ErrServiceClosed) || del {
			t.Fatalf("Submit after Close = %v, %v; want false, ErrServiceClosed", del, err)
		}
	})
}
