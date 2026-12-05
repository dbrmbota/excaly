package sync_test

import (
	"encoding/json"
	"fmt"
	stdsync "sync"
	"sync/atomic"
	"testing"
	"time"

	filesync "github.com/dbrmbota/excaly/internal/sync"
)

const brokerReceiveTimeout = time.Second

func brokerState(rev int64) filesync.State {
	content := json.RawMessage(fmt.Sprintf(`{"rev":%d}`, rev))
	return filesync.State{
		Status:    filesync.StatusOK,
		Revision:  rev,
		Content:   content,
		LastValid: content,
	}
}

func receiveBrokerState(t *testing.T, ch <-chan filesync.State) filesync.State {
	t.Helper()
	select {
	case state, ok := <-ch:
		if !ok {
			t.Fatal("subscriber channel closed, want state")
		}
		return state
	case <-time.After(brokerReceiveTimeout):
		t.Fatal("timed out waiting for state")
	}
	return filesync.State{}
}

func requireNoBrokerState(t *testing.T, ch <-chan filesync.State) {
	t.Helper()
	select {
	case state, ok := <-ch:
		if ok {
			t.Fatalf("unexpected state revision %d", state.Revision)
		}
		t.Fatal("subscriber channel closed, want open channel with no state")
	default:
	}
}

func TestBrokerDropsStatesAtOrBelowLastRevision(t *testing.T) {
	broker := filesync.NewBroker(5)
	ch, unsubscribe := broker.Subscribe()
	defer unsubscribe()

	broker.Publish(brokerState(5))
	requireNoBrokerState(t, ch)

	broker.Publish(brokerState(6))
	if got := receiveBrokerState(t, ch).Revision; got != 6 {
		t.Fatalf("revision = %d, want 6", got)
	}

	broker.Publish(brokerState(6))
	broker.Publish(brokerState(4))
	requireNoBrokerState(t, ch)

	broker.Publish(brokerState(7))
	if got := receiveBrokerState(t, ch).Revision; got != 7 {
		t.Fatalf("revision = %d, want 7", got)
	}
}

func TestBrokerFansOutToAllSubscribers(t *testing.T) {
	broker := filesync.NewBroker(0)
	chA, unsubA := broker.Subscribe()
	defer unsubA()
	chB, unsubB := broker.Subscribe()
	defer unsubB()

	broker.Publish(brokerState(2))

	for name, ch := range map[string]<-chan filesync.State{"A": chA, "B": chB} {
		state := receiveBrokerState(t, ch)
		if state.Revision != 2 || string(state.Content) != `{"rev":2}` {
			t.Errorf("subscriber %s got revision %d content %s, want rev 2", name, state.Revision, state.Content)
		}
	}
}

func TestBrokerUnsubscribeIsIdempotentAndClosesChannel(t *testing.T) {
	broker := filesync.NewBroker(0)
	ch, unsubscribe := broker.Subscribe()

	unsubscribe()
	unsubscribe()

	if _, ok := <-ch; ok {
		t.Fatal("channel open after unsubscribe, want closed")
	}
	broker.Publish(brokerState(1))
}

func TestBrokerConcurrentUnsubscribeAndPublishDoesNotPanic(t *testing.T) {
	broker := filesync.NewBroker(0)
	const subscribers = 8

	unsubscribers := make([]func(), 0, subscribers)
	for range subscribers {
		_, unsubscribe := broker.Subscribe()
		unsubscribers = append(unsubscribers, unsubscribe)
	}

	var wg stdsync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for rev := int64(1); rev <= 200; rev++ {
			broker.Publish(brokerState(rev))
		}
	}()
	for _, unsubscribe := range unsubscribers {
		wg.Add(2)
		go func(f func()) {
			defer wg.Done()
			f()
		}(unsubscribe)
		go func(f func()) {
			defer wg.Done()
			f()
		}(unsubscribe)
	}
	wg.Wait()
}

func TestBrokerCapOneCoalescesToLatestStateWithoutBlocking(t *testing.T) {
	broker := filesync.NewBroker(0)
	ch, unsubscribe := broker.Subscribe()
	defer unsubscribe()

	done := make(chan struct{})
	go func() {
		defer close(done)
		broker.Publish(brokerState(2))
		broker.Publish(brokerState(3))
		broker.Publish(brokerState(4))
	}()
	select {
	case <-done:
	case <-time.After(brokerReceiveTimeout):
		t.Fatal("Publish blocked on unread subscriber")
	}

	if got := receiveBrokerState(t, ch).Revision; got != 4 {
		t.Fatalf("revision = %d, want latest 4", got)
	}
	requireNoBrokerState(t, ch)
}

func TestBrokerDeliversDefensiveCopiesPerSubscriber(t *testing.T) {
	broker := filesync.NewBroker(0)
	chA, unsubA := broker.Subscribe()
	defer unsubA()
	chB, unsubB := broker.Subscribe()
	defer unsubB()

	original := filesync.State{
		Status:    filesync.StatusOK,
		Revision:  1,
		Content:   json.RawMessage(`{"a":1}`),
		LastValid: json.RawMessage(`{"a":1}`),
	}
	broker.Publish(original)
	original.Content[2] = 'X'
	original.LastValid[2] = 'X'

	gotA := receiveBrokerState(t, chA)
	gotA.Content[2] = 'Y'
	gotA.LastValid[2] = 'Y'

	gotB := receiveBrokerState(t, chB)
	if string(gotB.Content) != `{"a":1}` || string(gotB.LastValid) != `{"a":1}` {
		t.Errorf("subscriber B saw mutated copy: content=%s lastValid=%s", gotB.Content, gotB.LastValid)
	}
}

func TestBrokerConcurrentPublishersKeepPerSubscriberRevisionsIncreasing(t *testing.T) {
	const (
		publishers  = 4
		publishes   = 250
		subscribers = 4
	)
	total := int64(publishers * publishes)
	broker := filesync.NewBroker(0)

	type subscription struct {
		ch          <-chan filesync.State
		unsubscribe func()
	}
	subs := make([]subscription, subscribers)
	for i := range subs {
		ch, unsubscribe := broker.Subscribe()
		subs[i] = subscription{ch: ch, unsubscribe: unsubscribe}
	}

	var next atomic.Int64
	var publishersWG stdsync.WaitGroup
	for range publishers {
		publishersWG.Add(1)
		go func() {
			defer publishersWG.Done()
			for range publishes {
				broker.Publish(brokerState(next.Add(1)))
			}
		}()
	}

	results := make([][]int64, subscribers)
	var readersWG stdsync.WaitGroup
	for i, sub := range subs {
		readersWG.Add(1)
		go func() {
			defer readersWG.Done()
			for state := range sub.ch {
				results[i] = append(results[i], state.Revision)
			}
		}()
	}

	publishersWG.Wait()
	for _, sub := range subs {
		sub.unsubscribe()
	}
	readersWG.Wait()

	for i, revs := range results {
		if len(revs) == 0 {
			t.Errorf("subscriber %d received no states", i)
			continue
		}
		for j := 1; j < len(revs); j++ {
			if revs[j] <= revs[j-1] {
				t.Fatalf("subscriber %d revisions not increasing: %d after %d", i, revs[j], revs[j-1])
			}
		}
		if last := revs[len(revs)-1]; last != total {
			t.Errorf("subscriber %d last revision = %d, want latest %d", i, last, total)
		}
	}
}
