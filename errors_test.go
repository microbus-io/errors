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
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestErrors_TraceAfterNew(t *testing.T) {
	t.Parallel()

	err := New("error occurred", 409, "key", "value")
	err = Trace(err)
	tracedErr := Convert(err)
	assertEqual(t, "error occurred", tracedErr.Error())
	assertEqual(t, 409, tracedErr.StatusCode)
	assertEqual(t, "value", tracedErr.Properties["key"])
}

func TestErrors_New(t *testing.T) {
	t.Parallel()

	// Fixed error message
	err := New("fixed string")
	tracedErr := Convert(err)
	assertError(t, err)
	assertEqual(t, "fixed string", err.Error())
	assertEqual(t, 500, tracedErr.StatusCode)
	assertEqual(t, 0, len(tracedErr.Properties))
	assertEqual(t, 1, len(tracedErr.Stack))
	assertContains(t, tracedErr.Stack[0].Function, "TestErrors_New")

	// Formatted error message
	err = New("format string %s %d", "XYZ", 123)
	tracedErr = Convert(err)
	assertError(t, err)
	assertEqual(t, "format string XYZ 123", err.Error())
	assertEqual(t, 500, tracedErr.StatusCode)
	assertEqual(t, 0, len(tracedErr.Properties))
	assertEqual(t, 1, len(tracedErr.Stack))
	assertContains(t, tracedErr.Stack[0].Function, "TestErrors_New")

	// Formatted error message with arbitrary properties
	err = New("format string %s %d", "XYZ", 123,
		"strKey", "ABC",
		"intKey", 888,
	)
	tracedErr = Convert(err)
	assertError(t, err)
	assertEqual(t, "format string XYZ 123", err.Error())
	assertEqual(t, 500, tracedErr.StatusCode)
	assertEqual(t, 2, len(tracedErr.Properties))
	assertEqual(t, "ABC", tracedErr.Properties["strKey"])
	assertEqual(t, 888, tracedErr.Properties["intKey"])
	assertEqual(t, 1, len(tracedErr.Stack))
	assertContains(t, tracedErr.Stack[0].Function, "TestErrors_New")

	// Fixed error message with status code
	err = New("bad input", 400)
	assertError(t, err)
	assertEqual(t, "bad input", err.Error())
	assertEqual(t, 400, err.(*TracedError).StatusCode)
	assertEqual(t, 400, StatusCode(err))
	assertEqual(t, 1, len(err.(*TracedError).Stack))
	assertContains(t, err.(*TracedError).Stack[0].Function, "TestErrors_New")

	// Formatted error message with wrapped error and status code
	badDateStr := "2025-06-07T25:06:07Z"
	_, originalErr := time.Parse(time.RFC3339, badDateStr)
	err = New("failed to parse '%s': %w", badDateStr, originalErr, 400)
	tracedErr = Convert(err)
	assertError(t, err)
	assertEqual(t, "failed to parse '"+badDateStr+"': "+originalErr.Error(), err.Error())
	assertEqual(t, 400, tracedErr.StatusCode)
	assertEqual(t, 0, len(tracedErr.Properties))
	assertEqual(t, 1, len(tracedErr.Stack))
	assertContains(t, tracedErr.Stack[0].Function, "TestErrors_New")

	// Blank error message with wrapped error and status code
	err = New("", originalErr, 400)
	tracedErr = Convert(err)
	assertError(t, err)
	assertEqual(t, originalErr.Error(), err.Error())
	assertEqual(t, 400, tracedErr.StatusCode)

	// Blank error message with status code and wrapped error
	err = New("", 400, originalErr)
	tracedErr = Convert(err)
	assertError(t, err)
	assertEqual(t, "bad request", err.Error())
	assertEqual(t, 400, tracedErr.StatusCode)

	// Blank error message with wrapped error
	err = New("", originalErr)
	assertError(t, err)
	assertEqual(t, originalErr.Error(), err.Error())

	// Traditional wrapping of error using %w
	err = New("failed to parse date: %w", originalErr)
	assertError(t, err)
	assertEqual(t, "failed to parse date: "+originalErr.Error(), err.Error())

	// Blank error message
	err = New("")
	assertError(t, err)
	assertEqual(t, "", err.Error())

	// Last status codes wins
	err = New("message", 5, 6, 7)
	assertError(t, err)
	tracedErr = Convert(err)
	assertEqual(t, 7, tracedErr.StatusCode)

	// Unnamed property
	err = New("message", false, "dur", time.Second)
	assertError(t, err)
	tracedErr = Convert(err)
	assertEqual(t, 2, len(tracedErr.Properties))
	assertEqual(t, false, tracedErr.Properties["!BADKEY"])

	// Not enough args for pattern
	err = New("pattern %s %d", "XYZ")
	assertError(t, err)
	assertContains(t, err.Error(), "pattern XYZ")

	// Double percent sign
	err = New("pattern %s 100%%d", "XYZ", 400)
	assertError(t, err)
	assertEqual(t, "pattern XYZ 100%d", err.Error())
	tracedErr = Convert(err)
	assertEqual(t, 400, tracedErr.StatusCode)
}

func TestErrors_Trace(t *testing.T) {
	t.Parallel()

	stdErr := stderrors.New("standard error")
	assertError(t, stdErr)

	err := Trace(stdErr, http.StatusForbidden, "0123456789abcdef0123456789abcdef", "foo", "bar")
	assertError(t, err)
	assertEqual(t, 1, len(err.(*TracedError).Stack))
	assertContains(t, err.(*TracedError).Stack[0].Function, "TestErrors_Trace")
	assertEqual(t, http.StatusForbidden, err.(*TracedError).StatusCode)
	assertEqual(t, "0123456789abcdef0123456789abcdef", err.(*TracedError).Trace)
	assertEqual(t, "bar", err.(*TracedError).Properties["foo"])

	err = Trace(err, http.StatusNotImplemented, "moo", "baz")
	assertEqual(t, 2, len(err.(*TracedError).Stack))
	assertNotEqual(t, "", err.(*TracedError).String())
	assertEqual(t, http.StatusNotImplemented, err.(*TracedError).StatusCode)
	assertEqual(t, "0123456789abcdef0123456789abcdef", err.(*TracedError).Trace)
	assertEqual(t, "bar", err.(*TracedError).Properties["foo"])
	assertEqual(t, "baz", err.(*TracedError).Properties["moo"])

	err = Trace(err)
	assertEqual(t, 3, len(err.(*TracedError).Stack))
	assertNotEqual(t, "", err.(*TracedError).String())
	assertEqual(t, http.StatusNotImplemented, err.(*TracedError).StatusCode)
	assertEqual(t, "0123456789abcdef0123456789abcdef", err.(*TracedError).Trace)
	assertEqual(t, "bar", err.(*TracedError).Properties["foo"])
	assertEqual(t, "baz", err.(*TracedError).Properties["moo"])

	stdErr = Trace(nil)
	assertNil(t, stdErr)
	assertNil(t, stdErr)
}

func TestErrors_TraceNested(t *testing.T) {
	t.Parallel()

	inner := New("connection refused", http.StatusForbidden, "0123456789abcdef0123456789abcdef", "host", "10.0.0.1")
	wrapped := &url.Error{Op: "Get", URL: "http://10.0.0.1", Err: &net.OpError{Op: "dial", Net: "tcp", Err: inner}}

	// Converting the wrapper inherits the inner error's data and keeps the wrapper's message
	converted := Convert(wrapped)
	assertEqual(t, wrapped.Error(), converted.Error())
	assertEqual(t, http.StatusForbidden, converted.StatusCode)
	assertEqual(t, http.StatusForbidden, StatusCode(wrapped))
	assertEqual(t, "0123456789abcdef0123456789abcdef", converted.Trace)
	assertEqual(t, "10.0.0.1", converted.Properties["host"])
	assertEqual(t, inner.(*TracedError).Stack, converted.Stack)
	assertTrue(t, Is(converted, inner))

	// Tracing the wrapper extends the inner error's stack with the current location
	err := Trace(wrapped)
	tracedErr := Convert(err)
	assertEqual(t, wrapped.Error(), tracedErr.Error())
	assertEqual(t, http.StatusForbidden, tracedErr.StatusCode)
	assertEqual(t, "0123456789abcdef0123456789abcdef", tracedErr.Trace)
	assertEqual(t, "10.0.0.1", tracedErr.Properties["host"])
	assertEqual(t, 2, len(tracedErr.Stack))
	assertEqual(t, inner.(*TracedError).Stack[0], tracedErr.Stack[0])
	assertContains(t, tracedErr.Stack[1].Function, "TestErrors_TraceNested")
	assertEqual(t, 1, len(inner.(*TracedError).Stack))
	assertTrue(t, Is(err, inner))

	// A status code given to Trace overrides the inherited one
	assertEqual(t, http.StatusNotFound, StatusCode(Trace(wrapped, http.StatusNotFound)))

	// Wrapping with fmt.Errorf keeps the status code too
	assertEqual(t, http.StatusForbidden, StatusCode(fmt.Errorf("fetching: %w", inner)))
}

func TestErrors_TraceDoesNotShareStacks(t *testing.T) {
	t.Parallel()

	err := New("base")
	err = Trace(err)
	err = Trace(err) // The stack now has spare capacity
	a := Trace(err)
	b := Trace(err)
	stackA := Convert(a).Stack
	stackB := Convert(b).Stack
	assertEqual(t, 4, len(stackA))
	assertEqual(t, 4, len(stackB))
	assertNotEqual(t, stackA[3].Line, stackB[3].Line)
	assertEqual(t, 3, len(Convert(err).Stack))
}

func TestErrors_Convert(t *testing.T) {
	t.Parallel()

	stdErr := stderrors.New("other standard error")
	assertError(t, stdErr)

	err := Convert(stdErr)
	assertError(t, err)
	assertEqual(t, 0, len(err.Stack))

	stdErr = Trace(err)
	err = Convert(stdErr)
	assertError(t, err)
	assertEqual(t, 1, len(err.Stack))

	err = Convert(nil)
	assertNil(t, err)
}

func TestErrors_JSON(t *testing.T) {
	t.Parallel()

	err := New("error!")

	b, jsonErr := err.(*TracedError).MarshalJSON()
	assertNil(t, jsonErr)

	var unmarshal TracedError
	jsonErr = unmarshal.UnmarshalJSON(b)
	assertNil(t, jsonErr)

	assertEqual(t, err.Error(), unmarshal.Error())
	assertEqual(t, err.(*TracedError).String(), unmarshal.String())
}

func TestErrors_Format(t *testing.T) {
	t.Parallel()

	err := New("my error")

	s := fmt.Sprintf("%s", err)
	assertEqual(t, "my error", s)

	v := fmt.Sprintf("%v", err)
	assertEqual(t, "my error", v)

	vPlus := fmt.Sprintf("%+v", err)
	assertEqual(t, err.(*TracedError).String(), vPlus)
	assertContains(t, vPlus, "errors.TestErrors_Format")
	assertContains(t, vPlus, "errors/errors_test.go:")

	vSharp := fmt.Sprintf("%#v", err)
	assertEqual(t, err.(*TracedError).String(), vSharp)
	assertContains(t, vSharp, "errors.TestErrors_Format")
	assertContains(t, vSharp, "errors/errors_test.go:")
}

func TestErrors_Is(t *testing.T) {
	t.Parallel()

	err := Trace(os.ErrNotExist)
	assertTrue(t, Is(err, os.ErrNotExist))
}

func TestErrors_Join(t *testing.T) {
	t.Parallel()

	e1 := stderrors.New("E1")
	e2 := New("E2", 400)
	e3 := New("E3")
	e3 = Trace(e3)
	e4a := stderrors.New("E4a")
	e4b := stderrors.New("E4b")
	e4 := Join(e4a, e4b)
	j := Join(e1, e2, nil, e3, e4)
	assertTrue(t, Is(j, e1))
	assertTrue(t, Is(j, e2))
	assertTrue(t, Is(j, e3))
	assertTrue(t, Is(j, e4))
	assertTrue(t, Is(j, e4a))
	assertTrue(t, Is(j, e4b))
	jj, ok := j.(*TracedError)
	assertTrue(t, ok)
	if ok {
		assertEqual(t, 1, len(jj.Stack))
		assertEqual(t, 500, jj.StatusCode)
	}

	assertNil(t, Join(nil, nil))

	// A single error is traced as if with Trace, without modifying it
	j1 := Join(e3, nil)
	assertTrue(t, Is(j1, e3))
	assertEqual(t, e3.Error(), j1.Error())
	assertEqual(t, 3, len(Convert(j1).Stack))
	assertEqual(t, 2, len(Convert(e3).Stack))
	assertEqual(t, 400, StatusCode(Join(nil, e2)))
}

func TestErrors_MultiUnwrapNotInherited(t *testing.T) {
	t.Parallel()

	a := New("a", http.StatusNotFound, "0123456789abcdef0123456789abcdef", "k", "a")
	b := New("b", http.StatusServiceUnavailable)

	// No single TracedError speaks for an error that branches into several, so nothing is inherited
	for _, err := range []error{stderrors.Join(a, b), fmt.Errorf("%w; %w", a, b)} {
		assertEqual(t, 500, StatusCode(err))
		converted := Convert(err)
		assertEqual(t, "", converted.Trace)
		assertEqual(t, 0, len(converted.Properties))
		assertEqual(t, 0, len(converted.Stack))
		traced := Convert(Trace(err))
		assertEqual(t, 500, traced.StatusCode)
		assertEqual(t, 1, len(traced.Stack))
		assertEqual(t, 500, StatusCode(New("", err)))
		assertTrue(t, Is(err, a))
		assertTrue(t, Is(err, b))
	}

	// A single-error wrapper around a branching error is not looked into either
	assertEqual(t, 500, StatusCode(fmt.Errorf("wrapped: %w", stderrors.Join(a, b))))
}

func TestErrors_TypedNilInChain(t *testing.T) {
	t.Parallel()

	var nilTracedErr *TracedError
	w := fmt.Errorf("w: %w", error(nilTracedErr))
	assertEqual(t, 500, StatusCode(w))
	assertEqual(t, 0, len(Convert(w).Stack))
	traced := Convert(Trace(w))
	assertEqual(t, 500, traced.StatusCode)
	assertEqual(t, 1, len(traced.Stack))
	assertEqual(t, 500, StatusCode(New("failed", w)))
	assertEqual(t, 500, StatusCode(New("failed: %w", w)))
	assertTrue(t, !Is(Trace(w), os.ErrNotExist))
}

func TestErrors_TypedNil(t *testing.T) {
	t.Parallel()

	var nilTracedErr *TracedError
	var err error = nilTracedErr

	converted := Convert(err)
	assertEqual(t, 500, converted.StatusCode)
	assertEqual(t, "<nil>", converted.Error())
	assertEqual(t, 0, len(converted.Stack))
	assertContains(t, fmt.Sprintf("%+v", converted), "<nil>")
	assertEqual(t, 500, StatusCode(err))

	traced := Trace(err)
	assertEqual(t, "<nil>", traced.Error())
	assertEqual(t, 1, len(Convert(traced).Stack))
	assertNil(t, Unwrap(traced)) // The nil pointer is not exposed to Is and As
	assertTrue(t, !Is(traced, os.ErrNotExist))

	assertEqual(t, "<nil>", Join(err, nil).Error())
	assertEqual(t, "failed", New("failed", err).Error())
	assertEqual(t, "failed: <nil>", New("failed: %w", err).Error())
	assertTrue(t, !Is(New("failed", err), os.ErrNotExist)) // The nil pointer is not exposed to Is and As
	caught := CatchPanic(func() error {
		panic(err)
	})
	assertEqual(t, "<nil>", caught.Error())
	assertEqual(t, 500, StatusCode(caught))
}

func TestErrors_NilPointerCause(t *testing.T) {
	t.Parallel()

	var nilURLErr *url.Error
	var err error = nilURLErr

	caught := CatchPanic(func() error {
		panic(err)
	})
	assertEqual(t, "<nil>", caught.Error())
	assertEqual(t, 500, StatusCode(caught))
	assertTrue(t, !Is(caught, os.ErrNotExist))
	var urlErr *url.Error
	assertTrue(t, !As(caught, &urlErr))
	_, jsonErr := json.Marshal(caught)
	assertNil(t, jsonErr)

	assertEqual(t, 500, StatusCode(err))
	assertEqual(t, "<nil>", Convert(err).Error())
	assertEqual(t, "<nil>", Trace(err).Error())
	other := stderrors.New("other")
	assertEqual(t, "<nil>", Trace(err, other).Error())
	assertTrue(t, Is(Trace(err, other), other))
	assertTrue(t, !Is(Trace(err, other), os.ErrNotExist))
	assertEqual(t, "failed", New("failed", err).Error())
	assertEqual(t, "failed: <nil>", New("failed: %w", err).Error())
	assertTrue(t, !Is(New("failed", err), os.ErrNotExist)) // The nil pointer is not exposed to Is and As
	assertEqual(t, 500, StatusCode(fmt.Errorf("wrapped: %w", err)))
}

func TestErrors_SingleErrorJoin(t *testing.T) {
	t.Parallel()

	a := New("a", http.StatusNotFound, "k", "v")
	for _, err := range []error{stderrors.Join(a, nil), stderrors.Join(nil, a), fmt.Errorf("%w %w", a, nil)} {
		assertEqual(t, http.StatusNotFound, StatusCode(err))
		assertEqual(t, "v", Convert(err).Properties["k"])
		assertEqual(t, http.StatusNotFound, StatusCode(Trace(err)))
	}
}

func TestErrors_FormatVerbs(t *testing.T) {
	t.Parallel()

	stdErr := stderrors.New("boom")
	tracedErr := Trace(stdErr)

	// A traced error formats its message like a standard error does
	for _, f := range []string{"%v", "%s", "%q", "%x", "%X", "%10s", "%-10s|", "%.2s", "%+q", "%#q"} {
		assertEqual(t, fmt.Sprintf(f, stdErr), fmt.Sprintf(f, tracedErr))
	}

	// New lets these verbs format an error operand instead of treating them as literal text
	assertEqual(t, "type *errors.errorString", New("type %T", stdErr).Error())
	assertEqual(t, "hex 626f6f6d", New("hex %x", stdErr).Error())
	assertEqual(t, `quoted "boom"`, New("quoted %q", tracedErr).Error())
	assertEqual(t, "type *errors.TracedError", New("type %T", tracedErr).Error())

	// A directive that becomes literal text gives back the args it took, such as a * width
	err := New("size %*d", http.StatusNotFound, stdErr)
	assertEqual(t, "size %*d", err.Error())
	assertEqual(t, http.StatusNotFound, StatusCode(err))
	assertTrue(t, Is(err, stdErr))
}

func TestErrors_UnnamedCauseUnwraps(t *testing.T) {
	t.Parallel()

	cause := stderrors.New("cause")
	err := New("failed", cause)
	assertEqual(t, "failed", err.Error())
	assertEqual(t, cause, Unwrap(Unwrap(err)))

	err = New("", http.StatusBadRequest, cause)
	assertEqual(t, "bad request", err.Error())
	assertEqual(t, cause, Unwrap(Unwrap(err)))

	// With more than one cause, each remains reachable through Is
	other := stderrors.New("other")
	err = New("failed", cause, other)
	assertEqual(t, "failed", err.Error())
	assertTrue(t, Is(err, cause))
	assertTrue(t, Is(err, other))
}

func TestErrors_StackFramesNotShared(t *testing.T) {
	t.Parallel()

	original := New("original")
	originalFile := original.(*TracedError).Stack[0].File
	for _, derived := range []*TracedError{Convert(Trace(original)), Convert(fmt.Errorf("wrapped: %w", original))} {
		derived.Stack[0].File = "redacted"
		assertEqual(t, originalFile, original.(*TracedError).Stack[0].File)
	}
}

func TestErrors_NullStackFrame(t *testing.T) {
	t.Parallel()

	var tracedErr TracedError
	assertNil(t, json.Unmarshal([]byte(`{"error":"x","stack":[null,{"func":"f","file":"f.go","line":1},null]}`), &tracedErr))
	assertEqual(t, 1, len(tracedErr.Stack))
	assertContains(t, tracedErr.String(), "f.go:1")

	// A null frame in a stack built some other way is skipped when rendering
	tracedErr.Stack = append(tracedErr.Stack, nil)
	assertContains(t, tracedErr.String(), "f.go:1")
}

type valueError struct{ msg string }

func (e valueError) Error() string { return e.msg }

func TestErrors_NilPointerInChain(t *testing.T) {
	t.Parallel()

	var nilURLErr *url.Error
	var nilPathErr *os.PathError
	other := valueError{"other"}
	for _, nilErr := range []error{nilURLErr, nilPathErr} {
		// The nil pointer is left out of the chain, so the other error is found
		for _, tc := range []struct {
			err     error
			message string
		}{
			{New("x: %w %w", nilErr, other), "x: <nil> other"},
			{New("x: %w", nilErr, other), "x: <nil>"},
			{New("x", nilErr, other), "x"},
			{Trace(nilErr, other), "<nil>"},
			{Join(nilErr, nil, other), "<nil>\nother"},
		} {
			assertEqual(t, tc.message, tc.err.Error())
			assertTrue(t, stderrors.Is(tc.err, other))
			assertTrue(t, !stderrors.Is(tc.err, os.ErrNotExist))
			var found valueError
			assertTrue(t, As(tc.err, &found))
		}
		assertEqual(t, "x: <nil>", New("x: %w", nilErr).Error())
		assertEqual(t, "<nil>\n<nil>", Join(nilErr, nilErr).Error())

		// The chain was made elsewhere
		for _, err := range []error{nilErr, fmt.Errorf("x: %w", nilErr), New("y: %w", fmt.Errorf("x: %w", nilErr))} {
			assertTrue(t, !Is(err, os.ErrNotExist))
			var found valueError
			assertTrue(t, !As(err, &found))
		}
	}

	// Misuse still panics
	defer func() {
		assertTrue(t, recover() != nil)
	}()
	As(other, nil)
}

type goStringerError struct{}

func (*goStringerError) Error() string    { return "cause" }
func (*goStringerError) GoString() string { return "cause" }

func TestErrors_WrapperNotFoundByInterface(t *testing.T) {
	t.Parallel()

	// The errors that hide a cause do not stand in for it when looking for an interface that fmt recognizes
	for _, err := range []error{New("x", &goStringerError{}), New("x", stderrors.New("other"), &goStringerError{})} {
		var found fmt.GoStringer
		assertTrue(t, As(err, &found))
		assertEqual(t, &goStringerError{}, found)
	}
}

type nilSafeError struct{}

func (e *nilSafeError) Error() string {
	if e == nil {
		return "nil but safe"
	}
	return "not nil"
}

func (e *nilSafeError) Format(s fmt.State, _ rune) { s.Write([]byte("formatted")) }

func TestErrors_JoinNilSafeError(t *testing.T) {
	t.Parallel()

	var nilErr *nilSafeError
	other := stderrors.New("other")
	err := Join(nilErr, other)
	assertEqual(t, "nil but safe\nother", err.Error())
	assertTrue(t, Is(err, other))
	var found *nilSafeError
	assertTrue(t, !As(err, &found))
}

func TestErrors_WrapOrder(t *testing.T) {
	t.Parallel()

	// As finds the errors in the order of the arguments
	var found valueError
	assertTrue(t, As(New("x: %w", valueError{"first"}, valueError{"second"}), &found))
	assertEqual(t, "first", found.msg)
	assertTrue(t, As(Trace(valueError{"first"}, valueError{"second"}), &found))
	assertEqual(t, "first", found.msg)
	assertTrue(t, As(New("x", valueError{"first"}, valueError{"second"}), &found))
	assertEqual(t, "first", found.msg)
}

func TestErrors_EmptyMessage(t *testing.T) {
	t.Parallel()

	assertEqual(t, "", New("").Error())
	assertEqual(t, "", New("", "k", "v").Error())
	assertEqual(t, 500, StatusCode(New("")))
	assertEqual(t, "", New("", 499).Error()) // Fabric tells by this that the status code has no text
	assertEqual(t, "", New("", 499, stderrors.New("cause")).Error())
	assertEqual(t, "", Trace(stderrors.New("")).Error())
	assertEqual(t, "", Trace(stderrors.New(""), stderrors.New("other")).Error())
}

func TestErrors_UnnamedCauseHidden(t *testing.T) {
	t.Parallel()

	secret := New("password is hunter2", http.StatusNotFound, "[db_login]", "k", "v")
	other := stderrors.New("other secret")

	hidden := []error{
		New("login failed", secret),
		New("login failed", secret, other),
		New("login %s", "failed", secret),
	}
	for _, err := range hidden {
		assertEqual(t, "login failed", err.Error())
		assertTrue(t, !strings.Contains(fmt.Sprintf("%+v", err), "hunter2"))
		b, jsonErr := json.Marshal(err)
		assertNil(t, jsonErr)
		assertTrue(t, !strings.Contains(string(b), "hunter2"))

		// All but the message is inherited
		assertTrue(t, Is(err, secret))
		tracedErr := Convert(err)
		assertEqual(t, http.StatusNotFound, tracedErr.StatusCode)
		assertEqual(t, "db_login", tracedErr.FaultCode)
		assertEqual(t, "v", tracedErr.Properties["k"])
		assertEqual(t, 2, len(tracedErr.Stack))
	}

	// An unnamed error is hidden beside one that is included
	err := New("login failed: %w", other, secret)
	assertEqual(t, "login failed: other secret", err.Error())
	assertTrue(t, Is(err, secret))

	// A cause that is not a pointer is not revealed by %#v, nor by the errors that hold it
	value := valueError{"hunter2"}
	for _, err := range []error{New("f", value), New("f", value, value), New("f: %w", other, value)} {
		assertTrue(t, Is(err, value))
		panicked := CatchPanic(func() error { panic(err) })
		for _, e := range []error{err, Convert(err).Err, Join(err, other), Join(err, nil), panicked} {
			for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
				assertTrue(t, !strings.Contains(fmt.Sprintf(format, e), "hunter2"))
			}
		}
	}

	// Trace keeps the message of the first error
	err = Trace(secret, other)
	assertEqual(t, "password is hunter2", err.Error())
	assertTrue(t, Is(err, secret))
	assertTrue(t, Is(err, other))
}

func TestErrors_NewInheritsFromPatternWrap(t *testing.T) {
	t.Parallel()

	inner := New("x", http.StatusNotFound, "0123456789abcdef0123456789abcdef", "k", "v")
	err := New("fetch: %w", inner)
	tracedErr := Convert(err)
	assertEqual(t, "fetch: x", err.Error())
	assertEqual(t, http.StatusNotFound, tracedErr.StatusCode)
	assertEqual(t, "0123456789abcdef0123456789abcdef", tracedErr.Trace)
	assertEqual(t, "v", tracedErr.Properties["k"])
	assertEqual(t, 2, len(tracedErr.Stack))
	assertEqual(t, inner.(*TracedError).Stack[0], tracedErr.Stack[0])
	assertEqual(t, 1, len(inner.(*TracedError).Stack))
	assertTrue(t, Is(err, inner))
	assertEqual(t, StatusCode(fmt.Errorf("fetch: %w", inner)), StatusCode(err))

	// An explicit status code takes precedence
	assertEqual(t, http.StatusBadGateway, StatusCode(New("fetch: %w", inner, http.StatusBadGateway)))

	// %v prints the error without wrapping it, so nothing is inherited
	err = New("fetch: %v", inner)
	assertEqual(t, "fetch: x", err.Error())
	assertEqual(t, 500, StatusCode(err))
	assertTrue(t, !Is(err, inner))
}

func TestErrors_NewInheritsFromFirstError(t *testing.T) {
	t.Parallel()

	a := New("a", http.StatusNotFound, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "k", "a", "onlyA", 1)
	b := New("b", http.StatusServiceUnavailable, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "k", "b", "onlyB", 2)
	for _, err := range []error{New("x", a, b), New("x: %w", a, b), New("%w: %w", a, b)} {
		tracedErr := Convert(err)
		assertEqual(t, http.StatusNotFound, tracedErr.StatusCode)
		assertEqual(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", tracedErr.Trace)
		assertEqual(t, 2, len(tracedErr.Stack))
		assertEqual(t, a.(*TracedError).Stack[0], tracedErr.Stack[0])
		assertEqual(t, "a", tracedErr.Properties["k"])
		assertEqual(t, 1, tracedErr.Properties["onlyA"])
		assertEqual(t, 2, tracedErr.Properties["onlyB"])
	}

	// Explicit arguments take precedence regardless of their order
	tracedErr := Convert(New("x", "k", "explicit", http.StatusConflict, "cccccccccccccccccccccccccccccccc", a))
	assertEqual(t, http.StatusConflict, tracedErr.StatusCode)
	assertEqual(t, "cccccccccccccccccccccccccccccccc", tracedErr.Trace)
	assertEqual(t, "explicit", tracedErr.Properties["k"])
	assertEqual(t, 1, tracedErr.Properties["onlyA"])
}

func TestErrors_LiteralPercent(t *testing.T) {
	t.Parallel()

	inner := New("x", http.StatusNotFound)

	// A % sign that cannot format the error is literal text and the error is wrapped
	err := New("100% done", inner)
	assertEqual(t, "100% done", err.Error())
	assertTrue(t, Is(err, inner))
	assertEqual(t, http.StatusNotFound, StatusCode(err))

	err = New("%d%% done, 100% left", 5, inner)
	assertEqual(t, "5% done, 100% left", err.Error())
	assertTrue(t, Is(err, inner))

	// An escaped % sign is always literal text
	assertEqual(t, "100% sure", New("100%% sure", inner).Error())
	assertEqual(t, "100% done: x", New("100%% done: %w", inner).Error())

	// A trailing % sign is literal text
	assertEqual(t, "progress: 100%", New("progress: 100%").Error())
	assertEqual(t, "progress: 100%", New("progress: 100%", inner).Error())

	// Verbs that can print an error still consume it
	assertEqual(t, "failed: x", New("failed: %s", inner).Error())

	// Argument indexes, widths and precisions are parsed as fmt does
	err = New("%[2]s %[1]s", "a", "b", http.StatusBadRequest)
	assertEqual(t, "b a", err.Error())
	assertEqual(t, http.StatusBadRequest, StatusCode(err))
	err = New("[%*d] [%-5.2f]", 4, 7, 3.14159, http.StatusBadRequest)
	assertEqual(t, "[   7] [3.14 ]", err.Error())
	assertEqual(t, http.StatusBadRequest, StatusCode(err))
}

func TestErrors_SharedErrorNotModified(t *testing.T) {
	t.Parallel()

	sentinel := New("not found", http.StatusNotFound)
	stackLen := len(sentinel.(*TracedError).Stack)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			j := Join(sentinel, nil)
			assertTrue(t, Is(j, sentinel))
			assertEqual(t, http.StatusNotFound, StatusCode(j))
			assertEqual(t, stackLen+1, len(Convert(j).Stack))

			caught := CatchPanic(func() error {
				panic(sentinel)
			})
			assertTrue(t, Is(caught, sentinel))
			assertEqual(t, http.StatusNotFound, StatusCode(caught))
			assertTrue(t, len(Convert(caught).Stack) > stackLen)
		}()
	}
	wg.Wait()
	assertEqual(t, stackLen, len(sentinel.(*TracedError).Stack))

	// Converting an error with no status code does not write the default into it
	noStatus := &TracedError{Err: stderrors.New("no status")}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assertEqual(t, 500, StatusCode(noStatus))
			assertTrue(t, Is(Convert(noStatus), noStatus))
		}()
	}
	wg.Wait()
	assertEqual(t, 0, noStatus.StatusCode)
}

func TestErrors_String(t *testing.T) {
	t.Parallel()

	err := New("oops!", 400, "key", "value")
	err = Trace(err)
	s := err.(*TracedError).String()
	assertContains(t, s, "oops!")
	assertContains(t, s, "400")
	assertContains(t, s, "/errors/errors_test.go:")
	assertContains(t, s, "key")
	assertContains(t, s, "value")
	firstDash := strings.Index(s, "-")
	assertTrue(t, firstDash > 0)
	secondDash := strings.Index(s[firstDash+1:], "-")
	assertTrue(t, secondDash > 0)
}

func TestErrors_Unwrap(t *testing.T) {
	t.Parallel()

	stdErr := stderrors.New("oops")
	err := Trace(stdErr)
	assertEqual(t, stdErr, Unwrap(err))

	err = New("", stdErr)
	assertEqual(t, stdErr, Unwrap(err))

	err = New("failed: %w", stdErr)
	assertEqual(t, stdErr, Unwrap(Unwrap(err)))
	assertTrue(t, Is(err, stdErr))

	inlineErr := stderrors.New("inline")
	arg1Err := stderrors.New("arg1")
	arg2Err := stderrors.New("arg2")
	err = New("failed: %w", inlineErr, arg1Err, "id", 123, arg2Err)
	assertEqual(t, "failed: inline", err.Error())
	assertTrue(t, Is(err, inlineErr))
	assertTrue(t, Is(err, arg1Err))
	assertTrue(t, Is(err, arg2Err))
}

func TestErrors_CatchPanic(t *testing.T) {
	t.Parallel()

	// String
	err := CatchPanic(func() error {
		panic("message")
	})
	assertError(t, err)
	assertEqual(t, "message", err.Error())

	// Error
	err = CatchPanic(func() error {
		panic(New("panic"))
	})
	assertError(t, err)
	assertEqual(t, "panic", err.Error())

	// Number
	err = CatchPanic(func() error {
		panic(5)
	})
	assertError(t, err)
	assertEqual(t, "5", err.Error())

	// Division by zero
	err = CatchPanic(func() error {
		j := 1
		j--
		i := 5 / j
		i++
		return nil
	})
	assertError(t, err)
	assertEqual(t, "runtime error: integer divide by zero", err.Error())

	// Nil map
	err = CatchPanic(func() error {
		x := map[int]int{}
		if true {
			x = nil
		}
		x[5] = 6
		return nil
	})
	assertError(t, err)
	assertEqual(t, "assignment to entry in nil map", err.Error())

	// Standard error
	err = CatchPanic(func() error {
		return New("standard")
	})
	assertError(t, err)
	assertEqual(t, "standard", err.Error())
}

func TestErrors_AnonymousProperties(t *testing.T) {
	t.Parallel()

	// Errors
	base := stderrors.New("base")
	err := New("failed", base)
	assertEqual(t, "failed", err.Error())
	assertTrue(t, Is(err, base))

	// Status code
	err = New("failed", 409)
	assertEqual(t, 409, Convert(err).StatusCode)

	// Trace ID
	err = New("failed", "0123456789abcdef0123456789abcdef")
	assertEqual(t, "0123456789abcdef0123456789abcdef", Convert(err).Trace)
}

func TestErrors_FaultCode(t *testing.T) {
	t.Parallel()

	err := New("card declined", http.StatusPaymentRequired, "[card_declined]", "k", "v")
	tracedErr := Convert(err)
	assertEqual(t, "card declined", err.Error())
	assertEqual(t, http.StatusPaymentRequired, tracedErr.StatusCode)
	assertEqual(t, "card_declined", tracedErr.FaultCode)
	assertEqual(t, "card_declined", FaultCode(err))
	assertEqual(t, map[string]any{"k": "v"}, tracedErr.Properties)
	assertContains(t, tracedErr.String(), "faultCode=card_declined")

	// An empty pattern still takes its message from the status code
	err = New("", "[gone]", http.StatusNotFound)
	assertEqual(t, "not found", err.Error())
	assertEqual(t, "gone", FaultCode(err))

	// Trace sets a fault code too
	base := stderrors.New("base")
	err = Trace(base, "[x.y-Z_1]")
	assertEqual(t, "x.y-Z_1", FaultCode(err))
	assertTrue(t, Is(err, base))

	// Other strings are the names of properties
	for _, k := range []string{"[]", "[a b]", "[a", "a]", "[[a]]", "[a/b]", "[a:b]"} {
		tracedErr = Convert(New("x", k, "v"))
		assertEqual(t, "", tracedErr.FaultCode)
		assertEqual(t, "v", tracedErr.Properties[k])
	}

	// A bracketed string in the position of a value is the value of a property
	tracedErr = Convert(New("x", "k", "[v]"))
	assertEqual(t, "", tracedErr.FaultCode)
	assertEqual(t, "[v]", tracedErr.Properties["k"])

	// No fault code
	assertEqual(t, "", FaultCode(New("x")))
	assertEqual(t, "", FaultCode(stderrors.New("x")))
	assertEqual(t, "", FaultCode(nil))
}

func TestErrors_FaultCodeInheritance(t *testing.T) {
	t.Parallel()

	inner := Convert(New("x", http.StatusNotFound, "[ack_timeout]"))

	// Wrapping inherits the fault code
	wrapped := []error{
		Trace(inner),
		Trace(inner, http.StatusServiceUnavailable),
		New("outer", inner),
		New("outer: %w", inner),
		fmt.Errorf("outer: %w", inner),
		Join(nil, inner),
		CatchPanic(func() error { panic(inner) }),
	}
	for _, err := range wrapped {
		assertEqual(t, "ack_timeout", FaultCode(err))
	}

	// An explicit fault code takes precedence
	err := New("outer", inner, "[payment_failed]")
	assertEqual(t, "payment_failed", FaultCode(err))
	err = Trace(inner, "[ack_timeout]")
	assertEqual(t, "ack_timeout", FaultCode(err))

	// An error without a fault code has none to pass on
	noCode := Convert(New("y"))
	err = New("outer", noCode)
	assertEqual(t, "", FaultCode(err))
	err = New("outer", noCode, "[payment_failed]")
	assertEqual(t, "payment_failed", FaultCode(err))

	// Only the first TracedError is inherited from
	err = New("outer", noCode, inner)
	assertEqual(t, "", FaultCode(err))

	// Joining several errors discards their fault codes
	err = Join(inner, noCode)
	assertEqual(t, "", FaultCode(err))

	// The original is not modified
	assertEqual(t, "ack_timeout", inner.FaultCode)
}

func TestErrors_FaultCodeJSON(t *testing.T) {
	t.Parallel()

	tracedErr := Convert(New("x", http.StatusNotFound, "[ack_timeout]", "k", "v"))
	b, err := json.Marshal(tracedErr)
	assertNil(t, err)
	var m map[string]any
	err = json.Unmarshal(b, &m)
	assertNil(t, err)
	assertEqual(t, "ack_timeout", m["faultCode"])

	var unmarshaled TracedError
	err = json.Unmarshal(b, &unmarshaled)
	assertNil(t, err)
	assertEqual(t, "ack_timeout", unmarshaled.FaultCode)
	assertEqual(t, map[string]any{"k": "v"}, unmarshaled.Properties)

	// The reserved names take precedence over properties of the same name
	tracedErr = Convert(New("x", http.StatusNotFound, "[ack_timeout]", "0123456789abcdef0123456789abcdef",
		"error", "p",
		"statusCode", "p",
		"faultCode", "p",
		"stack", "p",
		"trace", "p",
	))
	b, err = json.Marshal(tracedErr)
	assertNil(t, err)
	unmarshaled = TracedError{}
	err = json.Unmarshal(b, &unmarshaled)
	assertNil(t, err)
	assertEqual(t, "x", unmarshaled.Error())
	assertEqual(t, http.StatusNotFound, unmarshaled.StatusCode)
	assertEqual(t, "ack_timeout", unmarshaled.FaultCode)
	assertEqual(t, len(tracedErr.Stack), len(unmarshaled.Stack))
	assertEqual(t, "0123456789abcdef0123456789abcdef", unmarshaled.Trace)
	assertEqual(t, map[string]any{
		"!BADKEY_error": "p", "!BADKEY_statusCode": "p", "!BADKEY_faultCode": "p", "!BADKEY_stack": "p", "!BADKEY_trace": "p",
	}, unmarshaled.Properties)

	// The name is reserved even if there is no fault code
	tracedErr = Convert(New("x", "faultCode", "p", "k", "v"))
	b, err = json.Marshal(tracedErr)
	assertNil(t, err)
	m = nil
	err = json.Unmarshal(b, &m)
	assertNil(t, err)
	_, ok := m["faultCode"]
	assertTrue(t, !ok)
	assertEqual(t, "v", m["k"])
}

func TestErrors_PropertiesNeverNil(t *testing.T) {
	t.Parallel()

	var unmarshaled TracedError
	err := json.Unmarshal([]byte(`{"error":"x"}`), &unmarshaled)
	assertNil(t, err)

	traced := []*TracedError{
		Convert(New("x")),
		Convert(New("x", "[code]")),
		Convert(New("x", http.StatusNotFound)),
		Convert(Trace(stderrors.New("x"))),
		Convert(stderrors.New("x")),
		Convert(fmt.Errorf("outer: %w", New("x"))),
		Convert(Join(stderrors.New("a"), stderrors.New("b"))),
		&unmarshaled,
	}
	for _, tracedErr := range traced {
		tracedErr.Properties["foo"] = "bar" // Must not panic
		assertEqual(t, "bar", tracedErr.Properties["foo"])
	}
}

func TestErrors_FaultCodeFromFirstTracedErrorOnly(t *testing.T) {
	t.Parallel()

	noCode := Convert(New("no code"))
	withCode := Convert(New("with code", "[ack_timeout]"))

	// Only the first TracedError is inherited from, even if it has no fault code
	err := New("outer", noCode, withCode)
	assertEqual(t, "", FaultCode(err))

	err = New("outer", withCode, noCode)
	assertEqual(t, "ack_timeout", FaultCode(err))
}

func TestErrors_Severity(t *testing.T) {
	t.Parallel()

	for _, severity := range []string{"DEBUG", "INFO", "WARN", "ERROR"} {
		err := New("x", http.StatusBadRequest, "!"+severity, "[code]", "k", "v")
		assertEqual(t, severity, Severity(err))
		assertEqual(t, "code", FaultCode(err))
		assertEqual(t, http.StatusBadRequest, StatusCode(err))
		assertEqual(t, map[string]any{"k": "v"}, Convert(err).Properties)
		assertContains(t, fmt.Sprintf("%+v", err), "\nseverity="+severity)
	}

	// Unspecified
	assertEqual(t, "", Severity(nil))
	assertEqual(t, "", Severity(New("x")))
	assertEqual(t, "", Severity(stderrors.New("x")))
	assertTrue(t, !strings.Contains(fmt.Sprintf("%+v", New("x")), "\nseverity="))

	// Other strings are fault codes, or the names or values of properties
	assertEqual(t, "WARN", FaultCode(New("x", "[WARN]")))
	for _, name := range []string{"!warn", "!WARNING", "WARN", "!"} {
		err := New("x", name, "v")
		assertEqual(t, "", Severity(err))
		assertEqual(t, "v", Convert(err).Properties[name])
	}
	err := New("x", "k", "!WARN")
	assertEqual(t, "", Severity(err))
	assertEqual(t, "!WARN", Convert(err).Properties["k"])

	// Inherited unless specified, regardless of the status code
	inner := New("inner", http.StatusNotFound, "!INFO")
	assertEqual(t, "INFO", Severity(Trace(inner)))
	assertEqual(t, "INFO", Severity(New("outer", inner, http.StatusInternalServerError)))
	assertEqual(t, "INFO", Severity(New("outer: %w", inner)))
	assertEqual(t, "INFO", Severity(fmt.Errorf("outer: %w", inner)))
	assertEqual(t, "ERROR", Severity(New("outer", "!ERROR", inner)))
	assertEqual(t, "ERROR", Severity(Trace(inner, "!ERROR")))
	assertEqual(t, "INFO", Severity(inner))
	assertEqual(t, "", Severity(New("outer", New("first"), inner)))
	assertEqual(t, "", Severity(Join(inner, New("other"))))
	assertEqual(t, "INFO", Severity(Join(inner, nil)))
}

func TestErrors_UnknownSeverity(t *testing.T) {
	t.Parallel()

	// A severity that is not one of the four is treated as unspecified, as it is in JSON
	unknown := &TracedError{Err: stderrors.New("x"), StatusCode: 500, Severity: "FATAL"}
	assertEqual(t, "", Severity(unknown))
	assertEqual(t, "", Convert(Trace(unknown)).Severity)
	assertEqual(t, "", Convert(fmt.Errorf("y: %w", unknown)).Severity)
	assertTrue(t, !strings.Contains(fmt.Sprintf("%+v", unknown), "\nseverity="))
}

func TestErrors_StringReservedNames(t *testing.T) {
	t.Parallel()

	properties := map[string]any{"error": "p", "stack": "p", "statusCode": "p", "faultCode": "p", "severity": "p", "trace": "p", "k": "v"}
	for _, tracedErr := range []*TracedError{
		{Err: stderrors.New("x"), Properties: properties},
		{
			Err: stderrors.New("x"), StatusCode: 404, FaultCode: "f", Severity: "WARN",
			Trace: "0123456789abcdef0123456789abcdef", Properties: properties,
		},
	} {
		s := tracedErr.String()
		assertContains(t, s, "\nk=v")
		for name := range properties {
			if name != "k" {
				assertTrue(t, !strings.Contains(s, "\n"+name+"=p"))
				assertContains(t, s, "\n!BADKEY_"+name+"=p")
			}
		}
	}

	// A property that has the prefixed name is kept
	s := (&TracedError{Err: stderrors.New("x"), Properties: map[string]any{"error": "p", "!BADKEY_error": "mine"}}).String()
	assertEqual(t, "x\n!BADKEY_error=mine", s)
}

func TestErrors_ExplicitOverBadInherited(t *testing.T) {
	t.Parallel()

	received := &TracedError{Err: stderrors.New("inner"), StatusCode: 500, Properties: map[string]any{
		"!BADKEY_statusCode": "inner", "!BADVALUE_ratio": "int: inner", "!BADVALUE_!BADKEY_trace": "int: inner", "!BADKEY_error": "kept",
	}}
	err := New("outer", received, "statusCode", "outer", "ratio", 0.5, "trace", "outer")
	assertEqual(t, map[string]any{"statusCode": "outer", "ratio": 0.5, "trace": "outer", "!BADKEY_error": "kept"}, Convert(err).Properties)

	// An error that has both keeps both
	both := &TracedError{Err: stderrors.New("x"), StatusCode: 500, Properties: map[string]any{"ratio": 1, "!BADVALUE_ratio": "mine"}}
	for range 20 {
		assertEqual(t, both.Properties, Convert(Trace(both)).Properties)
	}
}
