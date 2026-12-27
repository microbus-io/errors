/*
Copyright (c) 2023-2026 Microbus LLC and various contributors

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package errors

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	stderrors "errors"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

// jsonCaller is a caller that encodes and decodes errors with one of the versions of encoding/json.
type jsonCaller struct {
	name      string
	marshal   func(v any) ([]byte, error)
	unmarshal func(data []byte, v any) error
}

var jsonCallers = []jsonCaller{
	{
		"v1",
		jsonv1.Marshal,
		jsonv1.Unmarshal,
	},
	{
		"v2",
		func(v any) ([]byte, error) { return jsonv2.Marshal(v) },
		func(data []byte, v any) error { return jsonv2.Unmarshal(data, v) },
	},
}

// forEachCaller runs the test with a caller on v1 and one on v2 with no options.
func forEachCaller(t *testing.T, f func(t *testing.T, c jsonCaller)) {
	for _, c := range jsonCallers {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f(t, c)
		})
	}
}

// assertProperty checks the JSON of an error whose only property is p.
func assertProperty(t *testing.T, c jsonCaller, expected string, value any) {
	t.Helper()
	b, err := c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"p": value}})
	assertNil(t, err)
	assertEqual(t, `{"error":"x","p":`+expected+`}`, string(b))
}

func TestJSON_RoundTrip(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		tracedErr := &TracedError{
			Err:        stderrors.New("boom"),
			StatusCode: http.StatusGone,
			FaultCode:  "severed",
			Trace:      "0123456789abcdef0123456789abcdef",
			Stack:      []*StackFrame{{Function: "f", File: "f.go", Line: 12}},
			Properties: map[string]any{
				"zebra": "z", "apple": 1, "map": map[string]any{"b": true, "a": nil}, "list": []any{"x", 1.5}, "Error": "é",
			},
		}
		// These are the bytes that version 1.3.0 writes
		expected := `{"Error":"é","apple":1,"error":"boom","faultCode":"severed","list":["x",1.5],"map":{"a":null,"b":true},` +
			`"stack":[{"func":"f","file":"f.go","line":12}],"statusCode":410,"trace":"0123456789abcdef0123456789abcdef","zebra":"z"}`
		b, err := c.marshal(tracedErr)
		assertNil(t, err)
		assertEqual(t, expected, string(b))

		// Nested in a type of the caller
		type envelope struct {
			Err *TracedError `json:"err"`
		}
		b, err = c.marshal(envelope{tracedErr})
		assertNil(t, err)
		assertEqual(t, `{"err":`+expected+`}`, string(b))

		var decoded envelope
		assertNil(t, c.unmarshal(b, &decoded))
		assertEqual(t, "boom", decoded.Err.Error())
		assertEqual(t, http.StatusGone, decoded.Err.StatusCode)
		assertEqual(t, "severed", decoded.Err.FaultCode)
		assertEqual(t, tracedErr.Trace, decoded.Err.Trace)
		assertEqual(t, tracedErr.Stack, decoded.Err.Stack)
		assertEqual(t, map[string]any{
			"zebra": "z", "apple": 1.0, "map": map[string]any{"b": true, "a": nil}, "list": []any{"x", 1.5}, "Error": "é",
		}, decoded.Err.Properties)
	})
}

func TestJSON_ZeroValues(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		b, err := c.marshal(&TracedError{Err: stderrors.New("x"), Trace: zeroTrace})
		assertNil(t, err)
		assertEqual(t, `{"error":"x"}`, string(b))

		b, err = c.marshal(&TracedError{})
		assertNil(t, err)
		var noErr TracedError
		assertNil(t, c.unmarshal(b, &noErr))
		assertEqual(t, "<nil>", noErr.Error())

		b, err = c.marshal((*TracedError)(nil))
		assertNil(t, err)
		assertEqual(t, `null`, string(b))

		var decoded TracedError
		assertNil(t, c.unmarshal([]byte(`null`), &decoded))
		assertTrue(t, decoded.Properties != nil)
		assertEqual(t, 0, len(decoded.Properties))
	})
}

func TestJSON_ReservedNames(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		tracedErr := Convert(New("x", http.StatusGone, "statusCode", 1, "error", "p", "faultCode", "p", "trace", "p", "stack", "p", "StatusCode", 200))
		tracedErr.Stack = nil
		b, err := c.marshal(tracedErr)
		assertNil(t, err)
		assertEqual(t, `{"!BADKEY_error":"p","!BADKEY_faultCode":"p","!BADKEY_stack":"p","!BADKEY_statusCode":1,"!BADKEY_trace":"p",`+
			`"StatusCode":200,"error":"x","statusCode":410}`, string(b))
		assertEqual(t, 1, tracedErr.Properties["statusCode"]) // Renamed only in the JSON

		// The renamed property is an ordinary one from there on
		var passedOn TracedError
		assertNil(t, c.unmarshal(b, &passedOn))
		again, err := c.marshal(&passedOn)
		assertNil(t, err)
		assertEqual(t, string(b), string(again))

		// A property that has the prefixed name is kept
		b, err = c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"error": "p", "!BADKEY_error": "mine"}})
		assertNil(t, err)
		assertEqual(t, `{"!BADKEY_error":"mine","error":"x"}`, string(b))

		// A value that cannot be encoded
		b, err = c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"error": math.NaN()}})
		assertNil(t, err)
		assertEqual(t, `{"!BADVALUE_!BADKEY_error":"float64: unsupported value: NaN","error":"x"}`, string(b))

		var decoded TracedError
		assertNil(t, c.unmarshal([]byte(`{"error":"x","statusCode":410,"StatusCode":200,"FaultCode":"severed","FAULTCODE":"severed"}`), &decoded))
		assertEqual(t, http.StatusGone, decoded.StatusCode)
		assertEqual(t, "", decoded.FaultCode)
		assertEqual(t, map[string]any{"StatusCode": 200.0, "FaultCode": "severed", "FAULTCODE": "severed"}, decoded.Properties)
	})
}

func TestJSON_InvalidUTF8(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		b, err := c.marshal(&TracedError{
			Err:   stderrors.New("a\xffb"),
			Trace: "t\xff",
			Stack: []*StackFrame{{Function: "f\xff"}},
			Properties: map[string]any{
				"p":      "a\xffb",
				"map":    map[string]any{"k": "a\xffb"},
				"struct": struct{ S string }{"a\xffb"},
				"n\xff":  1,
			},
		})
		assertNil(t, err)
		assertTrue(t, jsontext.Value(b).IsValid())
		assertEqual(t, "{\"error\":\"a\uFFFDb\",\"map\":{\"k\":\"a\uFFFDb\"},\"n\uFFFD\":1,\"p\":\"a\uFFFDb\","+
			"\"stack\":[{\"func\":\"f\uFFFD\",\"file\":\"\",\"line\":0}],\"struct\":{\"S\":\"a\uFFFDb\"},\"trace\":\"t\uFFFD\"}", string(b))

		// Of names that become the same, the first by its original bytes is kept
		for range 20 {
			b, err = c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"n\xff": "ff", "n\xfe": "fe"}})
			assertNil(t, err)
			assertEqual(t, "{\"error\":\"x\",\"n\uFFFD\":\"fe\"}", string(b))
		}
		// But one that was valid takes precedence
		b, err = c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"n\xee": "ee", "n\uFFFD": "valid"}})
		assertNil(t, err)
		assertEqual(t, "{\"error\":\"x\",\"n\uFFFD\":\"valid\"}", string(b))
		// A name is taken even if its value cannot be encoded
		for _, first := range []string{"n\uFFFD", "n\xfe"} {
			b, err = c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{first: math.NaN(), "n\xff": "second"}})
			assertNil(t, err)
			assertEqual(t, "{\"!BADVALUE_n\uFFFD\":\"float64: unsupported value: NaN\",\"error\":\"x\"}", string(b))
		}
	})
}

func TestJSON_TolerantDecoding(t *testing.T) {
	t.Parallel()

	strict := func(data []byte, v any) error { return jsonv2.Unmarshal(data, v) }
	tolerant := map[string]func(data []byte, v any) error{
		"method": func(data []byte, v any) error { return v.(*TracedError).UnmarshalJSON(data) },
		"v1":     jsonv1.Unmarshal,
		"v2": func(data []byte, v any) error {
			return jsonv2.Unmarshal(data, v, jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true))
		},
	}
	cases := []struct {
		data       string
		message    string
		properties map[string]any
	}{
		{`{"error":"a\ud800b"}`, "a\uFFFDb", map[string]any{}},
		{"{\"error\":\"a\xffb\",\"p\":\"\xff\"}", "a\uFFFDb", map[string]any{"p": "\uFFFD"}},
		{`{"error":"x","error":"y"}`, "y", map[string]any{}},
		// The last value replaces the others, even if they are objects, and at any depth
		{`{"error":"x","p":{"a":1},"p":{"b":2}}`, "x", map[string]any{"p": map[string]any{"b": 2.0}}},
		{`{"error":"x","p":{"a":1},"p":2}`, "x", map[string]any{"p": 2.0}},
		{`{"error":"x","p":{"q":{"a":1},"q":{"b":2}}}`, "x", map[string]any{"p": map[string]any{"q": map[string]any{"b": 2.0}}}},
		{`{"error":"x","p":{"q":[1],"q":2}}`, "x", map[string]any{"p": map[string]any{"q": 2.0}}},
	}
	for _, tc := range cases {
		for _, unmarshal := range tolerant {
			var decoded TracedError
			assertNil(t, unmarshal([]byte(tc.data), &decoded))
			assertEqual(t, tc.message, decoded.Error())
			assertEqual(t, tc.properties, decoded.Properties)
		}
		// The decoder of a strict caller refuses the JSON before the error sees it
		var decoded TracedError
		assertTrue(t, strict([]byte(tc.data), &decoded) != nil)
	}
}

func TestJSON_Durations(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		assertProperty(t, c, `1500000000`, 1500*time.Millisecond)
		assertProperty(t, c, `{"D":1000}`, struct{ D time.Duration }{time.Microsecond})
	})
}

func TestJSON_Deterministic(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		for range 100 {
			assertProperty(t, c, `{"a":1,"b":2,"c":3,"d":4,"e":5,"f":6}`, map[string]int{"f": 6, "b": 2, "d": 4, "a": 1, "e": 5, "c": 3})
		}
	})
}

type unexportedOnly struct{ secret string }

type failing struct{}

func (failing) MarshalJSON() ([]byte, error) { return nil, stderrors.New("own failure") }

type panicky struct{}

func (panicky) MarshalJSON() ([]byte, error) { panic("marshal") }

type panickyError struct{}

func (panickyError) Error() string { panic("error") }

func TestJSON_UnencodableProperties(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		cyclic := map[string]any{}
		cyclic["self"] = cyclic
		cases := []struct {
			value  any
			prefix string // The versions of encoding/json differ in the rest of the reason
		}{
			{math.NaN(), "float64: unsupported value: NaN"},
			{make(chan int), "chan int: unsupported type"},
			{func() {}, "func(): unsupported type"},
			{map[string]any{"a": []any{math.Inf(1)}}, "map[string]interface {}: "},
			{cyclic, "map[string]interface {}: "},
			{failing{}, "errors.failing: "},
			{panicky{}, "errors.panicky: panic: marshal"},
			{panickyError{}, "errors.panickyError: panic: error"},
		}
		for _, tc := range cases {
			b, err := c.marshal(&TracedError{Err: stderrors.New("x"), StatusCode: 404, Properties: map[string]any{"p": tc.value, "q": 1}})
			assertNil(t, err)
			var decoded TracedError
			assertNil(t, c.unmarshal(b, &decoded))
			assertEqual(t, "x", decoded.Error())
			assertEqual(t, 404, decoded.StatusCode)
			assertEqual(t, 2, len(decoded.Properties))
			assertEqual(t, 1.0, decoded.Properties["q"])
			failure, _ := decoded.Properties["!BADVALUE_p"].(string)
			assertTrue(t, strings.HasPrefix(failure, tc.prefix))
		}

		// A property that has the prefixed name is kept
		b, err := c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"p": math.NaN(), "!BADVALUE_p": "mine"}})
		assertNil(t, err)
		assertEqual(t, `{"!BADVALUE_p":"mine","error":"x"}`, string(b))

		// The message is always a string
		b, err = c.marshal(&TracedError{Err: panickyError{}})
		assertNil(t, err)
		assertEqual(t, `{"error":"[errors.panickyError]"}`, string(b))
	})
	// v1 writes a struct with no exported fields as an empty object
	assertProperty(t, jsonCallers[0], `{}`, unexportedOnly{"s3cr3t"})
	b, err := jsonv2.Marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"p": unexportedOnly{"s3cr3t"}}})
	assertNil(t, err)
	assertEqual(t, `{"!BADVALUE_p":"errors.unexportedOnly: Go struct has no exported fields","error":"x"}`, string(b))
}

func TestJSON_ErrorProperties(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		assertProperty(t, c, `"boom"`, stderrors.New("boom"))
		assertProperty(t, c, `"get \"u\": boom"`, &url.Error{Op: "get", URL: "u", Err: stderrors.New("boom")})
		assertProperty(t, c, `null`, (*url.Error)(nil))
		assertProperty(t, c, `null`, (*TracedError)(nil))
		nested := &TracedError{Err: stderrors.New("y"), StatusCode: 404, Properties: map[string]any{"d": time.Second}}
		assertProperty(t, c, `{"d":1000000000,"error":"y","statusCode":404}`, nested)
		// The same error twice is not a cycle
		object := `{"d":1000000000,"error":"y","statusCode":404}`
		assertProperty(t, c, `[`+object+`,`+object+`]`, []any{nested, nested})
	})
}

func TestJSON_ErrorContainsItself(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		tracedErr := &TracedError{Err: stderrors.New("x"), Properties: map[string]any{}}
		tracedErr.Properties["self"] = tracedErr
		b, err := c.marshal(tracedErr)
		assertNil(t, err)
		assertEqual(t, `{"!BADVALUE_self":"*errors.TracedError: traced error contains itself","error":"x"}`, string(b))

		delete(tracedErr.Properties, "self")
		tracedErr.Properties["map"] = map[string]any{"self": tracedErr}
		b, err = c.marshal(tracedErr)
		assertNil(t, err)
		assertEqual(t, `{"!BADVALUE_map":"map[string]interface {}: traced error contains itself","error":"x"}`, string(b))

		// Through another error
		other := &TracedError{Err: stderrors.New("y"), Properties: map[string]any{"back": tracedErr}}
		tracedErr.Properties = map[string]any{"other": other}
		b, err = c.marshal(tracedErr)
		assertNil(t, err)
		assertEqual(t, `{"error":"x","other":{"!BADVALUE_back":"*errors.TracedError: traced error contains itself","error":"y"}}`, string(b))
	})
}

type embedsPointer struct {
	*TracedError
	Extra int
}

type embedsValue struct{ TracedError }

func TestJSON_CycleThroughCopy(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		for _, property := range []func(e *TracedError) any{
			func(e *TracedError) any { return []any{embedsPointer{e, 1}} },
			func(e *TracedError) any { return map[string]any{"k": &embedsPointer{e, 1}} },
			func(e *TracedError) any { return *e },
			func(e *TracedError) any { return embedsValue{*e} },
			func(e *TracedError) any { return []any{&embedsValue{*e}} },
			func(e *TracedError) any { clone := *e; return &clone },
			func(e *TracedError) any {
				return []any{embedsPointer{&TracedError{Err: stderrors.New("y"), Properties: map[string]any{"back": []any{embedsPointer{e, 1}}}}, 1}}
			},
		} {
			tracedErr := &TracedError{Err: stderrors.New("x"), Properties: map[string]any{}}
			tracedErr.Properties["p"] = property(tracedErr)
			b, err := c.marshal(tracedErr)
			assertNil(t, err)
			assertTrue(t, len(b) < 500)
			assertContains(t, string(b), "!BADVALUE_")
			assertContains(t, string(b), `"error":"x"`)
		}
	})
}

func TestJSON_SharedNotCycle(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		// Errors with no properties, or that are nested side by side, are not cycles
		leaf := &TracedError{Err: stderrors.New("leaf"), Properties: map[string]any{}}
		mid := &TracedError{Err: stderrors.New("mid"), Properties: map[string]any{"a": leaf, "b": []any{leaf, *leaf}}}
		b, err := c.marshal(&TracedError{Err: stderrors.New("top"), Properties: map[string]any{"m": mid, "n": mid}})
		assertNil(t, err)
		assertTrue(t, !strings.Contains(string(b), "!BADVALUE_"))
	})
}

func TestJSON_Depth(t *testing.T) {
	t.Parallel()

	nested := func(depth int) jsonv1.RawMessage {
		return jsonv1.RawMessage(strings.Repeat("[", depth) + strings.Repeat("]", depth))
	}
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		for _, tc := range []struct {
			depth int
			ok    bool
		}{{64, true}, {65, false}, {10000, false}, {10001, false}} {
			tracedErr := &TracedError{Err: stderrors.New("x"), Properties: map[string]any{"p": nested(tc.depth), "q": 1}}
			b, err := c.marshal(map[string]any{"err": tracedErr})
			assertNil(t, err)
			assertTrue(t, jsontext.Value(b).IsValid())
			assertEqual(t, !tc.ok, strings.Contains(string(b), "!BADVALUE_p"))
			assertContains(t, string(b), `"q":1`)
		}
		// The nesting of errors counts too, and stops at the error that is the limit
		chain := &TracedError{Err: stderrors.New("x")}
		for range 200 {
			chain = &TracedError{Err: stderrors.New("x"), Properties: map[string]any{"n": chain}}
		}
		b, err := c.marshal(chain)
		assertNil(t, err)
		assertContains(t, string(b), `"!BADVALUE_n":"*errors.TracedError: nested more than 64 levels deep"`)
		assertTrue(t, nesting(b) <= 65)

		// Brackets in strings are not nesting
		assertProperty(t, c, `"\"`+strings.Repeat("[", 20000)+`"`, `"`+strings.Repeat("[", 20000))
	})
}

func TestJSON_CallerMarshalersNested(t *testing.T) {
	t.Parallel()

	nested := &TracedError{Err: stderrors.New("y"), Properties: map[string]any{"b": true}}
	tracedErr := &TracedError{Err: stderrors.New("x"), Properties: map[string]any{"b": true, "n": nested}}
	yes := jsonv2.MarshalFunc(func(b bool) ([]byte, error) { return []byte(`"yes"`), nil })
	b, err := jsonv2.Marshal(tracedErr, jsonv2.WithMarshalers(yes))
	assertNil(t, err)
	assertEqual(t, `{"b":"yes","error":"x","n":{"b":"yes","error":"y"}}`, string(b))

	// The caller's own way to write an error applies to nested ones too
	short := jsonv2.MarshalToFunc(func(enc *jsontext.Encoder, e *TracedError) error {
		if e == nested {
			return enc.WriteToken(jsontext.String("short"))
		}
		return stderrors.ErrUnsupported
	})
	b, err = jsonv2.Marshal(tracedErr, jsonv2.WithMarshalers(short))
	assertNil(t, err)
	assertEqual(t, `{"b":true,"error":"x","n":"short"}`, string(b))
}

type panickyRuntime struct{}

func (panickyRuntime) MarshalJSON() ([]byte, error) {
	var m map[string]int
	m["x"] = 1
	return nil, nil
}

func TestJSON_Details(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		// A panic with an error
		b, err := c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"p": panickyRuntime{}}})
		assertNil(t, err)
		assertEqual(t, `{"!BADVALUE_p":"errors.panickyRuntime: panic: assignment to entry in nil map","error":"x"}`, string(b))

		// A stack that is empty but not nil
		b, err = c.marshal(&TracedError{Err: stderrors.New("x"), Stack: []*StackFrame{}})
		assertNil(t, err)
		assertEqual(t, `{"error":"x","stack":[]}`, string(b))

		// A received property that has the prefixed name is kept
		var decoded TracedError
		assertNil(t, c.unmarshal([]byte(`{"error":"x","p":1e999,"!BADVALUE_p":"mine"}`), &decoded))
		assertEqual(t, map[string]any{"!BADVALUE_p": "mine"}, decoded.Properties)
	})

	var b strings.Builder
	assertNil(t, (*TracedError)(nil).MarshalJSONTo(jsontext.NewEncoder(&b)))
	assertEqual(t, "null", strings.TrimSpace(b.String()))
}

func TestJSON_CallerOptions(t *testing.T) {
	t.Parallel()

	// The marshalers of the caller apply to the properties, and those of numbers do not alter the status code
	b, err := jsonv2.Marshal(
		&TracedError{Err: stderrors.New("x"), StatusCode: 404, Properties: map[string]any{"b": true, "n": 5}},
		jsonv2.StringifyNumbers(true),
		jsonv2.WithMarshalers(jsonv2.MarshalFunc(func(b bool) ([]byte, error) { return []byte(`"yes"`), nil })),
	)
	assertNil(t, err)
	assertEqual(t, `{"b":"yes","error":"x","n":"5","statusCode":404}`, string(b))

	b, err = jsonv2.Marshal(
		&TracedError{
			Err: stderrors.New("x"), FaultCode: "f", Trace: "t", Stack: []*StackFrame{{Function: "fn", File: "f.go", Line: 1}},
			Properties: map[string]any{"s": "v"},
		},
		jsonv2.WithMarshalers(jsonv2.MarshalFunc(func(s string) ([]byte, error) { return []byte(`"redacted"`), nil })),
	)
	assertNil(t, err)
	assertEqual(t, `{"error":"x","faultCode":"f","s":"redacted","stack":[{"func":"fn","file":"f.go","line":1}],"trace":"t"}`, string(b))
}

func TestJSON_MarshalJSON(t *testing.T) {
	t.Parallel()

	// The method writes what a caller on v1 does
	tracedErr := &TracedError{Err: stderrors.New("<x>"), StatusCode: 404, Properties: map[string]any{"list": []string(nil), "d": time.Second}}
	b, err := tracedErr.MarshalJSON()
	assertNil(t, err)
	assertEqual(t, `{"d":1000000000,"error":"\u003cx\u003e","list":null,"statusCode":404}`, string(b))
	fromCaller, err := jsonv1.Marshal(tracedErr)
	assertNil(t, err)
	assertEqual(t, string(fromCaller), string(b))

	b, err = (*TracedError)(nil).MarshalJSON()
	assertNil(t, err)
	assertEqual(t, `null`, string(b))
}

func TestJSON_Numbers(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		b, err := c.marshal(New("x", "id", int64(856049323422744577)))
		assertNil(t, err)
		assertContains(t, string(b), `"id":856049323422744577`)
		var decoded TracedError
		assertNil(t, c.unmarshal(b, &decoded))
		assertEqual(t, float64(856049323422744577), decoded.Properties["id"])
	})
}

func TestJSON_BadMembers(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		// A bad field costs only itself
		var decoded TracedError
		assertNil(t, c.unmarshal([]byte(`{"error":"x","statusCode":"404","faultCode":1,"trace":[],"stack":{},"p":"v"}`), &decoded))
		assertEqual(t, "x", decoded.Error())
		assertEqual(t, 0, decoded.StatusCode)
		assertEqual(t, "", decoded.FaultCode)
		assertEqual(t, "", decoded.Trace)
		assertEqual(t, 0, len(decoded.Stack))
		assertEqual(t, map[string]any{"p": "v"}, decoded.Properties)

		// A bad message is replaced by its JSON type
		for data, message := range map[string]string{
			`{"code":1}`: "[object]", `["x"]`: "[array]", `5`: "[number]", `true`: "[boolean]", `false`: "[boolean]",
		} {
			assertNil(t, c.unmarshal([]byte(`{"error":`+data+`,"statusCode":404,"p":"v"}`), &decoded))
			assertEqual(t, message, decoded.Error())
			assertEqual(t, 404, decoded.StatusCode)
			assertEqual(t, map[string]any{"p": "v"}, decoded.Properties)
		}

		// A bad property is replaced by the reason
		assertNil(t, c.unmarshal([]byte(`{"error":"x","p":1e999,"q":1}`), &decoded))
		assertEqual(t, map[string]any{"!BADVALUE_p": "float64: value out of range", "q": 1.0}, decoded.Properties)
	})
}

func TestJSON_NotAnError(t *testing.T) {
	t.Parallel()

	for _, data := range []string{`"plain"`, `[1]`, `5`} {
		forEachCaller(t, func(t *testing.T, c jsonCaller) {
			decoded := TracedError{Err: stderrors.New("stale"), StatusCode: 404}
			assertTrue(t, c.unmarshal([]byte(data), &decoded) != nil)
			assertContains(t, decoded.Error(), "json: ")
			assertTrue(t, !strings.Contains(decoded.Error(), "jsontext")) // The internals are not spelled out
			assertEqual(t, 0, decoded.StatusCode)
			assertTrue(t, decoded.Properties != nil)
		})
	}
	for _, data := range []string{``, `plain`, `{"error":"x"`, `{} {}`} {
		var decoded TracedError
		err := decoded.UnmarshalJSON([]byte(data))
		assertTrue(t, err != nil)
		assertEqual(t, err.Error(), decoded.Error())
		assertTrue(t, decoded.Properties != nil)
	}
}

func TestJSON_ErrorContainsItselfDeeper(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		// The cycle does not include the outermost error
		child := &TracedError{Err: stderrors.New("child"), Properties: map[string]any{}}
		child.Properties["self"] = child
		root := &TracedError{Err: stderrors.New("root"), Properties: map[string]any{"child": child}}
		b, err := c.marshal(root)
		assertNil(t, err)
		assertEqual(t, `{"child":{"!BADVALUE_self":"*errors.TracedError: traced error contains itself","error":"child"},"error":"root"}`, string(b))

		// Nor the one below it
		root = &TracedError{Err: stderrors.New("top"), Properties: map[string]any{"list": []any{root}}}
		b, err = c.marshal(root)
		assertNil(t, err)
		assertEqual(t, `{"error":"top","list":[{"child":{"!BADVALUE_self":"*errors.TracedError: traced error contains itself","error":"child"},"error":"root"}]}`, string(b))
	})
}

func TestJSON_RawStrings(t *testing.T) {
	t.Parallel()

	callers := append([]jsonCaller{{
		"v2 preserving raw strings",
		func(v any) ([]byte, error) { return jsonv2.Marshal(v, jsontext.PreserveRawStrings(true)) },
		func(data []byte, v any) error { return jsonv2.Unmarshal(data, v) },
	}}, jsonCallers...)
	for _, c := range callers {
		for raw, expected := range map[string]string{
			"\"a\xffb\"":              "a\uFFFDb",
			`"a\ud800b"`:              "a\uFFFDb",
			"{\"k\\u0041\":\"\xff\"}": "",
		} {
			b, err := c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"p": jsonv1.RawMessage(raw)}})
			assertNil(t, err)
			assertTrue(t, jsontext.Value(b).IsValid())
			var decoded TracedError
			assertNil(t, jsonv2.Unmarshal(b, &decoded))
			assertEqual(t, 1, len(decoded.Properties))
			if expected != "" {
				assertEqual(t, expected, decoded.Properties["p"])
			} else {
				assertEqual(t, map[string]any{"kA": "\uFFFD"}, decoded.Properties["p"])
			}
		}

		// Names within the raw value that become the same
		b, err := c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{
			"p": jsonv1.RawMessage("{\"a\xff\":1,\"a\xfe\":2}"),
		}})
		assertNil(t, err)
		assertTrue(t, jsontext.Value(b).IsValid(jsontext.AllowDuplicateNames(c.name == "v1")))
	}

	// Raw strings that are valid keep their form for a caller that preserves them
	b, err := jsonv1.Marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"p": jsonv1.RawMessage(`"\u0041<"`)}})
	assertNil(t, err)
	assertEqual(t, `{"error":"x","p":"\u0041\u003c"}`, string(b))
}

type panickyAsError struct{}

func (panickyAsError) Error() string { return "own failure" }
func (panickyAsError) As(any) bool   { panic("as") }

type failingWithPanickyAs struct{}

func (failingWithPanickyAs) MarshalJSON() ([]byte, error) { return nil, panickyAsError{} }

type failingSilently struct{}

func (failingSilently) MarshalJSON() ([]byte, error) { return nil, stderrors.New("") }

func TestJSON_PanickyReason(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		b, err := c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"p": failingWithPanickyAs{}, "q": 1}})
		assertNil(t, err)
		assertContains(t, string(b), `{"!BADVALUE_p":"errors.failingWithPanickyAs: `)
		assertContains(t, string(b), `,"error":"x","q":1}`)

		// A reason without text
		b, err = c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"p": failingSilently{}}})
		assertNil(t, err)
		assertContains(t, string(b), `{"!BADVALUE_p":"errors.failingSilently: `)
	})
}

func TestJSON_Severity(t *testing.T) {
	t.Parallel()
	forEachCaller(t, func(t *testing.T, c jsonCaller) {
		tracedErr := Convert(New("x", "!WARN", "severity", "p"))
		tracedErr.Stack = nil
		b, err := c.marshal(tracedErr)
		assertNil(t, err)
		assertEqual(t, `{"!BADKEY_severity":"p","error":"x","severity":"WARN","statusCode":500}`, string(b))
		var decoded TracedError
		assertNil(t, c.unmarshal(b, &decoded))
		assertEqual(t, "WARN", decoded.Severity)
		assertEqual(t, map[string]any{"!BADKEY_severity": "p"}, decoded.Properties)

		// The name is reserved even if there is no severity
		b, err = c.marshal(&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"severity": "p"}})
		assertNil(t, err)
		assertEqual(t, `{"!BADKEY_severity":"p","error":"x"}`, string(b))

		// An unknown severity is left out
		b, err = c.marshal(&TracedError{Err: stderrors.New("x"), Severity: "FATAL"})
		assertNil(t, err)
		assertEqual(t, `{"error":"x"}`, string(b))
		for _, severity := range []string{`"FATAL"`, `"warn"`, `4`, `null`} {
			assertNil(t, c.unmarshal([]byte(`{"error":"x","severity":`+severity+`}`), &decoded))
			assertEqual(t, "x", decoded.Error())
			assertEqual(t, "", decoded.Severity)
			assertEqual(t, 0, len(decoded.Properties))
		}
	})
}

func TestJSON_SchemaMatchesCodec(t *testing.T) {
	t.Parallel()

	// The fields of StreamedError are those that are written, read and reserved
	b, err := jsonv2.Marshal(&TracedError{
		Err: stderrors.New("x"), StatusCode: 404, FaultCode: "f", Severity: "WARN", Trace: "t", Stack: []*StackFrame{{Function: "f"}},
	})
	assertNil(t, err)
	var written map[string]any
	assertNil(t, jsonv2.Unmarshal(b, &written))
	schema := reflect.TypeFor[StreamedError]()
	assertEqual(t, schema.NumField(), len(written))
	for i := range schema.NumField() {
		name, _, _ := strings.Cut(schema.Field(i).Tag.Get("json"), ",")
		_, ok := written[name]
		assertTrue(t, ok)
		assertTrue(t, isReserved(name))
	}
	var decoded TracedError
	assertNil(t, jsonv2.Unmarshal(b, &decoded))
	assertEqual(t, 0, len(decoded.Properties))
}
