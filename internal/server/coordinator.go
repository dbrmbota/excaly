package server

import (
	"context"
	"net/http"
	"sync"
	"time"
)

type renderError struct {
	Code    string `json:"code"`
	Message string `json:"error"`
}

func (e *renderError) Error() string { return e.Message }

func (e *renderError) status() int {
	switch e.Code {
	case "no_tab", "busy":
		return http.StatusConflict
	case "export_failed":
		return http.StatusUnprocessableEntity
	case "tab_disconnected", "invalid_result":
		return http.StatusBadGateway
	case "timeout":
		return http.StatusGatewayTimeout
	case "shutting_down":
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

var (
	errRenderNoTab           = &renderError{Code: "no_tab", Message: "no open browser tab"}
	errRenderBusy            = &renderError{Code: "busy", Message: "another render is in progress"}
	errRenderTabDisconnected = &renderError{Code: "tab_disconnected", Message: "browser tab disconnected before finishing the render"}
	errRenderTimeout         = &renderError{Code: "timeout", Message: "browser tab did not finish the render in time"}
	errRenderShuttingDown    = &renderError{Code: "shutting_down", Message: "server is shutting down"}
	errRenderCanceled        = &renderError{Code: "canceled", Message: "render canceled by caller"}
)

type renderImage struct {
	ContentType string
	Width       string
	Height      string
	Data        []byte
}

type renderResult struct {
	image renderImage
	err   *renderError
}

type renderStream struct {
	conn uint64
	wake chan struct{}
}

type renderJob struct {
	id       string
	target   *renderStream
	payload  []byte
	deadline time.Time
	// contentType is the only image MIME the tab may upload for this job.
	contentType string

	sent      bool
	receiving bool
	finished  bool
	done      chan struct{}
	result    renderResult
}

// renderCoordinator owns the ordered SSE streams and the single pending render.
// Every state change happens under mu; no I/O or waiting happens while holding it.
type renderCoordinator struct {
	mu           sync.Mutex
	streams      []*renderStream
	nextConn     uint64
	lastDispatch uint64
	pending      *renderJob
	closed       bool
}

func newRenderCoordinator() *renderCoordinator {
	return &renderCoordinator{}
}

func (c *renderCoordinator) connect() *renderStream {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextConn++
	s := &renderStream{conn: c.nextConn, wake: make(chan struct{}, 1)}
	c.streams = append(c.streams, s)
	return s
}

// disconnect runs onEmpty under the lock so a last-tab reset cannot race a new connect.
func (c *renderCoordinator) disconnect(s *renderStream, onEmpty func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, candidate := range c.streams {
		if candidate == s {
			c.streams = append(c.streams[:i], c.streams[i+1:]...)
			break
		}
	}
	if c.pending != nil && c.pending.target == s {
		c.finishLocked(c.pending, renderResult{err: errRenderTabDisconnected})
	}
	if len(c.streams) == 0 && onEmpty != nil {
		onEmpty()
	}
}

func (c *renderCoordinator) tabCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.streams)
}

// enqueue pins the target and payload; the rotation advances only on success.
func (c *renderCoordinator) enqueue(payload []byte, contentType string, deadline time.Time) (*renderJob, error) {
	id, err := generateSecret()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.closed:
		return nil, errRenderShuttingDown
	case len(c.streams) == 0:
		return nil, errRenderNoTab
	case c.pending != nil:
		return nil, errRenderBusy
	}
	target := c.streams[0]
	for _, s := range c.streams {
		if s.conn > c.lastDispatch {
			target = s
			break
		}
	}
	c.lastDispatch = target.conn
	job := &renderJob{id: id, target: target, payload: payload, contentType: contentType, deadline: deadline, done: make(chan struct{})}
	c.pending = job
	select {
	case target.wake <- struct{}{}:
	default:
	}
	return job, nil
}

// takeDispatch hands the unsent request ID to its target stream exactly once, so stale wakes are no-ops.
func (c *renderCoordinator) takeDispatch(s *renderStream) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	job := c.pending
	if job == nil || job.target != s || job.sent {
		return "", false
	}
	job.sent = true
	return job.id, true
}

func (c *renderCoordinator) input(id string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == nil || c.pending.id != id {
		return nil, false
	}
	return c.pending.payload, true
}

// reserveResult lets exactly one result upload proceed for the active request.
func (c *renderCoordinator) reserveResult(id string) (*renderJob, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	job := c.pending
	if job == nil || job.id != id || job.receiving {
		return nil, false
	}
	job.receiving = true
	return job, true
}

// finish reports whether this call performed the terminal transition.
func (c *renderCoordinator) finish(job *renderJob, res renderResult) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.finishLocked(job, res)
}

func (c *renderCoordinator) finishLocked(job *renderJob, res renderResult) bool {
	if job.finished {
		return false
	}
	job.finished = true
	job.result = res
	if c.pending == job {
		c.pending = nil
	}
	close(job.done)
	return true
}

// wait retires the job on caller cancellation or deadline, so the slot is always released.
func (c *renderCoordinator) wait(ctx context.Context, job *renderJob) (renderResult, error) {
	timer := time.NewTimer(time.Until(job.deadline))
	defer timer.Stop()
	select {
	case <-job.done:
	case <-ctx.Done():
		if c.finish(job, renderResult{err: errRenderCanceled}) {
			return renderResult{}, ctx.Err()
		}
	case <-timer.C:
		c.finish(job, renderResult{err: errRenderTimeout})
	}
	<-job.done
	return job.result, nil
}

func (c *renderCoordinator) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.pending != nil {
		c.finishLocked(c.pending, renderResult{err: errRenderShuttingDown})
	}
}
