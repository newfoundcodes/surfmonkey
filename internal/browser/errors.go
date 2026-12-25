package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/chromedp"
)

// Error codes returned by the engine. The API layer maps them to HTTP statuses.
const (
	CodeInvalidArgument    = "invalid_argument"
	CodeNotFound           = "not_found"
	CodeURLDenied          = "url_denied"
	CodeNavigationFailed   = "navigation_failed"
	CodeHTTPError          = "http_error"
	CodeTimeout            = "timeout"
	CodeJSException        = "javascript_exception"
	CodeElementNotFound    = "element_not_found"
	CodeBrowserUnavailable = "browser_unavailable"
	CodeLimitExceeded      = "limit_exceeded"
	CodeConflict           = "conflict"
	CodeUnsupported        = "unsupported"
	CodeInternal           = "internal_error"
	CodeSessionClosed      = "session_closed"
	CodeCanceled           = "canceled"
	CodeProtocol           = "protocol_error"
	CodeHostCircuitOpen    = "host_circuit_open"
	CodeTooManyRedirects   = "too_many_redirects"
	CodeResourceTooLarge   = "resource_too_large"
	CodeCaptureTooLarge    = "capture_too_large"
)

// Error is a typed engine error.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
	cause   error
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.cause != nil && !strings.Contains(e.Message, e.cause.Error()) {
		return e.Message + ": " + e.cause.Error()
	}
	return e.Message
}

// Unwrap returns the wrapped cause.
func (e *Error) Unwrap() error { return e.cause }

// HTTPStatus returns the HTTP status that best represents the error.
func (e *Error) HTTPStatus() int {
	switch e.Code {
	case CodeInvalidArgument:
		return http.StatusBadRequest
	case CodeNotFound, CodeElementNotFound:
		return http.StatusNotFound
	case CodeURLDenied:
		return http.StatusForbidden
	case CodeNavigationFailed, CodeHTTPError, CodeTooManyRedirects, CodeResourceTooLarge:
		return http.StatusBadGateway
	case CodeTimeout:
		return http.StatusGatewayTimeout
	case CodeJSException:
		return http.StatusUnprocessableEntity
	case CodeBrowserUnavailable, CodeHostCircuitOpen:
		return http.StatusServiceUnavailable
	case CodeLimitExceeded:
		return http.StatusTooManyRequests
	case CodeCaptureTooLarge:
		return http.StatusRequestEntityTooLarge
	case CodeConflict, CodeSessionClosed:
		return http.StatusConflict
	case CodeUnsupported:
		return http.StatusNotImplemented
	case CodeCanceled:
		return 499
	default:
		return http.StatusInternalServerError
	}
}

// NewError builds an Error.
func NewError(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// invalidParamsCode is the code of the protocol's "Invalid params" error.
const invalidParamsCode = -32602

// WrapError wraps cause in an Error with code. A protocol command that the browser refuses because of
// its parameters is the caller's mistake, whatever the code the call site expected to need: the values
// of those parameters come from the request.
func WrapError(code string, cause error, format string, args ...any) *Error {
	var pe *cdproto.Error
	if code == CodeProtocol && errors.As(cause, &pe) && pe.Code == invalidParamsCode {
		code = CodeInvalidArgument
	}
	message := fmt.Sprintf(format, args...)
	if (code == CodeProtocol || code == CodeInternal) && TargetGone(cause) {
		// The browser ended the tab (a popup that closed itself, say): the page is closed, as it is for every
		// other operation, and not a protocol error of this one.
		code, message = CodeSessionClosed, message+": the page is no longer available"
	}
	return &Error{Code: code, Message: message, cause: cause}
}

// TargetGone reports whether err says that the browser has ended the tab that a command was sent to.
func TargetGone(err error) bool {
	return errors.Is(err, chromedp.ErrTargetDetached) || errors.Is(err, chromedp.ErrNoTarget)
}

// WithDetails attaches structured details.
func (e *Error) WithDetails(d any) *Error {
	e.Details = d
	return e
}

// AsError converts any error into an *Error, classifying common failures.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var exc *chromedp.ExceptionError
	if errors.As(err, &exc) {
		text := exceptionText(exc)
		out := &Error{Code: CodeJSException, Message: "javascript exception: " + text, cause: err}
		// Exceptions raised by Surfmonkey's own page helpers map to the
		// matching API error codes instead of a generic script failure.
		switch msg := strings.TrimPrefix(strings.TrimPrefix(text, "Error: "), "SurfmonkeyTimeout: "); {
		case strings.HasPrefix(msg, "no element matches"):
			out.Code, out.Message = CodeElementNotFound, msg
		case strings.HasPrefix(msg, "timed out waiting"):
			out.Code, out.Message = CodeTimeout, msg
		case strings.HasPrefix(msg, "invalid CSS selector"), strings.HasPrefix(msg, "invalid role selector"), strings.HasPrefix(msg, "unknown selector engine"), strings.HasPrefix(msg, "unknown element state"), strings.HasPrefix(msg, "unknown element action"), strings.HasPrefix(msg, "selector is required"), strings.HasPrefix(msg, "nth needs"), strings.HasPrefix(msg, "element is not inside a form"):
			out.Code, out.Message = CodeInvalidArgument, msg
		}
		if exc.ExceptionDetails != nil {
			out.Details = map[string]any{
				"text":         exc.Text,
				"lineNumber":   exc.LineNumber,
				"columnNumber": exc.ColumnNumber,
				"url":          exc.URL,
			}
			if exc.Exception != nil {
				out.Details.(map[string]any)["description"] = exc.Exception.Description
			}
		}
		return out
	}
	var loadErr *chromedp.LoadError
	if errors.As(err, &loadErr) {
		return &Error{Code: CodeNavigationFailed, Message: "navigation failed: " + loadErr.ErrorText, cause: err, Details: map[string]any{"errorText": loadErr.ErrorText}}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return &Error{Code: CodeTimeout, Message: "operation timed out", cause: err}
	case errors.Is(err, context.Canceled):
		return &Error{Code: CodeCanceled, Message: "operation canceled", cause: err}
	case errors.Is(err, chromedp.ErrNoResults):
		return &Error{Code: CodeElementNotFound, Message: "no element matched the selector", cause: err}
	case errors.Is(err, chromedp.ErrNotVisible):
		return &Error{Code: CodeElementNotFound, Message: "element is not visible", cause: err}
	case errors.Is(err, chromedp.ErrTargetDetached), errors.Is(err, chromedp.ErrNoTarget):
		return &Error{Code: CodeSessionClosed, Message: "the page is no longer available", cause: err}
	case errors.Is(err, chromedp.ErrPollingTimeout):
		return &Error{Code: CodeTimeout, Message: "wait condition was not met in time", cause: err}
	case errors.Is(err, chromedp.ErrInvalidDimensions), errors.Is(err, chromedp.ErrInvalidBoxModel):
		return &Error{Code: CodeElementNotFound, Message: "element has no layout box", cause: err}
	case errors.Is(err, chromedp.ErrJSNull), errors.Is(err, chromedp.ErrJSUndefined):
		return &Error{Code: CodeJSException, Message: "script returned no value", cause: err}
	}
	msg := err.Error()
	var pe *cdproto.Error
	switch {
	case strings.Contains(msg, "Could not find node"), strings.Contains(msg, "No node with given id"):
		return &Error{Code: CodeElementNotFound, Message: "element not found", cause: err}
	case strings.Contains(msg, "Cannot navigate to invalid URL"):
		return &Error{Code: CodeInvalidArgument, Message: "invalid URL", cause: err}
	case strings.Contains(msg, "wasn't found"), strings.Contains(msg, "not found"):
		return &Error{Code: CodeProtocol, Message: msg, cause: err}
	// As in WrapError: what the browser refuses as a parameter was made from the request, a coordinate that no
	// screen has for one.
	case strings.Contains(msg, "Invalid parameters"), strings.Contains(msg, "invalid argument"), errors.As(err, &pe) && pe.Code == invalidParamsCode:
		return &Error{Code: CodeInvalidArgument, Message: msg, cause: err}
	case strings.Contains(msg, "lost connection"), strings.Contains(msg, "browser"):
		return &Error{Code: CodeBrowserUnavailable, Message: msg, cause: err}
	}
	return &Error{Code: CodeInternal, Message: msg, cause: err}
}

func exceptionText(e *chromedp.ExceptionError) string {
	if e == nil || e.ExceptionDetails == nil {
		return "unknown exception"
	}
	d := e.ExceptionDetails
	if d.Exception != nil && d.Exception.Description != "" {
		desc := d.Exception.Description
		if i := strings.Index(desc, "\n"); i > 0 {
			desc = desc[:i]
		}
		return desc
	}
	return d.Text
}
