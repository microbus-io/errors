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
	jsonv2 "encoding/json/v2"
	stderrors "errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const zeroTrace = "00000000000000000000000000000000"

const (
	// badKeyName is the name of the property that holds an argument of New that has no name.
	badKeyName = "!BADKEY"
	// badKeyPrefix is prepended to the name of a property that is reserved for a field of the error, when the property is
	// written to JSON or printed.
	badKeyPrefix = badKeyName + "_"
	// badValuePrefix is prepended to the name of a property that cannot be encoded to JSON or decoded from it. The
	// property by that name tells why, in place of the original.
	badValuePrefix = "!BADVALUE_"
)

// Ensure interfaces
var (
	_ = error(&TracedError{})
	_ = fmt.Stringer(&TracedError{})
	_ = fmt.Formatter(&TracedError{})
	_ = json.Marshaler(&TracedError{})
	_ = json.Unmarshaler(&TracedError{})
	_ = jsonv2.MarshalerTo(&TracedError{})
	_ = jsonv2.UnmarshalerFrom(&TracedError{})
)

// TracedError is a standard Go error augmented with a stack trace, status code, fault code, severity and property bag.
// The property bag of a TracedError created by this package is never nil, so properties can be added to it directly.
type TracedError struct {
	Err        error
	Stack      []*StackFrame
	StatusCode int
	// FaultCode identifies the cause of the error, independent of its status code, such as "ack_timeout".
	FaultCode string
	// Severity is how severe the error is: "DEBUG", "INFO", "WARN" or "ERROR", which are the names of the levels of slog.
	// It is empty if unspecified, which leaves it to whoever logs the error to decide. Any other value is treated as
	// unspecified.
	Severity string
	Trace    string
	// Properties are arbitrary name-value pairs. In JSON they are written beside the fields of the error, and the names
	// "error", "statusCode", "faultCode", "severity", "stack" and "trace" are reserved for those fields: a property with
	// one of these names is written with the prefix "!BADKEY_", and so it is printed by %+v.
	// Numbers decoded from JSON are float64, whatever their original type, so integers are exact only up to 2^53.
	// Carry a larger integer, such as an ID, as a string.
	Properties map[string]any
}

/*
New creates a new error, with a static or formatted message, optionally wrapping another error, attaching a status
code, attaching a fault code, attaching a severity or attaching properties.

In the simplest case, the pattern is a static string.

	New("network timeout")

If the pattern contains % signs, the next appropriate number of arguments are used to format the message of the new error as if with fmt.Errorf.

	New("failed to parse '%s' for user %d", dateStr, userID)

Any additional arguments are treated like slog name=value pairs and added to the error's property bag.
Properties are not part of the error's message and can be retrieved up the call stack in a structured way.

	New("failed to execute '%s'", cmd,
		"exitCode", exitCode,
		"os", os,
	)

Five notable properties do not require a name: errors, integers, 32-character long hex strings, strings enclosed in
square brackets, and the severities "!DEBUG", "!INFO", "!WARN" and "!ERROR".

	New("failed to parse form",
		err,
		http.StatusBadRequest,
		"[bad_form]",
		"!WARN",
		"ba0da7b3d3150f20702229c4521b58e9",
		"path", r.URL.Path,
	)

An unnamed error is interpreted to be the original source of the error. The new error wraps it, so that it can be found
with Is, As and Unwrap, but its message is not included in that of the new error. Use %w to include it.

	New("failed to parse form", err)     // failed to parse form
	New("failed to parse form: %w", err) // failed to parse form: unexpected EOF

Leaving out the message keeps details, such as a secret, from whoever reads the error. The properties of the original
error are inherited nonetheless, as described next. If the pattern is empty, as it is with Trace, and no status code
comes before the error, the message is that of the original error.

If an error wrapped by the new error, either as an unnamed argument or with %w in the pattern, is a TracedError or wraps
one further down its chain, the new error inherits from it:

  - The first such TracedError provides the status code, fault code, severity, trace ID and stack trace, the last
    of which is extended with the current location.
  - The properties of all such TracedErrors are merged, with those found first taking precedence.
  - A status code, fault code, severity, trace ID or property given explicitly takes precedence over an inherited one.
  - Only errors that wrap a single error are looked into. An error that branches into several errors, as with
    errors.Join or fmt.Errorf with more than one %w, has no single TracedError to inherit from.

An unnamed integer is interpreted to be an HTTP status code to associate with the error. If the pattern is empty, the status text is set by default.

An unnamed string enclosed in square brackets is interpreted to be a fault code, which identifies the cause of the
error independent of its status code. The brackets are not part of the fault code. Between them, only ASCII letters
and digits, '_', '-' and '.' are allowed. A bracketed string with any other character is the name of a property.

	New("card declined", http.StatusPaymentRequired, "[card_declined]")

An unnamed "!DEBUG", "!INFO", "!WARN" or "!ERROR" is interpreted to be the severity of the error. The exclamation mark
is not part of the severity. Any other string, such as "!warn", is the name of a property.

	New("nothing to see here", http.StatusNotFound, "!INFO")

An unnamed 32-character long hex string is interpreted to be a trace ID.

Write a literal % sign in the pattern as %%. Otherwise it is read as the start of a verb, as fmt does, even if a space
follows it: the "% s" in "100% sure" is the verb %s with a flag. It consumes the next argument, and if that is an error,
prints the message that would have been left out.

	New("100%% sure", err) // 100% sure

As a safeguard, a % sign that would format an error with a verb that cannot format an error, which is any verb other
than %v, %s, %q, %x, %X, %T, %p or %w, is treated as literal text, as is a % sign at the end of the pattern. An example
is the "% d" in "100% done". So are all the % signs after it, so the %w in "100% done: %w" does not include the message
of the error, which is only wrapped.
*/
func New(pattern string, args ...any) error {
	err := &TracedError{Properties: map[string]any{}}
	var wrapped []error // The errors that the new error wraps, in order
	var hidden []error  // Those among them that the message does not include
	i := 0
	if pattern != "" {
		// Important: Trace expects that an empty pattern will not wrap followup error objects
		var format string
		format, i = formatArgs(pattern, args)
		err.Err = fmt.Errorf(format, args[:i]...)
		switch x := err.Err.(type) {
		case interface{ Unwrap() error }:
			wrapped = append(wrapped, x.Unwrap())
		case interface{ Unwrap() []error }:
			wrapped = append(wrapped, x.Unwrap()...)
		}
		if slices.ContainsFunc(wrapped, isNilPointer) { // Is and As would call the methods of a nil pointer
			wrapped = slices.DeleteFunc(wrapped, isNilPointer)
			err.Err = wrapAll(err.Err.Error(), wrapped)
		}
	}
	for i < len(args) {
		switch k := args[i].(type) {
		case int:
			err.StatusCode = k
			if err.Err == nil {
				err.Err = stderrors.New(statusText[k])
			}
			i++
		case error:
			if err.Err == nil {
				// Important: Trace expects that an empty pattern will not wrap followup error objects
				err.Err = k
				wrapped = append(wrapped, k)
			} else if !isNilPointer(k) {
				hidden = append(hidden, k)
				wrapped = append(wrapped, k)
			}
			i++
		case string:
			isHex := func(s string) bool {
				for i := range s {
					c := s[i]
					if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
						return false
					}
				}
				return true
			}
			if len(k) == 32 && isHex(k) {
				err.Trace = k
				i++
			} else if isFaultCode(k) {
				err.FaultCode = k[1 : len(k)-1]
				i++
			} else if strings.HasPrefix(k, "!") && knownSeverity(k[1:]) != "" {
				err.Severity = k[1:]
				i++
			} else if i < len(args)-1 {
				err.Properties[k] = args[i+1]
				i += 2
			} else {
				err.Properties[k] = ""
				i++
			}
		default:
			err.Properties[badKeyName] = k
			i++
		}
	}
	if len(hidden) > 0 {
		errs := hidden
		if len(wrapped) > len(hidden) && !isNilPointer(err.Err) {
			errs = append([]error{err.Err}, hidden...) // The message wraps errors too
		}
		msg := message(err.Err)
		err.Err = wrapAll(msg, errs)
	}
	// Inherit from the wrapped TracedErrors only now, so that explicit arguments take precedence regardless of their order
	inherited := false
	for _, w := range wrapped {
		tracedErr := findTraced(w)
		if tracedErr == nil {
			continue
		}
		if !inherited {
			inherited = true
			if err.StatusCode == 0 {
				err.StatusCode = tracedErr.StatusCode
			}
			if err.FaultCode == "" {
				err.FaultCode = tracedErr.FaultCode
			}
			if err.Severity == "" {
				err.Severity = knownSeverity(tracedErr.Severity)
			}
			if err.Trace == "" || err.Trace == zeroTrace {
				err.Trace = tracedErr.Trace
			}
			err.Stack = cloneStack(tracedErr.Stack)
		}
		// A property that stands for one that was bad does not hide a new property by the original name
		for k, v := range tracedErr.Properties {
			if original := originalName(k); original != k {
				_, replaced := err.Properties[original]
				_, ok := err.Properties[k]
				if !replaced && !ok {
					err.Properties[k] = v
				}
			}
		}
		for k, v := range tracedErr.Properties {
			if _, ok := err.Properties[k]; !ok && originalName(k) == k {
				err.Properties[k] = v
			}
		}
	}
	if err.Err == nil {
		err.Err = stderrors.New("")
	}
	if err.StatusCode == 0 {
		err.StatusCode = 500
	}
	return traceCaller(err)
}

// originalName returns the name of a property less the prefixes that mark it as bad, if any.
func originalName(name string) string {
	return strings.TrimPrefix(strings.TrimPrefix(name, badValuePrefix), badKeyPrefix)
}

// wrapAll returns an error with the message that wraps errs, if any, without including their messages.
func wrapAll(msg string, errs []error) error {
	switch len(errs) {
	case 0:
		return stderrors.New(msg)
	case 1:
		return &wrapError{msg: msg, err: &errs[0]}
	default:
		return &wrapErrors{msg: msg, errs: &errs}
	}
}

// wrapError wraps an error without including it in the message.
// The error is held by a pointer, of which %#v prints only the address, so as not to reveal it. Implementing GoStringer
// or Formatter instead would make As find this error, rather than the one it wraps, when looking for that interface.
type wrapError struct {
	msg string
	err *error
}

func (e *wrapError) Error() string { return e.msg }
func (e *wrapError) Unwrap() error { return *e.err }

// wrapErrors wraps several errors without including them in the message. They are held by a pointer as in wrapError.
type wrapErrors struct {
	msg  string
	errs *[]error
}

func (e *wrapErrors) Error() string   { return e.msg }
func (e *wrapErrors) Unwrap() []error { return *e.errs }

// isFaultCode reports whether s is a fault code enclosed in square brackets, such as "[card_declined]".
func isFaultCode(s string) bool {
	if len(s) < 3 || s[0] != '[' || s[len(s)-1] != ']' {
		return false
	}
	for i := 1; i < len(s)-1; i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

// knownSeverity returns s if it is the name of a severity, or an empty string if it is not.
func knownSeverity(s string) string {
	switch s {
	case "DEBUG", "INFO", "WARN", "ERROR":
		return s
	}
	return ""
}

// formatArgs returns the format to pass to fmt.Errorf for the pattern, and how many of the leading args it consumes.
// It parses the pattern's verbs as fmt does. A verb that would consume an error but cannot format one, which is any verb
// other than %v, %s, %q, %x, %X, %T, %p or %w, is taken to be literal text rather than a verb, such as the "% d" in
// "100% done". So is a % sign at the end of the pattern. That % sign and all those after it are escaped in the returned
// format, and neither the args of that directive nor any after it are consumed.
func formatArgs(pattern string, args []any) (format string, consumed int) {
	argNum := 0
	// operand consumes the arg at argNum for the verb, or reports false if the verb cannot print it
	operand := func(verb rune) bool {
		if argNum >= len(args) {
			return true // fmt reports the missing operand
		}
		if _, ok := args[argNum].(error); ok && !strings.ContainsRune("vsqxXTpw", verb) {
			return false
		}
		argNum++
		consumed = max(consumed, argNum)
		return true
	}
	// argIndex parses an explicit argument index such as [2] at position i and returns the position after it
	argIndex := func(i int) int {
		if i >= len(pattern) || pattern[i] != '[' {
			return i
		}
		end := strings.IndexByte(pattern[i:], ']')
		if end < 0 {
			return i
		}
		if n, err := strconv.Atoi(pattern[i+1 : i+end]); err == nil && n >= 1 && n <= len(args) {
			argNum = n - 1
		}
		return i + end + 1
	}
	digits := func(i int) int {
		for i < len(pattern) && pattern[i] >= '0' && pattern[i] <= '9' {
			i++
		}
		return i
	}
	literal := func(start int) string {
		var b strings.Builder
		b.WriteString(pattern[:start])
		for i := start; i < len(pattern); i++ {
			if pattern[i] == '%' {
				b.WriteString("%%")
				if i+1 < len(pattern) && pattern[i+1] == '%' {
					i++ // Already escaped
				}
			} else {
				b.WriteByte(pattern[i])
			}
		}
		return b.String()
	}
	for i := 0; i < len(pattern); {
		if pattern[i] != '%' {
			i++
			continue
		}
		start, consumedBefore := i, consumed
		i++
		for i < len(pattern) && strings.IndexByte("#0+- ", pattern[i]) >= 0 {
			i++ // Flags
		}
		i = argIndex(i)
		if i < len(pattern) && pattern[i] == '*' {
			if !operand('*') {
				return literal(start), consumedBefore
			}
			i++
		} else {
			i = digits(i) // Width
		}
		if i < len(pattern) && pattern[i] == '.' {
			i = argIndex(i + 1)
			if i < len(pattern) && pattern[i] == '*' {
				if !operand('*') {
					return literal(start), consumedBefore
				}
				i++
			} else {
				i = digits(i) // Precision
			}
		}
		i = argIndex(i)
		if i >= len(pattern) {
			return literal(start), consumedBefore
		}
		verb, size := utf8.DecodeRuneInString(pattern[i:])
		i += size
		if verb != '%' && !operand(verb) {
			return literal(start), consumedBefore
		}
	}
	return pattern, consumed
}

// Error returns the error string.
// A nil *TracedError, or one that wraps a nil pointer such as a nil *url.Error, returns "<nil>", as fmt prints it.
func (e *TracedError) Error() string {
	if e == nil || isNilPointer(e.Err) {
		return "<nil>"
	}
	return e.Err.Error()
}

// Unwrap returns the underlying error.
// A nil *TracedError, or one that wraps a nil pointer such as a nil *url.Error, returns nil. This ends the chain for Is
// and As, which would otherwise call the nil pointer's methods.
func (e *TracedError) Unwrap() error {
	if e == nil || isNilPointer(e.Err) {
		return nil
	}
	return e.Err
}

// String returns a human-friendly representation of the traced error.
// The name of a property that is reserved for a field of the error, such as "statusCode", is prefixed with "!BADKEY_", as
// it is in JSON.
func (e *TracedError) String() string {
	var b strings.Builder
	b.WriteString(e.Error())
	if e.StatusCode != 0 && e.StatusCode != 500 {
		b.WriteString("\nstatusCode=")
		b.WriteString(fmt.Sprintf("%d", e.StatusCode))
	}
	if e.FaultCode != "" {
		b.WriteString("\nfaultCode=")
		b.WriteString(e.FaultCode)
	}
	if severity := knownSeverity(e.Severity); severity != "" {
		b.WriteString("\nseverity=")
		b.WriteString(severity)
	}
	if e.Trace != "" && e.Trace != zeroTrace {
		b.WriteString("\ntrace=")
		b.WriteString(e.Trace)
	}
	for k, v := range e.Properties {
		if isReserved(k) { // Would be taken for the field of the error
			k = badKeyPrefix + k
			if _, ok := e.Properties[k]; ok {
				continue
			}
		}
		b.WriteString("\n")
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(fmt.Sprintf("%v", v))
	}
	if len(e.Stack) > 0 {
		b.WriteString("\n")
	}
	for _, stackFrame := range e.Stack {
		if stackFrame == nil {
			continue
		}
		b.WriteString("\n")
		b.WriteString(stackFrame.String())
	}
	return b.String()
}

// Format the error based on the verb and flag.
// %+v and %#v print the stack trace, status code, fault code, severity, trace ID and properties. %v, %s, %q, %x and %X
// format the error message as they would a standard error.
func (e *TracedError) Format(s fmt.State, verb rune) {
	switch verb {
	case 'v':
		if s.Flag('+') || s.Flag('#') {
			io.WriteString(s, e.String())
			return
		}
		fallthrough
	case 's', 'q', 'x', 'X':
		fmt.Fprintf(s, fmt.FormatString(s, verb), e.Error())
	}
}

// StreamedError is the schema of the JSON of a traced error, for those that describe it, such as in an OpenAPI document.
// The properties of the error are written beside these fields, at the same level.
type StreamedError struct {
	Error      string        `json:"error" jsonschema:"example=message"`
	StatusCode int           `json:"statusCode,omitzero"`
	FaultCode  string        `json:"faultCode,omitzero"`
	Severity   string        `json:"severity,omitzero" jsonschema:"enum=DEBUG,enum=INFO,enum=WARN,enum=ERROR"`
	Trace      string        `json:"trace,omitzero"`
	Stack      []*StackFrame `json:"stack,omitzero"`
}

// StackFrame is a single stack location.
type StackFrame struct {
	Function string `json:"func"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

// String returns a string representation of the stack frame.
func (t *StackFrame) String() string {
	return fmt.Sprintf("- %s\n  %s:%d", t.Function, t.File, t.Line)
}
