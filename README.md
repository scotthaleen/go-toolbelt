# go-toolbelt

Companion library for [`go-app`](https://github.com/scotthaleen/go-app), with practical components, adapters, and recipes.

Packages here may evolve faster than the stable `go-app` lifecycle core as application patterns settle.

## Packages

- `ai`: Charm Fantasy-backed AI client component.
- `artifact`: content hash metadata and content-addressed filesystem staging.
- `cleanup`: reverse-order rollback and ownership transfer for acquired resources.
- `diagnostics`: JSON-ready lifecycle summaries and optional dependency health.
- `echoserver`: Echo router and HTTP server components.
- `embeddednats`: embedded NATS server with ephemeral JetStream support.
- `eventbus`: typed, best-effort in-process event fan-out. `broker.Stats()`
  reports publications, per-subscriber deliveries and drops, and current
  subscribers. `JSONPublisherWithError[T](w, onError)` reports write and
  encoding errors to a concurrency-safe callback.
- `health`: bounded dependency checks, structured reports and an HTTP readiness handler.
- `httpserver`: router-independent standard-library HTTP server lifecycle.
- `localgateway`: protected local HTTP over Unix domain sockets or Windows named pipes.
- `logging`: `log/slog` setup helpers, including `-v/-vv/-vvv` style verbosity mapping.
- `oidcverifier`: lifecycle-managed OIDC discovery and ID-token verification.
- `postgres`: a small `go-app` component that owns a Postgres `*sql.DB` lifecycle through `pgx`.
- `process`: streaming process execution with event sinks and cancellation.
- `processlock`: lifecycle-owned exclusive process locks for Linux, macOS, and Windows.
- `privatedir`: current-user-private application directory creation and validation.
- `replay` (experimental): record typed operations and selected HTTP interactions,
  then replay independent executions offline with divergence checks.
- `retry`: cancelable operation retries with capped exponential backoff and optional jitter.
- `sqlite`: a small `go-app` component that owns a SQLite `*sql.DB` lifecycle.
- `strictjson`: bounded, standard-library-only JSON decoding with recursive
  duplicate-name rejection and redacted structural errors.
- `testkit`: lifecycle contracts, scripted HTTP responses and partial write failures.
- `supervisor`: restartable worker functions with per-worker budgets and failure escalation.
- `workerpool`: bounded workers, cancelable queue admission and ordered shutdown.

The SQLite and PostgreSQL components accept application-owned migration
callbacks, allowing integration with Goose or another versioned migration
system without requiring it as a toolbelt dependency. Logging supports Tint,
plain text, and JSON, with automatic Tint output on terminals and JSON
otherwise. The OIDC verifier performs bounded discovery, exposes validated
provider endpoints, and handles protocol validation and key rotation while
leaving provider-specific identity authorization to applications.

Decode untrusted JSON with an explicit size limit and, when appropriate,
unknown-field rejection:

```go
err := strictjson.DecodeReader(
	r,
	1<<20,
	&request,
	strictjson.DisallowUnknownFields(),
)
```

`strictjson` scans nested objects iteratively, rejects escape-equivalent
duplicate names, and exposes stable errors such as `ErrDuplicateName`,
`ErrUnknownField`, `ErrInvalidJSON`, and `ErrTooLarge` without including JSON
member names or values. Treat these as structural classifications for
`errors.Is`; required-field, schema, semantic, authorization, and user-facing
diagnostics remain application concerns.

## Documentation

- `README.md`: package overview and runnable examples.
- `SKILL.md`: portable usage guidance for agents using these packages.

## Examples

```sh
go run ./examples/sqlite -vvv
go run ./examples/advanced-jobs -vvv
OPENAI_API_KEY=... go run ./examples/ai-cli "write a haiku about app lifecycle"
go run ./examples/localgateway-echo serve
go run ./examples/localgateway-echo echo "hello"
```

The local gateway example uses standard HTTP handlers and clients without
opening a TCP port. Linux and macOS use a private Unix domain socket and verify
same-user peers. Windows restricts the named pipe to the current user and
verifies the connected client's user SID on the server and the connected pipe
object's owner SID on the client. Windows clients built with versions before
v1.10 are intentionally incompatible with v1.10 and newer servers because they
request anonymous impersonation; upgrade both ends together. The listener
admits at most 64 active connections by default before `net/http` creates
connection goroutines; use `localgateway.WithMaxConnections` when another bound
is required, up to the hard maximum of 4096. Non-positive values and values
above the maximum use the default. Shutdown prevents new application handler
entry and waits for all entered handlers to exit, including after forced
connection closure.
Handlers must observe request-context cancellation; shutdown can wait beyond
its deadline for a handler that does not exit. An entered handler must not call
or wait for `Server.Stop`; it should request shutdown and return. Run `serve` in
one terminal, then run `echo` in another terminal.

Try the advanced jobs example with:

```sh
curl -X POST http://localhost:8082/api/jobs -d '{"duration":"10s"}' -H 'content-type: application/json'
curl http://localhost:8082/api/jobs
curl -X DELETE http://localhost:8082/api/jobs/1
curl -X POST http://localhost:8082/shutdown
```

The advanced jobs example demonstrates a capability component plus delivery adapter components:

- `JobManager` owns job state and goroutine lifecycle.
- `JobHTTP` exposes jobs over Echo routes.
- `JobCLI` exposes the same jobs over stdin/stdout commands.
- `echoserver.Router` owns the shared Echo router.
- `echoserver.Server` only listens and serves the router.

The server does not know about the job manager. The adapters resolve the dependencies they need during component startup, then runtime handlers use captured fields rather than reaching back into the app registry.

## Embedded NATS

The `embeddednats` package runs a NATS server in the application process. The
default server enables JetStream and listens on a random loopback port:

```go
broker := embeddednats.New(embeddednats.Config{})

a := app.New(ctx,
	app.WithSequentialStartup(
		app.Managed(broker),
		app.Managed(natsAdapter),
	),
)
```

The dependent component can call `broker.Connect()` during its `Start` method,
or it can pass `broker.ClientURL()` to code that already accepts a NATS URL.
Drain client connections before the broker component stops. Production code can
use the same client path with the URL of an external NATS cluster.

NATS requires a writable JetStream store directory, including when all streams
use memory storage. If `server.Options.StoreDir` is empty, `embeddednats`
creates a private temporary directory and removes it after shutdown. Configure
streams with `jetstream.MemoryStorage` to keep message data in memory. Supply a
`StoreDir` to retain file-backed streams across restarts.

Pass `server.Options` through `embeddednats.Config` to configure a fixed port,
resource limits, authentication, TLS, or other NATS server behavior. Use
`embeddednats.DefaultOptions()` as the starting point when you want to retain
the package defaults. Set `DontListen` and use `ConnectInProcess` when a test
must not open a TCP socket. The in-process path does not test TCP or TLS
transport behavior.

## Operational diagnostics

Pass `app.WithObserver(d.Observe)` during assembly, where `d` is a
`diagnostics.Recorder`. Use unique, non-sensitive names. For a trusted
status command, supply the application version and an optional health report:

```go
report := checks.Check(ctx)
return json.NewEncoder(os.Stdout).Encode(d.Snapshot(version, &report))
```

Each component entry reports its last completed callback, duration in
nanoseconds, and failure flag. `Snapshot(version, nil)` skips health details.
Version 1 of the report excludes error objects and messages. Names remain
visible. Keep access controls, logging and process state in the application.

## Dependency health

```go
checks, err := health.New(4,
    health.Check{Name: "database", Run: db.PingContext},
    health.Check{Name: "cache", Run: cache.Ping, Optional: true},
)
if err != nil { return err }
mux.Handle("GET /ready", checks.Handler(3*time.Second))
```

The concurrency limit is shared across reports. Checks must honor context
cancellation. The HTTP response exposes only status: healthy and degraded
return 200; required failures and overall timeouts return 503. For local
inspection use `checks.Check(ctx)`. Errors are excluded from JSON.

## Partial initialization

In a component's `Start(ctx)` with a named `err` return, register each
release immediately after acquisition. Use a fresh, bounded cleanup context:

```go
var stack cleanup.Stack
defer func() {
    rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
    defer cancel()
    err = errors.Join(err, stack.Rollback(rollback))
}()
db, err := openDB(ctx)
if err != nil { return err }
stack.Add(db.Close)
consumer, err := startConsumer(ctx, db)
if err != nil { return err }
stack.AddContext(consumer.Stop)
s.stop = stack.Commit()
return nil
```

`Stop(ctx)` calls `s.stop(ctx)`. Every action runs once, including after a
deadline. Actions must cooperate with cancellation. Use component-specific
logic if a failed stop must be retried.

## Offline replay (experimental)

```go
ctx := replay.WithExecution(context.Background(), "order-17")
r := replay.NewRecorder()
stock, err := replay.Record(ctx, r, "stock", 42, lookupStock)
if err != nil { return err }

snapshot := r.Recording()
p := replay.NewPlayer(snapshot)
again, err := replay.Replay[int](ctx, p, "stock", 42)
if err != nil { return err }
if stock != again { return errors.New("stock changed") }
return p.Verify()
```

Here `lookupStock` has signature `func(context.Context, int) (int, error)`.
Use a distinct non-sensitive execution ID for each concurrent workflow.
Within one ID calls are sequential. Overlapping recordings return `ErrBusy`.
Join callers before taking a snapshot or calling `Verify`. Verification
reports extra, mismatched and unused interactions. It checks consumption;
assert business outcomes separately.

For HTTP, set the live client's `Transport` to `r.HTTP(http.DefaultTransport)`
and the offline client's to `p.HTTP()`. Supply the execution context on each
request. The offline transport never contacts a server. Only bodyless GET and
HEAD are supported. Matching uses the method and a digest of host and URL.
Headers are ignored; avoid redirects and separate header-dependent variants
by execution ID. A URL digest is not encryption. Use synthetic URLs.

By default the adapter records status only. Reading an omitted body returns
`ErrBodyOmitted`. To capture selected data, pass `replay.WithResponseBody(filter)`
to `r.HTTP`, with a concurrency-safe `func([]byte) ([]byte, error)` that
returns only approved fields. This buffers up to 1 MiB per body and rejects
larger bodies or filter failures. The live caller sees the original body.

Use `json.Marshal(snapshot)` and `json.Unmarshal(data, &recording)` with a
fresh `replay.Recording` for trusted fixtures. Typed operations store JSON
requests and successful results verbatim in memory. Project sensitive inputs
to safe types before recording. Use stable JSON encodings for matching.
Generic failures replay as `ErrRecorded`; cancellation and deadline errors
retain their context sentinels. The package does not simulate latency,
redelivery or dependencies between executions.

## Retries and supervision

Use retries for individual operations that are safe to repeat. `Attempts`
includes the initial call. Supply `RetryIf` to exclude permanent errors.

```go
backoff := retry.Backoff{Initial: time.Second, Max: 30*time.Second, Jitter: true}
err := retry.Do(ctx, retry.Policy{Attempts: 3, Backoff: backoff}, fetch)
```

For long-running workers, use `supervisor.New` and either `s.Run(ctx)` or
`app.Managed(s)`:

```go
s, err := supervisor.New(supervisor.Worker{
    Name: "consumer", Run: consume, Policy: supervisor.OnFailure,
    MaxRestarts: 5, Window: time.Minute, Backoff: backoff,
})
if err != nil { return err }
```

`Never` (default) propagates failures immediately. `OnFailure` restarts
only failed calls. `Always` also restarts clean exits. Each worker cleans
up before returning and must respect cancellation. Exceeding the rolling
restart budget cancels siblings, returns `supervisor.ErrExhausted` with
the last error and requests application shutdown when managed. Panics
are not recovered. Avoid stacking retries without a total time budget.

## Bounded work

```go
pool, err := workerpool.New(workerpool.Config{Workers: 8, QueueSize: 64},
    func(ctx context.Context, job Job) { process(ctx, job) })
if err != nil { return err }
```

Register with `app.Managed(pool)` before producers, or call `Start` and
`Stop` yourself. `Submit(ctx, job)` waits for capacity; `TrySubmit(job)`
returns `workerpool.ErrFull` immediately on saturation. Handlers own job
errors. Shutdown drains by default. `CancelOnStop: true` or a shutdown
deadline cancels handlers and skips queued work. Handlers must cooperate.

## Fault injection

Use `testkit.FailWriter(n, err)` to fail after `n` bytes, including partial
writes. For independent concurrent workflows, give each its own HTTP script:

```go
script := testkit.ScriptedTransport(
    testkit.HTTPStep{Err: io.ErrUnexpectedEOF},
    testkit.HTTPStep{StatusCode: 503},
    testkit.HTTPStep{Method: "GET", Path: "/stock", StatusCode: 200, Body: "7"},
)
client := &http.Client{Transport: script}
// Exercise the caller with client and assert its result.
if err := script.Verify(); err != nil { t.Fatal(err) }
```

## Component contract tests

```go
func TestServer(t *testing.T) {
    testkit.TestComponent(t, func() app.Provider {
        return httpserver.New(httpserver.Config{Addr: "127.0.0.1:0"}, http.NewServeMux())
    }, testkit.WithLeakCheck())
}
```

Supply a fresh provider per case. The suite checks pre-canceled startup,
rollback after downstream failure, repeated stop and retry after an expired
deadline. Use `WithReleased` to assert resource cleanup, and `WithDependencies`
for registry values. Leak checks require serial tests. Test failures inside
the provider's own initialization separately using provider-specific faults.

## Development

This module targets Go 1.26.4. Consumers using an older Go version must update
their declared version or enable the corresponding Go toolchain before adopting
the module.

The toolbelt intentionally remains a single Go module. Importing a subset of
its packages may therefore add dependencies used by other packages to module
resolution, although the Go linker excludes unused package code from binaries.

```sh
task fmt
task test
task vet
task check
```

Use `task check` as the completion check. It runs pinned `gofumpt` through
`go run`, then tests and vets the module. Run `go test -race ./...` for
concurrency changes.

## go-app Dependency

Components and examples use the published `github.com/scotthaleen/go-app` module, currently at `v1.1.1`.
