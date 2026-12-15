---
name: python
description: Python with full type annotations, clear interfaces, and lint and type checks run through uv. Use when writing, refactoring, or reviewing Python code.
---

# Python

Write code that shows its data types, decisions, side effects, and failures where
the reader needs them.

## Workflow

1. Read the repository's guidance, tool configuration, and tests, along with the
   callers of the code you will change. Find out which interfaces and checks the
   change affects.
2. Apply the rules below to the code in scope. Keep behavior changes separate from
   readability changes. If a rule would change behavior in a readability-only task,
   leave the code alone and report it. In a review, give the location and consequence of each
   finding.
3. Run the [validation steps](#validate-with-uv). Report the commands, any
   failures, any code the checks do not cover, and any behavior you did not verify.

## Types

- Add types to all new and changed code, including private helpers, constructors,
  tests, fixtures, callbacks, and decorators. Annotate every parameter and return
  value, including `-> None`. You do not need to annotate `self` or `cls`.
- Annotate fields, module-level state, and local variables whose type is unclear.
  Type checkers must be able to infer the full type of other locals.
- Give collections, callables, generators, and async results their type
  parameters. Make sure decorators preserve the signature of the function they
  wrap.
- Use `object` for unknown input and narrow it before use. If you need `Any`,
  reflection, or version checks, keep them in a small documented adapter that
  returns fully typed results.
- Define each shared type in one place. Reuse existing models, enums, constants,
  and parsers in the code that produces the data, the code that reads it, and the
  tests.
- Use `Enum`, `StrEnum`, or `Literal` for a fixed set of values. Use a
  discriminated union when variants carry different data. Call `assert_never` in
  the final branch so that the type checker reports unhandled cases.

## Data

- Validate external data, including its outermost structure, before you pass it to
  the rest of the program. A cast does not validate anything.
- Use dataclasses for records, `TypedDict` for dictionaries with known keys, and
  validation models for untrusted input.
- Keep the code that parses and formats a combined identifier, key, or path
  together in one place.
- Treat missing, `None`, empty, zero, and false as different values. Use `is None`
  when a default should apply only to a missing value.
- Return results with named fields when their meaning would otherwise be unclear.
  Use keyword arguments for unclear flags and long calls. Group parameters that
  describe the same concept.

## Functions and branches

- Call simple APIs directly. Do not add helpers that only forward a call, such as
  a `get_time_utc()` that contains only `return time.utc()`.
- Keep a one-line function when an interface requires it, when it names a
  meaningful rule, or when it lets you replace a dependency. Being short is not a
  reason to extract code.
- Move setup above an `if` when both branches need exactly the same setup. For
  example, call `env = load_env_var()` once, then branch on what differs. Preserve
  the order and number of calls, the conditions under which they run, and which
  exceptions are caught. Keep setup for one branch inside that branch.
- Extract code when it forms a complete rule or I/O step with a clear result. A
  helper that mostly passes unrelated arguments along hides how the code is
  connected.
- Return early for cases that end the function. Split a chained conditional when
  its order or fallback is hard to follow.
- Use a comprehension for a single transformation or filter. Use a loop when you
  need state, error recovery, or side effects.
- Separate decisions from I/O. Look for an existing utility before you add one, and
  confirm that two functions behave the same before you merge them.
- Preserve lazy imports and startup order when there is a reason for them. Check
  what a package does on import. Keep SDK patches explicit, ordered, and safe to
  apply more than once.

## Dependencies and output

- Read the environment, working directory, clock, random values, and host paths at
  the program's entry points. Pass them to the rest of the code as typed values.
- When code needs replaceable behavior, pass in a typed callable or a small
  `Protocol` defined next to the code that uses it.
- Keep command and request handlers small. They should parse input, validate it,
  call the core logic, and format the result. Return specific result models, and
  keep fields that belong together in one model instead of parallel dictionaries.
- Convert typed records to their output format once, where they leave the program.
- Use structured logs with useful context. Keep secrets and raw sensitive data out
  of them.

## Errors and cleanup

- Catch expected errors where the code can recover from them. Use a broad `except`
  only to isolate a failure on purpose. Log enough context to diagnose it, then
  return a defined fallback or raise the error again.
- Use specific exception types when callers need to tell failures apart. Never
  inspect exception messages to decide what to do.
- Convert errors from other libraries where you call those libraries, and keep the
  cause with `raise ... from ...`.
- Preserve tracebacks, HTTP responses, and intentionally ignored errors when a
  change is only about readability.
- Before you move side effects, find out which code owns the transaction, resource,
  or task. Clean up with a context manager or `finally`.
- Apply a deadline to the whole operation, including the final wait. Await the
  tasks you start and their cleanup after cancellation. Cancelling an awaiting task
  does not stop a worker thread.

## Readability

- Choose names that show the role of each value.
- Use comments to explain reasons and assumptions. Remove comments that repeat the
  code or recount old incidents.
- Fix type errors instead of using `Any` or turning off a check. If you must
  suppress a rule, do it on the affected line, name the rule, and explain why.

## Tests

- Test results and the interactions that an interface promises. Use realistic
  failures and mocks that match the real interface.
- Cover the difference between missing and empty values, invalid data, failures
  compared with empty results, and any required order.
- Use predictable fakes, temporary paths, and parametrized cases. Check typed
  results, and test the exact external format separately.
- Coordinate async tests with events or barriers, and limit every wait. Wait until
  the code reaches the intended pause point. Check that work starts, returns on
  time, and cleans up the tasks it owns.

## Validate with uv

After every Python change, run the formatter, linter, and type checker on the
changed code and the interfaces it affects. Ruff checks that annotations exist,
and the type checker verifies that they are correct, so you need both.

Prefer the repository's pinned tools and configuration. If the project has a uv
lockfile, use these commands with the real paths:

```sh
uv run --locked ruff format --check <paths>
uv run --locked ruff check --extend-select ANN <paths>
uv run --locked mypy --strict <paths>
uv run --locked pytest <relevant-tests>
```

If the repository uses another type checker, use it with equally strict settings.
Pass its configuration path if the tool does not find it. Run the tests when the
change could affect behavior.

If the project has no tooling, run the tools with `uvx`. They use their own
environment, so add the project's dependencies, type stubs, and plugins with `--with`.
For example, mypy needs pytest to check tests that import it:

```sh
uvx ruff format --check <paths>
uvx ruff check --extend-select ANN <paths>
uvx --with pytest mypy --strict <paths>
uvx pytest <relevant-tests>
```

Check the settings that actually apply. Ignored imports, skipped functions, and
loose overrides can hide untyped code. Tighten checks for the affected code where
appropriate, and report what they still miss. Never loosen a check to make it
pass.

Fix the problems you introduced and run the affected checks again. Report earlier
failures separately. Say which tools were unavailable, and do not treat formatting
as a substitute for type checking. Keep dependency versions pinned, and report any
intentional change to dependencies or configuration.
