package browser

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/chromedp/cdproto"
)

func TestNetworkConditionsAreValidatedBeforeTheBrowserSeesThem(t *testing.T) {
	good := []NetworkConditions{
		{},
		{ConnectionType: "cellular3g", LatencyMs: 200, DownloadThroughput: 50000, UploadThroughput: 20000},
		{DownloadThroughput: -1, UploadThroughput: -1},
		{Offline: true, ConnectionType: "none"},
	}
	for _, c := range good {
		if err := c.Validate(); err != nil {
			t.Errorf("%+v should be accepted: %v", c, err)
		}
	}
	bad := map[string]NetworkConditions{
		"connectionType": {ConnectionType: "carrier-pigeon"},
		"latencyMs":      {LatencyMs: -1},
		"Throughput":     {DownloadThroughput: -2},
	}
	for want, c := range bad {
		err := c.Validate()
		var be *Error
		if !errors.As(err, &be) || be.Code != CodeInvalidArgument || !strings.Contains(be.Message, want) {
			t.Errorf("%+v should be an invalid argument that names %q, got %v", c, want, err)
		}
	}
}

func TestGeolocationIsValidatedBeforeTheBrowserSeesIt(t *testing.T) {
	for _, g := range []Geolocation{{}, {Latitude: 90, Longitude: -180, Accuracy: 5}, {Latitude: -90, Longitude: 180}, {Latitude: 37.7749, Longitude: -122.4194}} {
		if err := g.Validate(); err != nil {
			t.Errorf("%+v should be accepted: %v", g, err)
		}
	}
	bad := map[string]Geolocation{
		"latitude":  {Latitude: 90.5},
		"longitude": {Longitude: 181},
		"accuracy":  {Accuracy: -1},
		"NaN":       {Latitude: math.NaN()},
	}
	for name, g := range bad {
		err := g.Validate()
		var be *Error
		if !errors.As(err, &be) || be.Code != CodeInvalidArgument {
			t.Errorf("%s: %+v should be an invalid argument, got %v", name, g, err)
		}
	}
}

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

// An operation that runs chromedp actions hands on what the browser answered. A refused parameter is the caller's
// mistake there too: a drag from a coordinate that no screen has is one.
func TestARefusedParameterOfAnActionIsAnInvalidArgument(t *testing.T) {
	refused := fmt.Errorf("drag: %w", &cdproto.Error{Code: -32602, Message: "Invalid coordinates"})
	if got := AsError(refused); got.Code != CodeInvalidArgument || !strings.Contains(got.Error(), "Invalid coordinates") {
		t.Fatalf("a refused parameter: %s %q", got.Code, got.Error())
	}
	if got := AsError(&cdproto.Error{Code: -32000, Message: "something broke"}).Code; got != CodeInternal {
		t.Fatalf("another protocol error stays a failure of the server, got %s", got)
	}
}

// A pointer event far outside any screen is refused before the browser sees it, in every operation that takes a point.
func TestPointerCoordinatesThatNoScreenHasAreRefused(t *testing.T) {
	var page *Page // none of these may get as far as the page
	ctx := context.Background()
	for name, run := range map[string]func() (*ActionResult, error){
		"click": func() (*ActionResult, error) { return page.Click(ctx, ClickOptions{X: 1e300}) },
		"hover": func() (*ActionResult, error) { return page.Hover(ctx, ElementRef{}, 0, -1e300) },
		"wheel": func() (*ActionResult, error) { return page.Scroll(ctx, ScrollOptions{Wheel: true, DeltaY: 1e300}) },
		"mouse": func() (*ActionResult, error) { return page.Mouse(ctx, MouseOptions{Type: "move", X: 2.2e240}) },
		"drag":  func() (*ActionResult, error) { return page.Drag(ctx, DragOptions{ToY: -1e300}) },
		"tap":   func() (*ActionResult, error) { return page.Tap(ctx, TapOptions{X: math.Inf(1)}) },
	} {
		_, err := run()
		var e *Error
		if !errors.As(err, &e) || e.Code != CodeInvalidArgument {
			t.Errorf("%s: got %v, want an invalid argument", name, err)
		}
	}
	if err := checkPointer(0, -5, 1e7, math.NaN()); err == nil {
		t.Error("a coordinate that is no number is accepted")
	}
	if err := checkPointer(0, -5, 1920.5, maxPointerCoordinate); err != nil {
		t.Errorf("coordinates of a screen are refused: %v", err)
	}
}

// A page reports the emulation it was given, and the response documents the values each field can hold; a value the
// API does not document must therefore be refused, not stored and sent back.
func TestEmulationFieldsOnlyTakeTheValuesTheyDocument(t *testing.T) {
	typ := reflect.TypeOf(EmulationOptions{})
	checked := 0
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		list := field.Tag.Get("enum")
		if list == "" || field.Type.Kind() != reflect.String {
			continue
		}
		checked++
		for _, ok := range strings.Split(list, ",") {
			o := EmulationOptions{}
			reflect.ValueOf(&o).Elem().Field(i).SetString(ok)
			if err := checkEnums(o); err != nil {
				t.Errorf("%s: the documented value %q is refused: %v", field.Name, ok, err)
			}
		}
		for _, bad := range []string{"__not_in_enum__", strings.ToUpper(strings.Split(list, ",")[0]) + "x", " " + strings.Split(list, ",")[0]} {
			o := EmulationOptions{}
			reflect.ValueOf(&o).Elem().Field(i).SetString(bad)
			err := checkEnums(o)
			var e *Error
			if !errors.As(err, &e) || e.Code != CodeInvalidArgument {
				t.Errorf("%s: %q is not one of %s but was not refused as an invalid argument: %v", field.Name, bad, list, err)
				continue
			}
			if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); !strings.Contains(e.Message, name+" must be one of") {
				t.Errorf("%s: the message does not name the field: %s", field.Name, e.Message)
			}
		}
	}
	if checked < 8 {
		t.Fatalf("only %d enum fields were found on EmulationOptions; the media features alone are six", checked)
	}
	if err := checkEnums(EmulationOptions{}); err != nil {
		t.Errorf("an empty value means no override and must be accepted: %v", err)
	}
}

// A page whose origin cannot hold a permission has no clipboard, as a page that has no clipboard API has none: 422.
// Any other failure of the grant is what it was.
func TestAClipboardThatTheOriginOfThePageCannotHaveIsTheStateOfThePage(t *testing.T) {
	opaque := WrapError(CodeInvalidArgument, errors.New("Permission can't be granted to opaque origins. (-32602)"), "grant permission %q", "clipboard-read")
	var be *Error
	if err := clipboardGrantError(opaque); !errors.As(err, &be) || be.Code != CodeJSException || be.HTTPStatus() != 422 {
		t.Fatalf("an opaque origin was reported as %v", err)
	}
	other := WrapError(CodeInvalidArgument, errors.New("some other refusal"), "grant permission %q", "clipboard-read")
	if err := clipboardGrantError(other); !errors.Is(err, other) {
		t.Fatalf("another refusal was changed into %v", err)
	}
	if err := clipboardGrantError(nil); err != nil {
		t.Fatalf("no error became %v", err)
	}
}
