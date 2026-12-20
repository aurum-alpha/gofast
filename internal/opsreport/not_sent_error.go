package opsreport

import (
	"fmt"
	"strings"
)

// NotSentError says a message was not mailed: mail is not configured, or the
// mail server refused it or could not be reached. Cause says which. A caller
// tells it from a failure to build the report with errors.As.
type NotSentError struct {
	Cause error
}

// Error is the cause's own text.
func (e *NotSentError) Error() string { return e.Cause.Error() }

// Reason is the cause in words for a person: the text without this package's
// prefix.
func (e *NotSentError) Reason() string {
	return strings.TrimPrefix(e.Cause.Error(), "opsreport: ")
}

// Unwrap returns the cause.
func (e *NotSentError) Unwrap() error { return e.Cause }

// notSent builds a NotSentError from a formatted cause.
func notSent(format string, a ...any) error {
	return &NotSentError{Cause: fmt.Errorf(format, a...)}
}
