package sync

import (
	stdsync "sync"
)

type Broker struct {
	mu      stdsync.Mutex
	lastRev int64
	subs    map[chan State]struct{}
}

// NewBroker ignores states with Revision <= initialRev.
func NewBroker(initialRev int64) *Broker {
	return &Broker{lastRev: initialRev, subs: make(map[chan State]struct{})}
}

// Subscribe returned unsubscribe func is idempotent and closes the channel.
func (b *Broker) Subscribe() (<-chan State, func()) {
	ch := make(chan State, 1)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()

	unsubscribe := func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
	}
	return ch, unsubscribe
}

// Publish never blocks; an unread older State is replaced.
func (b *Broker) Publish(state State) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if state.Revision <= b.lastRev {
		return
	}
	b.lastRev = state.Revision
	for ch := range b.subs {
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- cloneState(state):
		default:
		}
	}
}

func cloneState(state State) State {
	state.Content = cloneBytes(state.Content)
	state.LastValid = cloneBytes(state.LastValid)
	return state
}
