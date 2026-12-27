# CLAUDE.md

## Commits

- **Do not commit without explicit approval.** Make changes in the working tree and wait for the user to explicitly
  approve a commit. Approval of one commit does not extend to later ones. This also applies to amending, squashing,
  rebasing and anything else that creates or rewrites commits.
- **Do not add a co-author line to commit messages.** Never add a `Co-Authored-By:` trailer, or any other AI
  attribution, to a commit.

## Design Rationale

### Fault codes are separate from status codes

A status code is the HTTP outcome, and many causes share one: a `408` can be a time budget that ran out or a handler's
own answer, and a `404` can be a missing record or a request nobody acknowledged. `FaultCode` names the cause, so
that code up the stack can act on it without parsing the message. It is set with an unnamed string in square
brackets, `"[card_declined]"`, the way an unnamed integer sets the status code and an unnamed 32-character hex string
sets the trace ID. The bracketed form is recognized only where a property name would go, so a bracketed string passed
as the value of a property stays a value. Its characters are restricted to ASCII letters, digits, `_`, `-` and `.`,
so that a property name that merely starts and ends with brackets is not taken for a fault code.

### An unspecified severity is empty

`Severity` is a string rather than a `slog.Level`, whose zero value is `INFO`, so that an error with no severity can be
told apart. It does not default to `ERROR`, because whoever logs the error may have a better default, such as one by
status code. It is inherited as the fault code is, regardless of the status code.

It is set with `"!WARN"` rather than `"[WARN]"`, which is a valid fault code. Only the four names in uppercase are
recognized, so another string that starts with an exclamation mark stays the name of a property.

### The message of a wrapped error is included only on request

`New("message", err)` wraps `err` but keeps its message out, and `New("message: %w", err)` includes it. An error can
carry a secret or an internal detail, and its message reaches whoever receives the new error, so including it has to be
the caller's choice. For the same reason nothing else reveals it, `%+v` included. The properties of the wrapped error
are inherited all the same.

### Reserved names take precedence over properties

Properties are marshaled at the top level of the JSON object, beside `error`, `statusCode`, `faultCode`, `severity`,
`stack` and `trace`. Those six names are reserved: a property of the same name is written with the prefix `!BADKEY_`,
such as `!BADKEY_statusCode`, even when its field is zero and left out. It then cannot pose as the field, nor be lost
without a trace. This also keeps a duplicate name from being written, which `encoding/json/v2` refuses after part of the
output is already out. `%+v`, which prints the properties as `name=value` as it does the fields, does the same.

The name is changed on output and not by `New`, because `Properties` is public and can be written to directly.

When unmarshaling, names match exactly, whatever the options of the caller. A caller on v1 `encoding/json` passes down
its case-insensitive matching, with which a member `StatusCode` would overwrite `statusCode`. `UnmarshalJSONFrom`
therefore takes the bytes of the value from the caller's decoder and decodes them with its own options. A member such as
`StatusCode` is a property.

### Encoding an error does not fail

The package reports failures, so it must not add its own. Each property is encoded on its own before anything is
written, and one that cannot be encoded, or that panics, is left out. In its place, a property with its name prefixed
with `!BADVALUE_` holds its type and the reason, such as `"!BADVALUE_ratio": "float64: unsupported value: NaN"`. It has
a name of its own because a string under the name of the property could be taken for its value. A property that already
has the prefixed name is kept. The same goes for a property that cannot be decoded.

The `%v` text of the value is never written: it exposes unexported fields to whoever receives the error, and overflows
the stack on a map that contains itself, which cannot be recovered from.

Encoding a property on its own restarts the cycle detection of `encoding/json/v2`. Each error therefore passes its
`lineage` on to those nested in it, through the marshalers in the options, so that an error that contains itself is
detected also when it is embedded in another type. The ancestors are identified by their property maps, because a copy
of an error has another address but the same map. A type whose own `MarshalJSON` starts a new encoding of the error that
contains it does not pass the options on, and still overflows the stack.

A property can be nested up to 64 levels deep. `encoding/json/jsontext` limits the whole output to 10000, and would only
find that a property exceeds it, once added to what is around it, after part of the output is already out.

### Members are written in one sorted order

All members are sorted by name, the reserved ones included, and so are the maps within properties. Others compare the
bytes, such as Dwarf in the golden files of its carriers. This is why the members are written by hand: a struct with an
`embed` field would write the reserved ones first. `embed` is used only for reading, on an unexported struct.
`StreamedError` does not have that field, because Fabric derives an OpenAPI schema from it with a generator that does
not know `embed`.

### Durations are nanoseconds

A `time.Duration` in a property is an integer number of nanoseconds for any caller, as it is throughout Microbus.
`encoding/json/v2` has no default representation for it and refuses to encode it.

### Decoding keeps what it can

The members are decoded one by one, so that a bad one costs only itself and does not fail the decode. A bad field is not
reported among the properties, which are kept apart from the fields: it is left at its zero value, and a message that is
not a string becomes its JSON type, such as `[object]`, since an error needs a message.

JSON that is malformed or not an object does fail. The decoding error is set as the error, and is also returned, because
callers fall back on that to handle a body that is not a `TracedError`.

Invalid UTF-8 and duplicate names are tolerated wherever this package controls the decoder, which is in `UnmarshalJSON`
and in the bytes that `UnmarshalJSONFrom` decodes again. `UnmarshalJSONFrom` cannot do so for a strict caller, whose
decoder refuses the bytes before this package sees them. A caller that must not lose an error has to pass
`jsontext.AllowInvalidUTF8` and `jsontext.AllowDuplicateNames`.
