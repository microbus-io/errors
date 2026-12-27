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
	"encoding/json/v2"
	stderrors "errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// errCycle is returned when encoding a TracedError that is nested in itself.
var errCycle = stderrors.New("traced error contains itself")

// decodeOptions are the options with which the bytes of an error are decoded, whatever the options of the caller.
// Names match exactly, which is the default. An error is worth reading even if its encoding is flawed.
var decodeOptions = json.JoinOptions(
	jsontext.AllowInvalidUTF8(true),
	jsontext.AllowDuplicateNames(true),
	jsonv1.MergeWithLegacySemantics(true), // The last of duplicate names replaces the others rather than merge with them
)

// MarshalJSON marshals the error to JSON as described in MarshalJSONTo, with the options of encoding/json.
func (e *TracedError) MarshalJSON() ([]byte, error) {
	return jsonv1.Marshal(e)
}

// UnmarshalJSON unmarshals the error from JSON as described in UnmarshalJSONFrom.
// It tolerates invalid UTF-8, which it replaces with U+FFFD, and duplicate names, of which the last one wins.
func (e *TracedError) UnmarshalJSON(data []byte) error {
	return e.decode(data)
}

/*
MarshalJSONTo marshals the error to JSON. The properties are written beside the fields of the error, with all members
sorted by name. The name of a property that is also that of a field, such as "statusCode", is prefixed with "!BADKEY_".

The options of the caller apply to the values of the properties, except that these hold for any caller:

  - Maps are written sorted by key.
  - A time.Duration is written as an integer number of nanoseconds.
  - Invalid UTF-8 is replaced with U+FFFD. If this gives two properties the same name, the one whose name was valid to
    begin with is kept, or else the one whose original name sorts first.
  - A property that is an error is written as its message, but a *TracedError is written in full.
  - A property that cannot be encoded, such as a channel or a map that contains itself, or that is nested more than 64
    levels deep, is left out. In its place, a property with its name prefixed with "!BADVALUE_" holds its type and the
    reason, such as "!BADVALUE_ratio" with "float64: unsupported value: NaN".
*/
func (e *TracedError) MarshalJSONTo(enc *jsontext.Encoder) error {
	if e == nil {
		return enc.WriteToken(jsontext.Null)
	}
	// A cycle goes through a property map, which copies of the error share
	within := lineageOf(enc.Options())
	id := reflect.ValueOf(e.Properties).Pointer()
	if len(e.Properties) > 0 && slices.Contains(within.ancestors, id) {
		return errCycle
	}
	within.ancestors = append(slices.Clip(within.ancestors), id)

	options := json.JoinOptions(
		enc.Options(),
		json.Deterministic(true),
		jsonv1.FormatDurationAsNano(true),
		jsontext.AllowInvalidUTF8(true),
	)
	fieldOptions := json.JoinOptions(options, json.StringifyNumbers(false), json.WithMarshalers(nil))
	// Each property is encoded on its own, which restarts the detection of cycles. The lineage lets nested errors detect
	// them.
	propertyOptions := json.JoinOptions(options, json.WithMarshalers(within.marshalers()))

	// Encode all members before writing any, so that a failure does not leave partial output behind
	members := make(map[string]jsontext.Value, len(e.Properties)+6)
	failures := map[string]string{}
	add := func(name string, value any) {
		encoded, failure := encodeProperty(value, propertyOptions)
		if encoded == nil {
			failures[badValuePrefix+name] = fmt.Sprintf("%T: %s", value, failure)
			return
		}
		members[name] = encoded
	}
	invalid := []string{}
	for name, value := range e.Properties {
		if !utf8.ValidString(name) {
			invalid = append(invalid, name)
		} else if !isReserved(name) {
			add(name, value)
		} else if _, ok := e.Properties[badKeyPrefix+name]; !ok {
			add(badKeyPrefix+name, value)
		}
	}
	slices.Sort(invalid)
	for _, name := range invalid {
		valid := string([]rune(name)) // Replaces each invalid byte with U+FFFD
		_, encoded := members[valid]
		_, failed := failures[badValuePrefix+valid]
		if !encoded && !failed {
			add(valid, e.Properties[name])
		}
	}
	for name, failure := range failures {
		if _, ok := members[name]; !ok {
			members[name], _ = json.Marshal(failure, jsontext.AllowInvalidUTF8(true))
		}
	}
	fields := map[string]any{"error": message(e.Err)}
	if e.StatusCode != 0 {
		fields["statusCode"] = e.StatusCode
	}
	if e.FaultCode != "" {
		fields["faultCode"] = e.FaultCode
	}
	if severity := knownSeverity(e.Severity); severity != "" {
		fields["severity"] = severity
	}
	if e.Stack != nil {
		fields["stack"] = e.Stack
	}
	if e.Trace != "" && e.Trace != zeroTrace {
		fields["trace"] = e.Trace
	}
	for name, value := range fields {
		encoded, err := json.Marshal(value, fieldOptions)
		if err != nil {
			return err
		}
		members[name] = encoded
	}

	names := make([]string, 0, len(members))
	for name := range members {
		names = append(names, name)
	}
	slices.Sort(names)
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, name := range names {
		if err := enc.WriteToken(jsontext.String(name)); err != nil {
			return err
		}
		if err := enc.WriteValue(members[name]); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}

// lineage is what an error that is being encoded passes on to those nested in its properties. It travels in the
// marshalers, which are the only option that can carry data, and so reaches also an error that is embedded in another
// type, whose MarshalJSONTo is promoted.
type lineage struct {
	callers   *json.Marshalers // Of the caller of the outermost error
	ancestors []uintptr        // The property maps of the errors that the error is nested in
}

// marshalers returns the marshalers of the caller along with one that lineageOf obtains the lineage from.
func (l lineage) marshalers() *json.Marshalers {
	carrier := json.MarshalToFunc(func(enc *jsontext.Encoder, out *lineage) error {
		*out = l
		return enc.WriteToken(jsontext.Null)
	})
	return json.JoinMarshalers(carrier, l.callers)
}

// lineageOf returns the lineage that the options carry. If they carry none, the error is the outermost.
func lineageOf(options json.Options) lineage {
	marshalers, _ := json.GetOption(options, json.WithMarshalers)
	if marshalers == nil {
		return lineage{}
	}
	var l lineage
	if _, err := json.Marshal(&l, json.WithMarshalers(marshalers)); err != nil || l.ancestors == nil {
		return lineage{callers: marshalers}
	}
	return l
}

// maxDepth is the depth of nesting that is allowed of a property. It is far below the limit of encoding/json/jsontext,
// which is 10000 for the whole output, so that a property does not cause the error or what contains it to exceed that.
const maxDepth = 64

// nesting returns the depth of nesting of a valid JSON value.
func nesting(data jsontext.Value) (deepest int) {
	depth, quoted := 0, false
	for i := 0; i < len(data); i++ {
		switch c := data[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && (c == '{' || c == '['):
			depth++
			deepest = max(deepest, depth)
		case !quoted && (c == '}' || c == ']'):
			depth--
		}
	}
	return deepest
}

// isReserved reports whether name is that of a field of the error, which a property cannot take.
func isReserved(name string) bool {
	switch name {
	case "error", "statusCode", "faultCode", "severity", "stack", "trace":
		return true
	}
	return false
}

// encodeProperty encodes the value of a property, or tells why it cannot be encoded.
func encodeProperty(value any, options json.Options) (encoded jsontext.Value, failure string) {
	defer func() {
		if r := recover(); r != nil { // Such as by the value's own MarshalJSON, or by a method of the error it returns
			encoded = nil
			switch x := r.(type) {
			case error:
				failure = "panic: " + message(x)
			case string:
				failure = "panic: " + x
			default:
				failure = fmt.Sprintf("panic: %T", x)
			}
		}
	}()
	t := reflect.TypeOf(value)
	if x, ok := value.(error); ok {
		if isNilPointer(x) {
			return jsontext.Value("null"), ""
		}
		if _, ok := x.(*TracedError); !ok {
			value = x.Error()
		}
	}
	encoded, err := json.Marshal(value, options)
	if err == nil && !encoded.IsValid(jsontext.AllowDuplicateNames(true)) {
		// With PreserveRawStrings, which v1 sets, invalid UTF-8 in a value such as a RawMessage is not replaced
		err = encoded.Format(options, jsontext.PreserveRawStrings(false))
	}
	if err != nil {
		return nil, reason(err, t)
	}
	if len(encoded) > 2*maxDepth && nesting(encoded) > maxDepth { // Each level takes two characters
		return nil, fmt.Sprintf("nested more than %d levels deep", maxDepth)
	}
	return encoded, ""
}

// reason tells why a value of type t could not be encoded or decoded. If it was because of a value of another type
// inside it, the reason names that type.
func reason(err error, t reflect.Type) string {
	if stderrors.Is(err, errCycle) {
		return errCycle.Error()
	}
	var semanticErr *json.SemanticError
	if !stderrors.As(err, &semanticErr) {
		return strings.TrimPrefix(message(err), "json: ")
	}
	text := "unsupported type"
	if semanticErr.Err != nil {
		text = message(semanticErr.Err)
	}
	if semanticErr.GoType != nil && semanticErr.GoType != t {
		text = semanticErr.GoType.String() + ": " + text
	}
	return text
}

// message returns the message of an error, or its type in square brackets if obtaining the message panics.
func message(err error) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprintf("[%T]", err)
		}
	}()
	if err == nil || isNilPointer(err) {
		return "<nil>"
	}
	return err.Error()
}

/*
UnmarshalJSONFrom unmarshals the error from JSON. Members that match the name of a field exactly are read into that
field, and all others into the properties. Neither the type of the error nor any errors it wraps can be restored.
The property bag is restored empty rather than nil if there are no properties.

As much of the error is read as possible. A field of the wrong type is left at its zero value, except that a message
that is not a string is replaced by its JSON type in square brackets, such as "[object]". An unknown severity is left
empty too. A property that cannot be decoded, which is one with a number too large for a float64, is left out. In its
place, a property with its name prefixed with "!BADVALUE_" holds the type and the reason, such as
"float64: value out of range". If the JSON is malformed or is not an object, the decoding error is returned, and is also
set as the error. A null is an error with no message.

The decoder of the caller reads the JSON first and, by default, fails on invalid UTF-8 and on duplicate names. A caller
that must not lose an error to these should decode with jsontext.AllowInvalidUTF8 and jsontext.AllowDuplicateNames.
Invalid UTF-8 is then replaced with U+FFFD, and the last of the duplicates wins.
*/
func (e *TracedError) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	data, err := dec.ReadValue()
	if err != nil {
		*e = TracedError{Err: err, Properties: map[string]any{}}
		return err
	}
	return e.decode(data)
}

// rawError holds the members of the JSON of an error raw, so that one that cannot be decoded costs only itself.
type rawError struct {
	Error      jsontext.Value            `json:"error"`
	StatusCode jsontext.Value            `json:"statusCode"`
	FaultCode  jsontext.Value            `json:"faultCode"`
	Severity   jsontext.Value            `json:"severity"`
	Trace      jsontext.Value            `json:"trace"`
	Stack      jsontext.Value            `json:"stack"`
	Properties map[string]jsontext.Value `json:",embed"`
}

// decode sets the error from its JSON.
func (e *TracedError) decode(data []byte) error {
	var raw rawError
	err := json.Unmarshal(data, &raw, decodeOptions)
	if err != nil {
		*e = TracedError{Err: err, Properties: map[string]any{}}
		return err
	}
	msg, err := decodeMember[string](raw.Error)
	if err != nil {
		msg = typeOfMessage(raw.Error)
	}
	*e = TracedError{Err: stderrors.New(msg)}
	e.StatusCode, _ = decodeMember[int](raw.StatusCode)
	e.FaultCode, _ = decodeMember[string](raw.FaultCode)
	severity, _ := decodeMember[string](raw.Severity)
	e.Severity = knownSeverity(severity)
	e.Trace, _ = decodeMember[string](raw.Trace)
	e.Stack, _ = decodeMember[[]*StackFrame](raw.Stack)
	e.Stack = slices.DeleteFunc(e.Stack, func(frame *StackFrame) bool { return frame == nil }) // Drop null frames
	e.Properties = make(map[string]any, len(raw.Properties))
	failures := map[string]string{}
	for name, member := range raw.Properties {
		value, err := decodeMember[any](member)
		if err != nil {
			failures[badValuePrefix+name] = reason(err, nil)
			continue
		}
		e.Properties[name] = value
	}
	for name, failure := range failures {
		if _, ok := e.Properties[name]; !ok {
			e.Properties[name] = failure
		}
	}
	return nil
}

// typeOfMessage returns the JSON type of a message that is not a string, in square brackets, to stand for the message.
func typeOfMessage(data jsontext.Value) string {
	switch data.Kind() {
	case jsontext.KindBeginObject:
		return "[object]"
	case jsontext.KindBeginArray:
		return "[array]"
	case jsontext.KindNumber:
		return "[number]"
	case jsontext.KindTrue, jsontext.KindFalse:
		return "[boolean]"
	default:
		return "unknown error"
	}
}

// decodeMember decodes a member of the JSON object, or returns the zero value if it is missing or cannot be decoded.
func decodeMember[T any](data jsontext.Value) (value T, err error) {
	if data == nil {
		return value, nil
	}
	err = json.Unmarshal(data, &value, decodeOptions)
	if err != nil {
		var zero T
		return zero, err
	}
	return value, nil
}
