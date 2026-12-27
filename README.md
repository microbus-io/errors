# `errors`

[![License Apache 2](https://img.shields.io/badge/License-Apache2-blue.svg)](https://www.apache.org/licenses/LICENSE-2.0)
[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Reference](https://pkg.go.dev/badge/github.com/microbus-io/errors)](https://pkg.go.dev/github.com/microbus-io/errors)
[![Test](https://github.com/microbus-io/errors/actions/workflows/test.yaml/badge.svg?branch=main&event=push)](https://github.com/microbus-io/errors/actions/workflows/test.yaml)
[![Vulnerabilities](https://github.com/microbus-io/errors/actions/workflows/vulncheck.yaml/badge.svg?branch=main&event=push)](https://github.com/microbus-io/errors/actions/workflows/vulncheck.yaml)
[![Discord](https://img.shields.io/badge/Discord-Join-5865F2?logo=discord&logoColor=white)](https://discord.gg/FAJHnGkNqJ)

The `errors` module augments Go's standard `errors` package to capture stack traces and associate HTTP status codes, fault codes, severities and arbitrary properties with errors. For this purpose, it overrides and extends the standard `errors.New` constructor.

```go
import "github.com/microbus-io/errors" // instead of "errors"

err := errors.New("my error") // err is augmented with the stack trace of this line

err = errors.New("error in process '%s'", processName) // err is augmented with the stack trace of this line
```

The `errors` module redefines the functions `New`, `Is`, `As`, `Join` and `Unwrap` of Go's standard `errors` package, which in most cases allows replacing `import "errors"` with `import "github.com/microbus-io/errors"` with no other change. `AsType` and `ErrUnsupported` are available only in the standard package.

`errors.Trace` augments standard Go `error`s with the stack trace.

```go
import "github.com/microbus-io/errors"

fileName := "non/existent.file"
body, err := os.ReadFile(fileName) // err is a standard Go error
err = errors.Trace(err) // err is now augmented with the stack trace of this line
```

Alternatively, `errors.New` can be used to wrap the error in one with its own message before augmenting it with the stack trace. The message of the original error is included only if the pattern asks for it, with `%w`. A verb such as `%v` includes the message too, but does not wrap the error. Write a literal `%` sign in the pattern as `%%`, or else it may consume the error and print its message.

```go
import "github.com/microbus-io/errors"

fileName := "non/existent.file"
body, err := os.ReadFile(fileName) // err is a standard Go error

err1 := errors.New("failed to read %s: %w", fileName, err) // The message includes that of the original err
err2 := errors.New("failed to read %s", fileName, err)     // The message does not include that of the original err
```

In both cases the original error can be found with `errors.Is` and `errors.As`, and its status code, fault code, severity, trace ID, stack trace and properties are inherited. Properties are therefore not hidden by leaving out the message.

An HTTP status code can be attached to an error with either `errors.New` or `errors.Trace`. It can then be retrieved up the stack to respond to HTTP requests.

```go
notFound := errors.New("nothing to see here", http.StatusNotFound)

body, err := os.ReadFile("non/existent.file") // err is a standard Go error
err = errors.Trace(err, http.StatusNotFound) // err is now augmented with the stack trace of this line and the status code

statusCode := errors.StatusCode(err) // Retrieve the status code, which is 500 if none was attached
```

A fault code identifies the cause of an error independent of its HTTP status code, so that code up the stack can act on the cause rather than on a status code that many causes share. An unnamed string enclosed in square brackets is interpreted to be the fault code. The brackets are not part of the fault code.

```go
err := errors.New("card declined", http.StatusPaymentRequired, "[card_declined]")

faultCode := errors.FaultCode(err) // "card_declined"
```

An error that wraps another inherits its fault code, unless given one of its own. An error that wraps more than one `TracedError`, as `errors.New("message", err1, err2)` does, inherits the fault code of the first one only, even if it has no fault code and a later one does.

A severity suggests how to log, trace or meter the error. It is one of the names of the levels of `slog`, set with an unnamed `"!DEBUG"`, `"!INFO"`, `"!WARN"` or `"!ERROR"`. It is inherited in the same way as the fault code, and is empty if not set.

```go
err := errors.New("nothing to see here", http.StatusNotFound, "!INFO")

severity := errors.Severity(err) // "INFO"
```

Both `errors.New` and `errors.Trace` allow associating arbitrary properties with errors. Properties are not part of the error's `Error()` message. Rather, they can be retrieved up the call stack in a structured way. A common use case is associating a human-friendly message, and using a middleware to render custom error responses. The names `error`, `statusCode`, `faultCode`, `severity`, `stack` and `trace` are reserved for the fields of the error. A property with one of these names is prefixed with `!BADKEY_` in JSON and in `%+v`.

In JSON, a property that is an error is written as its message, and a property that cannot be encoded, such as a channel, is replaced by one that tells why, with its name prefixed with `!BADVALUE_`.

```go
fileName := "non/existent.file"
body, err := os.ReadFile(fileName) // err is a standard Go error
err = errors.Trace(err,
	"name", fileName, // err is now augmented with a property
)

name := errors.Convert(err).Properties["name"] // Retrieve the property
```

The `fmt` verb `%v` is equivalent to the `err.Error()` message and prints the error message.
The extended verb `%+v` is equivalent to `errors.Convert(err).String()` and prints the error message, status code, fault code, severity, trace ID, properties and stack trace.

```
strconv.ParseInt: parsing "nan": invalid syntax
statusCode=400

- calculator.(*Service).Square
  /src/github.com/microbus-io/fabric/examples/calculator/service.go:75
- connector.(*Connector).onRequest
  /src/github.com/microbus-io/fabric/connector/messaging.go:225
- connector.(*Connector).Publish
  /src/github.com/microbus-io/fabric/connector/messaging.go:94
- httpingress.(*Service).ServeHTTP
  /src/github.com/microbus-io/fabric/coreservices/httpingress/service.go:124
```

`CatchPanic` is a utility function that converts a panic into an error with the stack trace of the panic.

```go
err = errors.CatchPanic(func() error {
    panic("oops!")
    return nil
})
```
