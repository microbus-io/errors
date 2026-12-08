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

### The hop counts from where the error was created

`Hop` lets the recipient of an error tell where it was created: at 0 in its own process, at 1 by the process it
called, and further away above that. It is inherited like the status code, from the first TracedError that an error
wraps, and nothing sets it explicitly. A fault code given explicitly does not reset it: tying the hop to the fault code
would let a process that tags an error it received, even with the code it already had, make that error read as its
own.

The module does not count hops, and `UnmarshalJSON` does not increment `Hop`. A JSON round trip is not always a hop
between processes, as when an error is stored and read back. The transport that carries errors between processes
increments `Hop`.

### Reserved names take precedence over properties

Properties are marshaled at the top level of the JSON object, beside `error`, `statusCode`, `faultCode`, `hop`,
`stack` and `trace`. Those six names are reserved: each overwrites a property of the same name, and is removed when
its field is zero, so a property cannot pose as one of them. `UnmarshalJSON` removes them before the remaining keys
become `Properties`.
