package cli

import "errors"

const (
	exitFailure    = 1
	exitInvocation = 2
)

// invocationError marks a failure of the invocation itself (usage or I/O),
// as opposed to a command that completed and reported findings.
type invocationError struct{ err error }

func (e *invocationError) Error() string { return e.err.Error() }

func (e *invocationError) Unwrap() error { return e.err }

func newInvocationError(err error) error {
	if err == nil {
		return nil
	}
	return &invocationError{err: err}
}

// ExitCode maps an error returned by Execute to a process exit status:
// 0 for nil, 2 for invocation failures, 1 otherwise.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var inv *invocationError
	if errors.As(err, &inv) {
		return exitInvocation
	}
	return exitFailure
}
