package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/jobs"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// Problem is an RFC 9457 problem details document.
type Problem struct {
	Type      string `json:"type" doc:"URI identifying the error class." example:"https://newfoundcodes.github.io/surfmonkey/errors/invalid_argument"`
	Title     string `json:"title" doc:"Short human readable summary." example:"Bad Request"`
	Status    int    `json:"status" doc:"HTTP status code." example:"400"`
	Detail    string `json:"detail,omitempty" doc:"Explanation specific to this occurrence." example:"url or html is required"`
	Instance  string `json:"instance,omitempty" doc:"Request path that produced the error."`
	Code      string `json:"code" doc:"Machine readable error code." example:"invalid_argument"`
	RequestID string `json:"requestId,omitempty" doc:"Request id for correlation with logs."`
	TraceID   string `json:"traceId,omitempty" doc:"Trace id of the request when tracing is on or a traceparent was received; quote it with the request id."`
	Runbook   string `json:"runbook,omitempty" doc:"Documentation page with the diagnosis steps and fixes for this code."`
	Details   any    `json:"details,omitempty" doc:"Structured details such as the navigation result or a JavaScript stack."`
}

// APIError is an error raised by the HTTP layer.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details any
	cause   error
}

// Error implements the error interface.
func (e *APIError) Error() string { return e.Message }

// Unwrap returns the cause.
func (e *APIError) Unwrap() error { return e.cause }

// ErrorCode implements jobs.ErrorCoder.
func (e *APIError) ErrorCode() string { return e.Code }

// ErrorDetails implements jobs.ErrorCoder.
func (e *APIError) ErrorDetails() any { return e.Details }

// Errorf builds an APIError.
func Errorf(status int, code, format string, args ...any) *APIError {
	return &APIError{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// BadRequest builds a 400 error.
func BadRequest(format string, args ...any) *APIError {
	return Errorf(http.StatusBadRequest, "invalid_argument", format, args...)
}

// NotFound builds a 404 error.
func NotFound(format string, args ...any) *APIError {
	return Errorf(http.StatusNotFound, "not_found", format, args...)
}

// WithDetails attaches details.
func (e *APIError) WithDetails(d any) *APIError {
	e.Details = d
	return e
}

const problemTypeBase = "https://newfoundcodes.github.io/surfmonkey/errors/"

// toProblem converts any error into a Problem.
func toProblem(err error, instance, requestID string) *Problem {
	p := &Problem{Status: http.StatusInternalServerError, Code: browser.CodeInternal, Instance: instance, RequestID: requestID}
	var apiErr *APIError
	var bErr *browser.Error
	var denied *urlpolicy.DeniedError
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	var maxBytes *http.MaxBytesError
	var unavailable *jobs.UnavailableError
	switch {
	case errors.As(err, &apiErr):
		p.Status, p.Code, p.Detail, p.Details = apiErr.Status, apiErr.Code, apiErr.Message, apiErr.Details
	case errors.As(err, &bErr):
		p.Status, p.Code, p.Detail, p.Details = bErr.HTTPStatus(), bErr.Code, bErr.Error(), bErr.Details
	case errors.As(err, &denied):
		p.Status, p.Code, p.Detail = http.StatusForbidden, browser.CodeURLDenied, denied.Error()
	case errors.As(err, &maxBytes):
		p.Status, p.Code, p.Detail = http.StatusRequestEntityTooLarge, "payload_too_large", fmt.Sprintf("request body exceeds %d bytes", maxBytes.Limit)
	case errors.As(err, &syntax):
		p.Status, p.Code, p.Detail = http.StatusBadRequest, browser.CodeInvalidArgument, fmt.Sprintf("malformed JSON at offset %d: %v", syntax.Offset, syntax)
	case errors.As(err, &typeErr):
		p.Status, p.Code, p.Detail = http.StatusBadRequest, browser.CodeInvalidArgument, fmt.Sprintf("field %q expects %s but got %s", typeErr.Field, typeErr.Type, typeErr.Value)
	case errors.Is(err, jobs.ErrNotFound):
		p.Status, p.Code, p.Detail = http.StatusNotFound, browser.CodeNotFound, "job not found"
	case errors.Is(err, jobs.ErrQueueFull):
		p.Status, p.Code, p.Detail = http.StatusTooManyRequests, browser.CodeLimitExceeded, "job queue is full"
	case errors.As(err, &unavailable):
		p.Status, p.Code, p.Detail = http.StatusServiceUnavailable, "queue_unavailable", unavailable.Error()
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		p.Status, p.Code, p.Detail = http.StatusBadRequest, browser.CodeInvalidArgument, "request body is empty or truncated"
	case errors.Is(err, context.DeadlineExceeded):
		p.Status, p.Code, p.Detail = http.StatusGatewayTimeout, browser.CodeTimeout, "operation timed out"
	case errors.Is(err, context.Canceled):
		p.Status, p.Code, p.Detail = 499, browser.CodeCanceled, "request canceled"
	default:
		msg := err.Error()
		if strings.Contains(msg, "unknown field") {
			p.Status, p.Code, p.Detail = http.StatusBadRequest, browser.CodeInvalidArgument, msg
		} else {
			p.Detail = msg
		}
	}
	p.Type = problemTypeBase + p.Code
	p.Title = http.StatusText(p.Status)
	if p.Title == "" {
		p.Title = "Client Closed Request"
	}
	return p
}
