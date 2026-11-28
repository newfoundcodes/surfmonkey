package browser

import (
	"strings"
	"testing"

	"github.com/chromedp/cdproto"
)

// The browser refuses a command whose parameters are wrong with the protocol's "Invalid params" error. Where
// the parameters were made from the request, that is a 400 and not a failure of the protocol.
func TestProtocolErrorsAboutParametersAreInvalidArguments(t *testing.T) {
	invalid := &cdproto.Error{Code: -32602, Message: "At least one of the url and domain needs to be specified"}
	err := WrapError(CodeProtocol, invalid, "delete cookies")
	if err.Code != CodeInvalidArgument {
		t.Fatalf("invalid parameters should be an invalid argument, got %s", err.Code)
	}
	if got := err.Error(); !strings.Contains(got, "delete cookies") || !strings.Contains(got, "At least one of the url and domain") {
		t.Fatalf("the message should say what was asked and what the browser answered: %q", got)
	}
	other := &cdproto.Error{Code: -32000, Message: "Tracing has already been started"}
	if got := WrapError(CodeProtocol, other, "start tracing").Code; got != CodeProtocol {
		t.Fatalf("another protocol error stays one, got %s", got)
	}
	if got := WrapError(CodeTimeout, invalid, "wait").Code; got != CodeTimeout {
		t.Fatalf("a call site that chose another code keeps it, got %s", got)
	}
}
