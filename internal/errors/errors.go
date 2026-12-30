// Package errors is how Ratchet makes and wraps errors (ENG-6). It wraps
// github.com/cockroachdb/errors, which records a stack, and provides what
// Ratchet uses from the standard library's errors, so that the name errors means
// this package in every file (ENG-18).
//
// An error from outside Ratchet is passed to Wrap or Wrapf at the first line
// that receives it. An error that Ratchet made, or one already wrapped, is
// returned as it is, or passed to WithMessage to add context without a second
// stack. Formatting an error with %+v prints its stack.
package errors

import (
	stderrors "errors"
	"fmt"

	crdb "github.com/cockroachdb/errors"
)

// The module's own constructors of messages replace the characters ‹ and ›,
// which mark redactions, with ?. A message holds plan titles and paths, so the
// errors are made here and the module adds only the stack. Error returns the
// text unchanged. The module's %+v can still replace the characters in the text
// of an outside error, so a caller that shows a stack prints Error first.

// New returns an error of Ratchet's own, with the caller's stack.
func New(message string) error {
	return crdb.WithStackDepth(stderrors.New(message), 1)
}

// Wrap adds context and the caller's stack to an error from outside Ratchet. It
// returns nil when err is nil.
func Wrap(err error, context string) error {
	if err == nil {
		return nil
	}
	return crdb.WithStackDepth(&withContext{context: context, cause: err}, 1)
}

// Wrapf is Wrap with a format.
func Wrapf(err error, format string, args ...any) error {
	if err == nil {
		return nil
	}
	return crdb.WithStackDepth(&withContext{context: fmt.Sprintf(format, args...), cause: err}, 1)
}

// WithMessage adds context to an error that is already wrapped. It returns nil
// when err is nil.
func WithMessage(err error, context string) error {
	if err == nil {
		return nil
	}
	return &withContext{context: context, cause: err}
}

// withContext is an error with context in front of its cause.
type withContext struct {
	context string
	cause   error
}

func (w *withContext) Error() string { return w.context + ": " + w.cause.Error() }

func (w *withContext) Unwrap() error { return w.cause }

// Format prints the cause's stack with %+v.
func (w *withContext) Format(s fmt.State, verb rune) { crdb.FormatError(w, s, verb) }

// Join is the standard library's: the error matches each of errs that is not
// nil, and is nil when all are.
func Join(errs ...error) error {
	return stderrors.Join(errs...)
}

// Is and As are the standard library's. The module's Is also matches two
// distinct errors that have the same type and message.

// Is reports whether an error in err's chain matches target.
func Is(err, target error) bool {
	return stderrors.Is(err, target)
}

// As finds the first error in err's chain that target can hold, and sets target
// to it.
func As(err error, target any) bool {
	return stderrors.As(err, target)
}
