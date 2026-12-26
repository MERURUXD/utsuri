package domain

import (
	"errors"
	"fmt"
)

// Code is a stable, language-neutral error identifier. Callers localize it;
// the wrapped error is diagnostic English text.
type Code string

const (
	CodeNotFound           Code = "not_found"
	CodeInvalidArgument    Code = "invalid_argument"
	CodeInvalidState       Code = "invalid_state"
	CodeConflict           Code = "conflict"
	CodeUnavailable        Code = "unavailable"
	CodeUnsupported        Code = "unsupported"
	CodeCanceled           Code = "canceled"
	CodeTimeout            Code = "timeout"
	CodeOpenFailed         Code = "open_failed"
	CodeBackendUnavailable Code = "backend_unavailable"
	CodeClosed             Code = "closed"
	CodeInternal           Code = "internal"
)

// Error carries a Code, the failing operation and an optional cause.
type Error struct {
	Code Code
	Op   string
	Err  error
}

func (e *Error) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("%s: %s", e.Op, e.Code)
	}
	return fmt.Sprintf("%s: %s: %v", e.Op, e.Code, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

// E builds an *Error.
func E(code Code, op string, err error) error { return &Error{Code: code, Op: op, Err: err} }

// CodeOf returns the outermost Code in err's chain, CodeInternal for other
// non-nil errors, and "" for nil.
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return CodeInternal
}
