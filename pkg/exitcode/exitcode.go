// Package exitcode is the public contract for what the process exit
// code means. External consumers (an orchestrator, a CI step, a watchdog)
package exitcode

import "errors"

const (
	// Success = the verb ran and the underlying tool / SDK call returned
	// without error.
	Success = 0
	// Generic = catch-all for errors that haven't been classified yet.
	// New code should not return this; reach for one of the typed codes
	Generic = 1
	// PolicyDenied = the consumer's pre-flight rejected the invocation
	// (metacharacters, a Guardfile gate, guard, flag policy, pin or seal).
	PolicyDenied = 2
	// UpstreamFailed = the underlying tool / SDK call ran and returned a
	// non-zero exit. Stdout/stderr from the tool flow through; the
	UpstreamFailed = 3
	// Internal = consumer-internal failure: config load, manifest miss,
	// audit-write fail, etc. Distinct from PolicyDenied because there's
	Internal = 4
	// UserError = the user supplied something obviously wrong: missing
	// flag, wrong arg count, bad arg shape that wasn't a metacharacter
	UserError = 5
)

// Coded is the optional interface errors implement to declare their
// intended exit code. main.go checks this via errors.As; if no error in
type Coded interface {
	error
	Code() int
	// Kind returns a stable lowercase token (e.g. "policy_denied") used
	// in the yaml error envelope. Lets the envelope stay decoupled from
	Kind() string
}

// Reasoner is the optional interface a Coded error implements when it
// carries a why-line: a one-sentence statement of the threat or
type Reasoner interface {
	Reason() string
}

// CodedError wraps an error with a code+kind. Unwrap-friendly so callers
// can still errors.Is / errors.As the underlying cause.
type CodedError struct {
	C    int
	K    string
	Err  error
	Hint string
	R    string
}

// Error returns the wrapped error's message.
func (e *CodedError) Error() string { return e.Err.Error() }

// Code returns the numeric exit code the consumer should exit with.
func (e *CodedError) Code() int { return e.C }

// Kind returns the lowercase stable token written into the yaml error envelope.
func (e *CodedError) Kind() string { return e.K }

// Unwrap returns the underlying cause for errors.Is / errors.As.
func (e *CodedError) Unwrap() error { return e.Err }

// HintText returns the optional one-line recovery hint shown to the user
// alongside the error envelope. Empty when no hint was attached.
func (e *CodedError) HintText() string { return e.Hint }

// Reason returns the optional one-line statement of the threat or
// invariant this rule preserves. Empty when no reason was attached.
func (e *CodedError) Reason() string { return e.R }

// New tags an error with a code and kind. Hint is the optional recovery
// line; attach a reason after construction via WithReason if desired.
func New(code int, kind string, err error, hint string) *CodedError {
	return &CodedError{C: code, K: kind, Err: err, Hint: hint}
}

// WithReason attaches a why-line to the error and returns the receiver
// so callers can chain: `return exitcode.New(...).WithReason("...")`.
func (e *CodedError) WithReason(reason string) *CodedError {
	if e == nil {
		return nil
	}
	e.R = reason
	return e
}

// Of returns the exit code err declares, or Generic when it declares none.
// A nil error is Success. See docs/architecture.md.
func Of(err error) int {
	if err == nil {
		return Success
	}
	if c := From(err); c != nil {
		return c.Code()
	}
	return Generic
}

// From returns the deepest Coded error in the chain, or nil if none.
func From(err error) Coded {
	var c Coded
	if errors.As(err, &c) {
		return c
	}
	return nil
}

// ChildExit is a wrapped tool's own failure, read as UpstreamFailed by the audit
// row and span while the process exits with the tool's status and prints nothing.
type ChildExit struct {
	Err    error
	Status int
}

// Error returns the wrapped error's message.
func (e *ChildExit) Error() string { return e.Err.Error() }

// Unwrap returns the underlying cause.
func (e *ChildExit) Unwrap() error { return e.Err }

// Code is UpstreamFailed: the tool ran and failed.
func (e *ChildExit) Code() int { return UpstreamFailed }

// Kind is the stable token for UpstreamFailed.
func (e *ChildExit) Kind() string { return "upstream_failed" }

// Status returns the exit status err asks the process to exit with: a
// ChildExit's own, else the taxonomy code Of reports.
func Status(err error) int {
	var c *ChildExit
	if errors.As(err, &c) {
		return c.Status
	}
	return Of(err)
}

// Quiet reports whether err carries nothing the process should print, because
// the wrapped tool already said it.
func Quiet(err error) bool {
	var c *ChildExit
	return errors.As(err, &c)
}
