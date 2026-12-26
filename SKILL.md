---
name: go-toolbelt
description: Use when building Go applications with companion components, delivery adapters, and helpers from github.com/scotthaleen/go-toolbelt alongside github.com/scotthaleen/go-app.
---

# Use go-toolbelt

Use this skill when building applications with `github.com/scotthaleen/go-toolbelt`, the companion library for `github.com/scotthaleen/go-app`.

## Core Pattern

Model application behavior as:

```txt
capability component + delivery adapter component(s)
```

Capability components:

- Own resources and state.
- Expose normal Go methods.
- Do not know about HTTP, CLI, NATS, TUI, or IPC unless that is their actual capability.

Delivery adapters:

- Depend on one or more capability components.
- Register routes, commands, subscriptions, or handlers in `Start(ctx)`.
- Store resolved dependencies in fields.
- Use `app.RuntimeContext` for app-lifetime goroutines; do not retain startup `ctx` for runtime loops.
- Keep runtime handlers free of app registry lookups.

## go-app Usage

Keep typed configuration independent of parser libraries. Document precedence,
normalize defaults, and validate before opening resources. Keep constructors
free of I/O. Pass narrow interfaces or functions directly to business logic.

Use `cleanup.Stack` when one component acquires several resources. Register
each release immediately with `Add` or `AddContext`. Defer rollback with a
fresh bounded context and join cleanup errors with the startup error. On
success transfer ownership to `Stop` with `Commit`. Committed actions execute
only once; keep explicit cleanup logic when retrying failed stops is required.

```go
a := app.New(ctx,
	app.WithSequentialStartup(
		app.Registered(capability),
		app.Registered(router),
		app.Managed(httpAdapter),
		app.Managed(cliAdapter),
		app.Managed(server),
	),
)
```

Startup shape is explicit and caller-owned. Use `app.WithConcurrentStartup` only for independent components that can safely start together. Do not add dependency graph solving here.

## Runtime and testing choices

- For bounded job submission use `workerpool.New` with positive worker and
  queue limits. Register the pool before producers. Choose between draining
  and cancellation and reserve time for the pool's `Stop` callback.
- Apply `retry.Do` only to operations safe to repeat. Limit attempts, filter
  permanent failures and keep the parent deadline. Use `supervisor` for
  restartable worker functions. Each attempt owns its cleanup. Set explicit
  restart budgets and avoid overlapping retry policies.
- Pass `diagnostics.Recorder.Observe` as a bound method to `app.WithObserver`.
  Use unique component names. `Snapshot(version, checks)` reports completed
  callbacks separately from optional health checks. Keep status JSON on
  stdout, logs on stderr, and detailed reports behind trusted boundaries.
- Use `eventbus` for best-effort delivery. Check `Stats()` for subscriber
  drops. Use durable application storage when every message matters.

Use `testkit.TestComponent` for providers that support repeated stop and
deadline recovery. Use `testkit.FailWriter` for partial writes and
`testkit.ScriptedTransport` for a known HTTP sequence. Check `Verify` and
the business result. Use `replay` for sanitized, trusted recordings, one
execution ID per independent workflow. Keep secrets out of typed recordings.

## Examples

- `examples/sqlite`: minimal lifecycle component usage.
- `examples/advanced-jobs`: capability plus HTTP and CLI adapters.
- `examples/ai-cli`: AI component wrapping Charm Fantasy for a single CLI prompt.
- `examples/localgateway-echo`: standard HTTP over protected same-host IPC.

## Infrastructure Components

- Use `health.New(limit, checks...)` for on-demand dependency reports. Expose
  `Handler(timeout)` on an app-owned readiness route. Use separate liveness
  policy. A dependency probe must honor cancellation; optional failures
  degrade readiness reports without rejecting traffic.

- Use `sqlite.Config.Migrate` or `postgres.Config.Migrate` to integrate an
  application-owned versioned migration system such as Goose.
- Use `httpserver` when an application supplies a standard `http.Handler`; the
  application continues to own routing and middleware. Pass the application's
  logger through `httpserver.WithLogger` as well as `app.WithLogger`.
- Use `localgateway` when a local CLI or process must call an application-owned
  `http.Handler` without opening a TCP port. Linux and macOS use effective-user-
  verified Unix domain sockets. Windows uses a current-user-only named pipe and
  verifies the client user SID on the server and the pipe owner SID on the client.
  Windows clients from before v1.10 use anonymous impersonation and cannot connect
  to v1.10 or newer servers; upgrade both ends together. The listener bounds
  active connections before `net/http` starts per-connection goroutines, with a
  default of 64, a hard maximum of 4096, and a configurable
  `WithMaxConnections` option.
  Non-positive values and values above the maximum use the default. Shutdown
  blocks new application handler entry and waits for entered handlers even after
  forced connection closure. Handlers must observe request-context cancellation;
  a handler that does not exit can make shutdown wait beyond its deadline. An
  entered handler must not call or wait for `Server.Stop`; request shutdown and
  return instead. Keep routes, body limits, protocol versions, and application
  authorization in the application.
- Use `embeddednats` for a local NATS server in tests or single-binary tools.
  Prefer its normal client URL when application code must later switch to an
  external NATS cluster. JetStream uses an automatically removed temporary
  directory unless the application supplies a persistent store directory.
- Use `logging.FormatAuto` for Tint on terminals and JSON elsewhere, or select
  `FormatTint`, `FormatText`, or `FormatJSON` explicitly.
- Use `oidcverifier` for OIDC discovery and ID-token signature, issuer, expiry,
  audience, and authorized-party validation. Start it before servers that rely
  on it, and keep provider-specific authorization policy in the application.
- Use `processlock` before a single-owner local database, IPC endpoint, or other
  process-exclusive resource. Put the lock in a private, stable, local-filesystem
  directory owned by the current user; never remove or replace an active lock
  file. Start the lock before protected components. It coordinates cooperative
  processes and does not defend against a malicious process running as the same
  OS user.
- Use `privatedir.Ensure` for application-owned credential, state, and runtime
  directories. It creates only the final path; establish parent and child
  directories in explicit order. Existing unsafe paths are rejected rather
  than silently chmodded or assigned a new ACL.
- Use `strictjson.DecodeReader` with an application-selected positive size
  limit for untrusted JSON. Add `strictjson.DisallowUnknownFields()` when the
  destination must reject unknown members; perform required-field, semantic,
  authorization, and transport checks separately. Branch on its redacted
  structural classifications with `errors.Is`; do not expect member names,
  values, or schema diagnostics in error text. The package uses only the Go
  standard library and scans nesting without package recursion.
