// Package review manages decoupled canvas review notes and session verdict handoffs.
package review

import (
	"errors"
	"time"

	"github.com/dbrmbota/excaly/internal/inspect"
)

const DocumentVersion = 1

const (
	VerdictApproved          = "approved"
	VerdictApprovedWithNotes = "approved_with_notes"
	VerdictChangesRequested  = "changes_requested"

	DefaultWaitTimeout = 30 * time.Minute
	MinWaitTimeout     = time.Millisecond
	MaxWaitTimeout     = 24 * time.Hour
)

var (
	ErrInvalidNote        = errors.New("review: invalid note")
	ErrNoteNotFound       = errors.New("review: note not found")
	ErrUnavailable        = errors.New("review: notes unavailable")
	ErrInvalidVerdict     = errors.New("review: invalid verdict")
	ErrInvalidWaitTimeout = errors.New("review: wait timeout out of range")
	ErrWaitTimeout        = errors.New("review: wait timed out")
	ErrServiceClosed      = errors.New("review: service closed")
)

type Document struct {
	Version  int    `json:"version"`
	FilePath string `json:"filePath"`
	Notes    []Note `json:"notes"`
}

type Note struct {
	ID         string   `json:"id"`
	ElementIDs []string `json:"elementIds"`
	Body       string   `json:"body"`
	CreatedAt  string   `json:"createdAt"`
}

type AddInput struct {
	ElementIDs []string `json:"elementIds"`
	Body       string   `json:"body"`
}

type SubmitInput struct {
	Verdict    string `json:"verdict"`
	GlobalNote string `json:"globalNote,omitempty"`
}

type SceneSnapshot struct {
	Valid    bool
	Revision int64
	Content  []byte
	Error    string
}

type Result struct {
	Verdict       string           `json:"verdict"`
	GlobalNote    string           `json:"globalNote"`
	Revision      int64            `json:"revision"`
	Notes         []Note           `json:"notes"`
	Elements      []inspect.Target `json:"elements"`
	UnresolvedIDs []string         `json:"unresolvedIds"`
	ContextError  string           `json:"contextError,omitempty"`
}
