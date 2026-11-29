package cli

import (
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
)

// HintError is a user-facing failure with an actionable next step. The hint is
// rendered by printTopError, so command code only has to say what failed and
// why; the suggestion travels with the error chain.
type HintError struct {
	// Err is the underlying failure. %w wrapping keeps errors.Is/As working.
	Err error
	// Hint tells the user what to do next. Empty means no suggestion.
	Hint string
}

// Error implements error, keeping the hint visible to callers that print the
// error directly.
func (e *HintError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	msg := e.Err.Error()
	if e.Hint == "" {
		return msg
	}
	return msg + " (hint: " + e.Hint + ")"
}

// Unwrap supports errors.Is/As.
func (e *HintError) Unwrap() error { return e.Err }

// hint attaches an actionable next step to err. A nil err stays nil.
func hint(err error, format string, args ...any) error {
	if err == nil {
		return nil
	}
	return &HintError{Err: err, Hint: fmt.Sprintf(format, args...)}
}

// hintExit builds a hinted error bound to a specific exit code.
func hintExit(code int, hint string, format string, args ...any) error {
	return &ExitError{Code: code, Err: &HintError{Err: fmt.Errorf(format, args...), Hint: hint}}
}

// userError renders err for humans, appending hints and avoiding a doubled
// prefix such as "dotctl: dotctl:".
func userError(err error) string {
	if err == nil {
		return ""
	}
	var hinted *HintError
	if errors.As(err, &hinted) && hinted.Hint != "" {
		msg := userError(hinted.Err)
		return msg + " (hint: " + hinted.Hint + ")"
	}
	return strings.TrimPrefix(err.Error(), "dotctl: ")
}

// verboseError reports the unwrap chain when --verbose is used twice or more.
// It is deliberately plain text: diagnostics go to stderr and must stay
// greppable.
func verboseError(err error) string {
	var b strings.Builder
	seen := map[string]bool{}
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		msg := cur.Error()
		if seen[msg] {
			break
		}
		seen[msg] = true
		b.WriteString("  caused by: ")
		b.WriteString(msg)
		b.WriteString("\n")
	}
	if b.Len() == 0 {
		return ""
	}
	return b.String()
}

// stackTrace is only printed at -vvv, where the user has explicitly asked for
// internals. Capturing it at print time still shows where the failure surfaced,
// which is the useful end of the chain.
func stackTrace() string { return string(debug.Stack()) }
