package review

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dbrmbota/excaly/internal/inspect"
)

type waitOutcome struct {
	result Result
	err    error
}

type waiter struct {
	ctx       context.Context
	deadline  time.Time
	ch        chan waitOutcome
	done      bool
	delivered bool
}

type Service struct {
	store *Store

	mu           sync.Mutex
	closed       bool
	subs         map[chan struct{}]struct{}
	waiters      map[*waiter]struct{}
	onWaitJoined func()
}

func NewService(store *Store) *Service {
	if store == nil {
		panic("review: NewService requires a non-nil store")
	}
	return &Service{
		store:   store,
		subs:    make(map[chan struct{}]struct{}),
		waiters: make(map[*waiter]struct{}),
	}
}

func (s *Service) Store() *Store {
	return s.store
}

func (s *Service) isClosed() bool {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	return closed
}

func (s *Service) ReadNotes() (Document, error) {
	if s.isClosed() {
		return Document{}, ErrServiceClosed
	}
	return s.store.Read()
}

func (s *Service) AddNote(ctx context.Context, input AddInput) (Note, error) {
	if s.isClosed() {
		return Note{}, ErrServiceClosed
	}
	return s.store.Add(ctx, input)
}

func (s *Service) DeleteNote(ctx context.Context, id string) error {
	if s.isClosed() {
		return ErrServiceClosed
	}
	return s.store.Delete(ctx, id)
}

func IsValidVerdict(v string) bool {
	switch v {
	case VerdictApproved, VerdictApprovedWithNotes, VerdictChangesRequested:
		return true
	default:
		return false
	}
}

func ValidateWaitTimeout(d time.Duration) error {
	if d < MinWaitTimeout || d > MaxWaitTimeout {
		return fmt.Errorf("%w: must be between %s and %s", ErrInvalidWaitTimeout, MinWaitTimeout, MaxWaitTimeout)
	}
	return nil
}

func (s *Service) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	s.subs[ch] = struct{}{}
	s.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			s.mu.Lock()
			if _, ok := s.subs[ch]; ok {
				delete(s.subs, ch)
				close(ch)
			}
			s.mu.Unlock()
		})
	}
	return ch, unsubscribe
}

func (s *Service) Notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (s *Service) WaiterCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.waiters)
}

func (s *Service) Wait(ctx context.Context, timeout time.Duration) (Result, error) {
	if err := ValidateWaitTimeout(timeout); err != nil {
		return Result{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return Result{}, ErrServiceClosed
	}

	if _, err := s.store.Read(); err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	deadline := time.Now().Add(timeout)
	w := &waiter{
		ctx:      ctx,
		deadline: deadline,
		ch:       make(chan waitOutcome, 1),
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Result{}, ErrServiceClosed
	}
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return Result{}, err
	}
	s.waiters[w] = struct{}{}
	hook := s.onWaitJoined
	s.mu.Unlock()
	if hook != nil {
		hook()
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case out := <-w.ch:
		return out.result, out.err
	case <-timer.C:
		return s.retireWaiter(w, ErrWaitTimeout)
	case <-ctx.Done():
		return s.retireWaiter(w, ctx.Err())
	}
}

func (s *Service) retireWaiter(w *waiter, fallbackErr error) (Result, error) {
	s.mu.Lock()
	if w.delivered {
		s.mu.Unlock()
		out := <-w.ch
		return out.result, out.err
	}
	if !w.done {
		w.done = true
		delete(s.waiters, w)
	}
	s.mu.Unlock()
	return Result{}, fallbackErr
}

func (s *Service) Deliver(res Result) bool {
	delivered, _ := s.deliver(res)
	return delivered
}

func (s *Service) deliver(res Result) (bool, bool) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, true
	}
	delivered := false
	for w := range s.waiters {
		if w.done {
			delete(s.waiters, w)
			continue
		}
		if w.ctx.Err() != nil || !now.Before(w.deadline) {
			w.done = true
			delete(s.waiters, w)
			continue
		}
		w.done = true
		w.delivered = true
		delete(s.waiters, w)
		w.ch <- waitOutcome{result: cloneResult(res)}
		delivered = true
	}
	return delivered, false
}

func (s *Service) Submit(input SubmitInput, snap SceneSnapshot) (bool, error) {
	if !IsValidVerdict(input.Verdict) {
		return false, fmt.Errorf("%w: %q", ErrInvalidVerdict, input.Verdict)
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return false, ErrServiceClosed
	}

	doc, err := s.store.Read()
	if err != nil {
		return false, err
	}
	res := ComposeResult(input, doc, snap)
	delivered, closed := s.deliver(res)
	if closed {
		return false, ErrServiceClosed
	}
	return delivered, nil
}

func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	for ch := range s.subs {
		delete(s.subs, ch)
		close(ch)
	}
	for w := range s.waiters {
		if !w.done {
			w.done = true
			w.delivered = true
			w.ch <- waitOutcome{err: ErrServiceClosed}
		}
		delete(s.waiters, w)
	}
	s.mu.Unlock()
}

func ComposeResult(input SubmitInput, doc Document, snap SceneSnapshot) Result {
	allIDs := collectUniqueNoteElementIDs(doc.Notes)
	var elements []inspect.Target
	var unresolved []string
	var contextError string

	if !snap.Valid {
		elements = []inspect.Target{}
		unresolved = allIDs
		contextError = snap.Error
		if contextError == "" {
			contextError = "scene unavailable"
		}
	} else {
		var err error
		elements, unresolved, err = inspect.SummarizeTargets(snap.Content, allIDs)
		if err != nil {
			elements = []inspect.Target{}
			contextError = err.Error()
		}
	}

	return Result{
		Verdict:       input.Verdict,
		GlobalNote:    input.GlobalNote,
		Revision:      snap.Revision,
		Notes:         cloneNotes(doc.Notes),
		Elements:      elements,
		UnresolvedIDs: unresolved,
		ContextError:  contextError,
	}
}

func collectUniqueNoteElementIDs(notes []Note) []string {
	seen := make(map[string]struct{})
	out := []string{}
	for _, n := range notes {
		for _, id := range n.ElementIDs {
			if strings.TrimSpace(id) == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

func cloneNotes(src []Note) []Note {
	out := make([]Note, len(src))
	for i, n := range src {
		out[i] = Note{
			ID:         n.ID,
			ElementIDs: slices.Clone(n.ElementIDs),
			Body:       n.Body,
			CreatedAt:  n.CreatedAt,
		}
	}
	return out
}

func cloneResult(res Result) Result {
	out := res
	out.Notes = cloneNotes(res.Notes)
	out.Elements = slices.Clone(res.Elements)
	if out.Elements == nil {
		out.Elements = []inspect.Target{}
	}
	out.UnresolvedIDs = slices.Clone(res.UnresolvedIDs)
	if out.UnresolvedIDs == nil {
		out.UnresolvedIDs = []string{}
	}
	return out
}
