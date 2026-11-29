package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// The tests of the query decoder that follow use structs of their own, so that each one is about one rule of the
// decoder and a change to a request type of the API cannot make it pass or fail. They are quick and need no server,
// which is what lets `make mutation-test` run them again for every change that the mutation tester makes.

type queryInner struct {
	Width  int     `json:"width"`
	Ratio  float64 `json:"ratio"`
	Hidden string  `json:"-"`
}

type QueryBase struct {
	Inherited string `json:"inherited"`
	Plain     string // no tag: named by the Go name
}

type queryNamedKey string

// QueryText is exported so that a struct that embeds it has a field of that name.
type QueryText string

type queryTarget struct {
	QueryBase
	Name      string            `json:"name"`
	Count     int               `json:"count"`
	Small     int8              `json:"small"`
	Big       uint              `json:"big"`
	Ratio     float32           `json:"ratio"`
	On        bool              `json:"on"`
	Optional  *string           `json:"optional,omitempty"`
	OptInt    *int              `json:"optInt"`
	Tags      []string          `json:"tags"`
	Numbers   []int             `json:"numbers"`
	Blob      []byte            `json:"blob"`
	Raw       json.RawMessage   `json:"raw"`
	Headers   map[string]string `json:"headers"`
	Named     map[queryNamedKey]int
	JSONMap   map[string]any `json:"jsonMap"`
	Any       any            `json:"any"`
	Inner     *queryInner    `json:"inner"`
	Value     queryInner     `json:"value"`
	Objects   []queryInner   `json:"objects"`
	Skipped   string         `json:"-"`
	unexposed string
	Unsupport chan int     `json:"chan"`
	Speaker   fmt.Stringer `json:"speaker"`
	Pretty    string       `json:"pretty"`
	APIKey    string       `json:"api_key"`
	Download  string       `json:"download"`
	Fields    string       `json:"fields"`
	Response  string       `json:"response"`
	Stream    string       `json:"stream"`
}

func decode(t *testing.T, query string) (queryTarget, error) {
	t.Helper()
	values, err := url.ParseQuery(query)
	if err != nil {
		t.Fatalf("the test's query %q: %v", query, err)
	}
	var dst queryTarget
	return dst, decodeQuery(values, &dst)
}

func mustDecode(t *testing.T, query string) queryTarget {
	t.Helper()
	dst, err := decode(t, query)
	if err != nil {
		t.Fatalf("%q: %v", query, err)
	}
	if dst.unexposed != "" {
		t.Fatalf("%q: the decoder wrote an unexported field", query)
	}
	return dst
}

func TestQueryDecoderNeedsAPointerToAStruct(t *testing.T) {
	values := url.Values{"a": {"1"}}
	var n int
	var s queryTarget
	for name, dst := range map[string]any{"nil": nil, "a struct": s, "a pointer to an int": &n, "an int": 3, "a map": map[string]string{}} {
		if err := decodeQuery(values, dst); err == nil || !strings.Contains(err.Error(), "pointer to a struct") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if err := decodeQuery(nil, &s); err != nil {
		t.Errorf("no parameters: %v", err)
	}
}

func TestQueryDecoderKeepsTheLastValueOfARepeatedParameter(t *testing.T) {
	if got := mustDecode(t, "name=first&name=second&name=third").Name; got != "third" {
		t.Fatalf("name = %q", got)
	}
	// A key without a value is skipped, not an error.
	var dst queryTarget
	if err := decodeQuery(url.Values{"name": {}}, &dst); err != nil || dst.Name != "" {
		t.Fatalf("an empty list of values: %v %q", err, dst.Name)
	}
}

func TestQueryDecoderLeavesTheControlParametersToTheHandlers(t *testing.T) {
	// The server reads these itself: they are not fields of the request, even where a request has one by that name.
	got := mustDecode(t, "pretty=1&api_key=k&download=1&fields=a,b&response=binary&stream=1&name=kept")
	if got.Pretty != "" || got.APIKey != "" || got.Download != "" || got.Fields != "" || got.Response != "" || got.Stream != "" {
		t.Fatalf("a control parameter was decoded: %+v", got)
	}
	if got.Name != "kept" {
		t.Fatalf("name = %q", got.Name)
	}
	// And a request without such a field does not refuse them.
	var small struct {
		Name string `json:"name"`
	}
	if err := decodeQuery(url.Values{"pretty": {"1"}, "api_key": {"k"}, "name": {"x"}}, &small); err != nil || small.Name != "x" {
		t.Fatalf("%v %+v", err, small)
	}
}

func TestQueryDecoderRefusesWhatItDoesNotKnow(t *testing.T) {
	for query, want := range map[string]string{
		"nope=1":                     `unknown query parameter "nope"`,
		"name=a&nope.x=1":            `unknown query parameter "nope.x"`,
		"=x":                         `unknown query parameter ""`,
		"value=1":                    `query parameter "value" addresses an object; use dotted sub keys`,
		"inner=1":                    `query parameter "inner" addresses an object; use dotted sub keys`,
		"count.x=1":                  `query parameter "count.x" cannot be set`,
		"tags.x=1":                   `query parameter "tags.x" cannot be set`,
		"inner.nope=1":               `unknown query parameter "inner.nope"`,
		"unexposed=1":                `unknown query parameter "unexposed"`,
		"skipped=1":                  `unknown query parameter "skipped"`,
		"chan=1":                     `query parameter "chan" is not supported`,
		"speaker=x":                  `query parameter "speaker" is not supported`,
		"on=maybe":                   `query parameter "on" must be a boolean`,
		"count=1.5":                  `query parameter "count" must be an integer`,
		"count=":                     `query parameter "count" must be an integer`,
		"count=99999999999999999999": `query parameter "count" must be an integer`,
		"big=-1":                     `query parameter "big" must be a positive integer`,
		"big=x":                      `query parameter "big" must be a positive integer`,
		"ratio=fast":                 `query parameter "ratio" must be a number`,
		"objects=notjson":            `query parameter "objects" expects JSON objects`,
		"jsonMap=notjson":            `query parameter "jsonMap" expects a JSON value`,
	} {
		_, err := decode(t, query)
		if err == nil {
			t.Errorf("%q was accepted", query)
			continue
		}
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest {
			t.Errorf("%q: %v is not a 400", query, err)
		}
		if err.Error() != want {
			t.Errorf("%q: error %q, want %q", query, err.Error(), want)
		}
	}
}

func TestQueryDecoderReadsScalars(t *testing.T) {
	got := mustDecode(t, "name=Ada+Lovelace&count=-42&small=7&big=18446744073709551615&ratio=0.25&on=true")
	if got.Name != "Ada Lovelace" || got.Count != -42 || got.Small != 7 || got.Big != 18446744073709551615 || got.Ratio != 0.25 || !got.On {
		t.Fatalf("%+v", got)
	}
	for query, want := range map[string]bool{"on": true, "on=": true, "on=1": true, "on=t": true, "on=TRUE": true, "on=false": false, "on=0": false, "on=F": false} {
		if got := mustDecode(t, query).On; got != want {
			t.Errorf("%q: on = %v, want %v", query, got, want)
		}
	}
	if got := mustDecode(t, "count=0").Count; got != 0 {
		t.Errorf("count = %d", got)
	}
}

func TestQueryDecoderMatchesNamesWithoutRegardToCaseAndByEitherName(t *testing.T) {
	for _, query := range []string{"name=x", "NAME=x", "Name=x"} {
		if got := mustDecode(t, query).Name; got != "x" {
			t.Errorf("%q: name = %q", query, got)
		}
	}
	// The name in the tag, and the name of the Go field.
	if got := mustDecode(t, "plain=p").Plain; got != "p" {
		t.Errorf("a field without a tag: %q", got)
	}
	if got := mustDecode(t, "Plain=p").Plain; got != "p" {
		t.Errorf("a field without a tag, by its Go name: %q", got)
	}
	if got := mustDecode(t, "optional=o").Optional; got == nil || *got != "o" {
		t.Errorf("a tag with options: %v", got)
	}
}

func TestQueryDecoderPromotesTheFieldsOfAnEmbeddedStruct(t *testing.T) {
	got := mustDecode(t, "inherited=a&plain=b")
	if got.Inherited != "a" || got.Plain != "b" {
		t.Fatalf("%+v", got)
	}

	type viaPointer struct {
		*QueryBase
		Own string `json:"own"`
	}
	var vp viaPointer
	if err := decodeQuery(url.Values{"inherited": {"x"}, "own": {"y"}}, &vp); err != nil {
		t.Fatal(err)
	}
	if vp.QueryBase == nil || vp.Inherited != "x" || vp.Own != "y" {
		t.Fatalf("an embedded pointer is allocated when a field of it is set: %+v", vp)
	}

	// An embedded struct with a name of its own is a field, not a place to look for fields.
	type named struct {
		QueryBase `json:"base"`
	}
	var n named
	if err := decodeQuery(url.Values{"inherited": {"x"}}, &n); err == nil {
		t.Fatal("a field of a struct that was embedded under a name was found without it")
	}
	if err := decodeQuery(url.Values{"base.inherited": {"x"}}, &n); err != nil || n.Inherited != "x" {
		t.Fatalf("%v %+v", err, n)
	}

	// An embedded type that is not a struct has nothing to promote, and is not a parameter by the name of its type.
	type embedsText struct {
		QueryText
		Own string `json:"own"`
	}
	var e embedsText
	if err := decodeQuery(url.Values{"own": {"y"}}, &e); err != nil || e.Own != "y" {
		t.Fatalf("%v %+v", err, e)
	}
	if err := decodeQuery(url.Values{"querytext": {"z"}}, &e); err == nil || e.QueryText != "" {
		t.Fatalf("a parameter set an embedded string: %v %+v", err, e)
	}
}

func TestQueryDecoderAllocatesPointersOnlyForWhatItSets(t *testing.T) {
	got := mustDecode(t, "name=x")
	if got.Inner != nil || got.Optional != nil || got.OptInt != nil {
		t.Fatalf("a pointer was allocated for nothing: %+v", got)
	}
	got = mustDecode(t, "inner.width=800&inner.ratio=1.5&optInt=0")
	if got.Inner == nil || got.Inner.Width != 800 || got.Inner.Ratio != 1.5 {
		t.Fatalf("%+v", got.Inner)
	}
	if got.OptInt == nil || *got.OptInt != 0 {
		t.Fatalf("a pointer to a zero is not nil: %v", got.OptInt)
	}
	// A field that the JSON name hides is not reachable.
	if _, err := decode(t, "inner.hidden=x"); err == nil {
		t.Fatal(`a field tagged "-" was set`)
	}
	got = mustDecode(t, "value.width=3")
	if got.Value.Width != 3 {
		t.Fatalf("a struct that is not a pointer: %+v", got.Value)
	}
}

func TestQueryDecoderKeepsWhatEarlierParametersSetInANestedPointer(t *testing.T) {
	// Two parameters reach the same pointer: the second does not start over.
	got := mustDecode(t, "inner.width=1&inner.ratio=2")
	if got.Inner == nil || got.Inner.Width != 1 || got.Inner.Ratio != 2 {
		t.Fatalf("%+v", got.Inner)
	}
}

func TestQueryDecoderBuildsMapsFromTheRestOfTheKey(t *testing.T) {
	got := mustDecode(t, "headers.X-Debug=1&headers.Accept-Language=de&headers.a.b.c=dots")
	want := map[string]string{"X-Debug": "1", "Accept-Language": "de", "a.b.c": "dots"}
	if !reflect.DeepEqual(got.Headers, want) {
		t.Fatalf("headers = %v, want %v", got.Headers, want)
	}
	if got := mustDecode(t, "name=x").Headers; got != nil {
		t.Fatalf("a map nobody set is not made: %v", got)
	}
	// Named key types and values that are not strings.
	got = mustDecode(t, "named.k=7")
	if got.Named["k"] != 7 || len(got.Named) != 1 {
		t.Fatalf("named = %v", got.Named)
	}
	if _, err := decode(t, "named.k=seven"); err == nil || !strings.Contains(err.Error(), `"named.k" must be an integer`) {
		t.Fatalf("a value that does not fit the map: %v", err)
	}
	// A map can also come as one JSON object.
	got = mustDecode(t, `headers={"A":"1","B":"2"}`)
	if !reflect.DeepEqual(got.Headers, map[string]string{"A": "1", "B": "2"}) {
		t.Fatalf("headers = %v", got.Headers)
	}
	got = mustDecode(t, `jsonMap={"a":[1,2],"b":null}`)
	if len(got.JSONMap) != 2 || got.JSONMap["b"] != nil {
		t.Fatalf("jsonMap = %v", got.JSONMap)
	}
}

func TestQueryDecoderSplitsListsAtCommas(t *testing.T) {
	got := mustDecode(t, "tags=a,b,,%20c%20,d&numbers=1,2,%203")
	if !reflect.DeepEqual(got.Tags, []string{"a", "b", "c", "d"}) {
		t.Fatalf("tags = %q", got.Tags)
	}
	if !reflect.DeepEqual(got.Numbers, []int{1, 2, 3}) {
		t.Fatalf("numbers = %v", got.Numbers)
	}
	// An empty list is an empty list, not a missing one, and a list of nothing but commas too.
	for _, query := range []string{"tags=", "tags=,,"} {
		got = mustDecode(t, query)
		if got.Tags == nil || len(got.Tags) != 0 {
			t.Errorf("%q: tags = %#v", query, got.Tags)
		}
	}
	if _, err := decode(t, "numbers=1,x"); err == nil || !strings.Contains(err.Error(), `"numbers" must be an integer`) {
		t.Fatalf("an element that is not a number: %v", err)
	}
	// The last parameter wins as a whole; lists are not appended.
	if got := mustDecode(t, "tags=a&tags=b,c").Tags; !reflect.DeepEqual(got, []string{"b", "c"}) {
		t.Fatalf("tags = %q", got)
	}
}

func TestQueryDecoderReadsObjectsOfAListAsJSON(t *testing.T) {
	got := mustDecode(t, `objects={"width":1}`)
	if len(got.Objects) != 1 || got.Objects[0].Width != 1 {
		t.Fatalf("%+v", got.Objects)
	}
	// The list is split at commas first, so an object that holds one is not one object: the decoder says so.
	if _, err := decode(t, `objects={"width":1,"ratio":2}`); err == nil || !strings.Contains(err.Error(), "expects JSON objects") {
		t.Fatalf("%v", err)
	}
	got = mustDecode(t, `objects={"width":1},{"width":2}`)
	if len(got.Objects) != 2 || got.Objects[1].Width != 2 {
		t.Fatalf("%+v", got.Objects)
	}
}

func TestQueryDecoderTakesBytesWhole(t *testing.T) {
	if got := mustDecode(t, "blob=a,b,c").Blob; string(got) != "a,b,c" {
		t.Fatalf("blob = %q", got)
	}
}

func TestQueryDecoderKeepsValidJSONRawAndQuotesTheRest(t *testing.T) {
	for query, want := range map[string]string{
		`raw={"a":1}`: `{"a":1}`,
		`raw=[1,2]`:   `[1,2]`,
		`raw=12`:      `12`,
		`raw=true`:    `true`,
		`raw=null`:    `null`,
		`raw=hello`:   `"hello"`,
		`raw={bad`:    `"{bad"`,
		`raw=`:        `""`,
	} {
		if got := string(mustDecode(t, query).Raw); got != want {
			t.Errorf("%q: raw = %s, want %s", query, got, want)
		}
	}
}

func TestQueryDecoderReadsAnythingAsJSONOrAsText(t *testing.T) {
	for query, want := range map[string]any{
		"any=12":      float64(12),
		`any="x"`:     "x",
		"any=true":    true,
		"any=[1,2]":   []any{float64(1), float64(2)},
		"any=plain":   "plain",
		"any=":        "",
		`any={"a":1}`: map[string]any{"a": float64(1)},
		"any={broken": "{broken",
		"any=null":    nil,
	} {
		if got := mustDecode(t, query).Any; !reflect.DeepEqual(got, want) {
			t.Errorf("%q: any = %#v, want %#v", query, got, want)
		}
	}
}
