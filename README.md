# Duckpanel Go SDK

The official Go SDK for [duckpanel](https://duckpanel.io), simple and affordable product analytics.

## Quick start

Use Go 1.22 or later. The module suggests toolchain go1.27.5 and uses only the standard library.
Run this in your application's module directory.

```sh
go get github.com/duckpanel/duckpanel-go@v0.2.0
```

Set `DUCKPANEL_KEY` to your project key. Initialise the device client once at startup.
Both clients send to `duckpanel.DefaultEndpoint` (`https://ingest.duckpanel.io`) by default.
After successful initialisation, another `Init` call keeps the first configuration.

```go
package main

import (
    "context"
    "log"
    "os"
    "time"

    "github.com/duckpanel/duckpanel-go"
)

func main() {
    duckpanel.Init(os.Getenv("DUCKPANEL_KEY"))
    duckpanel.Track("Export started", map[string]any{"format": "csv"})

    ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
    defer cancel()
    if err := duckpanel.Close(ctx); err != nil {
        log.Print(err)
    }
}
```

Events are batched. Use `duckpanel.Flush(ctx)` to wait for a send attempt while keeping the client open. Call `Close` at shutdown. For independent clients, use `duckpanel.New` and give each its own directory with `WithStorageDirectory`.

## Self-hosting

Set `DUCKPANEL_ENDPOINT` to an absolute HTTP or HTTPS base URL without a query or fragment.
Pass it explicitly to `Init`, `New` or `NewServerClient`. The SDK never reads it from the environment.
A missing, empty or whitespace-only value selects the hosted default.

```go
duckpanel.Init(os.Getenv("DUCKPANEL_KEY"),
    duckpanel.WithEndpoint(os.Getenv("DUCKPANEL_ENDPOINT")))
```

The SDK removes trailing slashes and keeps the path prefix. For example, a base URL ending
in `/analytics/` sends batches to `/analytics/v1/batch?key=…`.

An invalid explicit endpoint returns a nil client and emits this warning.

```text
duckpanel: invalid endpoint; expected an http(s) base URL without query or fragment
```

The client stays uninitialised, ignores calls and sends nothing. It never falls back to
the hosted default. You can initialise again with a valid endpoint.

## Offline storage

With storage enabled, the SDK appends each queued event to `<state-name>.journal` beside `<state-name>.json` before the call returns. Each line contains compact JSON of the form `{"seq":n,"event":...}`, where `n` increases with each event.

Events queued within about 100 ms share a snapshot. Other changes, including batch delivery and identity updates, still trigger immediate snapshots. The SDK atomically replaces the state file, recording the highest sequence number in `journal_seq`, then truncates the journal.

On startup, the SDK replays only entries newer than `journal_seq`. This prevents duplicates if the process stops between replacing the snapshot and truncating the journal. Replay ignores an incomplete final line and skips malformed lines with one warning per replay. Older state files without `journal_seq` or a journal still load unchanged.

A hard process kill loses no completed write. The SDK writes to the operating system without calling `fsync`, so a power cut may lose about 100 ms of events. The actual loss depends on when the operating system writes to disk.

## Identify

Call `duckpanel.Identify(userID)` after sign-in and `duckpanel.Reset()` on sign-out. Identity belongs to the client. Avoid sharing a client across unrelated users.

The first event of each session carries `$session_start: true`.

## Groups

Use `duckpanel.Group("company", "acme", map[string]any{"plan": "pro"})` to remember an account and send its properties. Pass `nil` for properties to remember it silently. The device client includes up to five account types in `$groups` on events and errors across restarts. Timings omit them.

Call `duckpanel.ForgetGroup("company")` to forget one type or `Reset()` to forget all. Opting out keeps saved accounts and ignores group changes until you opt back in.

## Opt-out

`duckpanel.OptOut()` clears queued events and saves the device choice. Check it with `duckpanel.HasOptedOut()`. Call `duckpanel.OptIn()` when consent is granted. To start opted out, pass `duckpanel.WithOptOutByDefault(true)` at init.

## Lifetime

Pass `duckpanel.WithTTL(map[string]any{"weeks": 2})` to `Init` for a two-week default. A shorter lifetime on an event takes precedence. Use whole months, weeks or days totalling 1 to 3650 days. Calendar months use UTC.

```go
duckpanel.Track("Preview opened", nil, duckpanel.WithTTL(map[string]any{"days": 1}))
```

## Error capture

Capture errors explicitly where you handle them. Include only context suitable for sending.

```go
if err != nil {
    duckpanel.CaptureError(err, map[string]any{"operation": "export"})
}
```

Error reports from both clients set `$mechanism` to `exception` and include a line number in each frame but omit the column because Go provides none.

The SDK sends the error message exactly as `err.Error()` or the panic value gives it. To scrub it, pass `duckpanel.WithBeforeSend` when creating either client, edit `report["$error_message"]` in the map your function receives and return the map, or return nil to discard the report.

## Timings

```go
client.Time("import")
// Import n rows.
client.TimeEnd("import", map[string]any{"rows": n})
```

The device client measures whole milliseconds on a monotonic clock. Timings omit super properties. You can run up to 100 timers at once. The client warns on misuse and drops timings over 24 hours.

## Screens

Call `client.Screen(name)` to set `$screen_name` on ordinary events and error reports. The client sends the name as given, truncated to 200 characters. Keep IDs out of names. For paths, use `client.Screen(duckpanel.RouteName(path))`.

## Panics

Put `defer client.Recover()` at the top of `main` or a goroutine. It reports a panic as unhandled and fatal, then panics again with the same value so the program crashes as before. It skips `runtime.Goexit` and `http.ErrAbortHandler`.

## Performance options

The device client accepts `WithPerformance` and `WithPerformanceSampleRate` for contract compatibility. Go measures no performance metrics automatically.

## Server

Install the module as in [Quick start](#quick-start). Share one
client across concurrent `net/http` handlers. This example uses the project key
and optional endpoint from the environment and the authenticated user from the request.

```go
func main() {
    client := duckpanel.NewServerClient(os.Getenv("DUCKPANEL_KEY"),
        duckpanel.WithEndpoint(os.Getenv("DUCKPANEL_ENDPOINT")))
    defer client.Shutdown(context.Background())
    http.HandleFunc("/orders", func(w http.ResponseWriter, r *http.Request) {
        events := client.Context(r.Context().Value(userIDKey), map[string]any{"route": "/orders"})
        events.Track("Orders viewed", nil)
        w.WriteHeader(http.StatusNoContent)
    })
    log.Print(http.ListenAndServe(":8080", nil))
}
```

Use the same `userIDKey` as your authentication middleware. Each
`client.Context(id, props)` handle binds one request's ID and properties.
Concurrent handles share neither. Omit the ID argument on handle methods.
For `Track`, `SetUserProperties`, `SetOnce` and `Increment`, use
`events.WithDistinctID(id)` to override the ID on a copy of the handle.

### Events and user properties

Each event or user update requires a nonempty string `distinct_id`, directly
or through a handle. A missing, empty or non-string ID causes one warning
and the SDK drops the call. Only `CaptureError` allows an omitted ID.

| Client call | Effect |
| --- | --- |
| `Track(id, name, props, opts...)` | Queue an event using the server clock. For imports, pass `duckpanel.WithTime(ms)` with Unix milliseconds. |
| `Group(id, groupType, groupID, props)` | Send `$group_set` for this user when props are non-nil. On a request handle, omit the user ID. |
| `Time(id, name)` | Start a timer and return its handle. |
| `SetUserProperties(id, props)` | Set or replace user properties (`$set`). |
| `SetOnce(id, props)` | Set only properties that are still unset (`$set_once`). |
| `Increment(id, name, by...)` | Add to a numeric property (`$add`), defaulting to 1. |
| `CaptureError(err, opts...)` | Report `$error` with optional `duckpanel.ServerErrorOptions{DistinctID: id, Context: props}`. |

Pass `duckpanel.WithGroups(map[string]string{"company": "acme"})` to `Track` to attach accounts to that event only. Invalid groups produce a warning and the event goes through without them. The server remembers no accounts.

On both clients, `Track` warns and refuses the SDK's own event names (`$error`, `$timing`, `$app_start`, `$screen_load`, `$web_vitals`, `$hang`, `$frame_stats`, `$network_stats`, `$group_set`).

Properties are `map[string]any`. Later values win in this order —
`WithDefaultProps`, automatic properties, request properties, then caller
properties. Automatic properties include `$platform` (`server`), `$runtime`
(`go`) and `$runtime_version` from `runtime.Version()`.

Only the server uses `WithDefaultProps`, `WithShutdownTimeout`, `WithTime` and `WithGroups`.
The device client accepts them through the shared `Option` and `TrackOption`
types and ignores them.

### Timings

```go
timer := client.Time(userID, "import")
n := importRows()
timer.End(map[string]any{"rows": n})
```

On a context handle, `events.Time("import")` uses the bound ID. Use
`events.WithDistinctID(id).Time("import")` for another ID. If the SDK
refuses the call, `Time` returns nil and `End` on nil does nothing.

`End` measures elapsed time on a monotonic clock and rounds to the nearest
whole millisecond. The SDK warns and drops timings over 24 hours. A second
`End` warns and sends nothing.

The `$timing` event includes automatic properties and the properties passed
to `End`, never `WithDefaultProps` or context properties. A caller key
starting with `$` drops the entire event.

### Error capture

`CaptureError` uses `ServerErrorOptions.DistinctID` first, then the context
handle's ID, then the fixed literal `$server` if both are absent. A nil ID
counts as absent. If the selected ID is empty or isn't a string, the SDK
warns once and drops the report without trying another ID. The SDK never
generates or stores the fallback as an identity.
Reports have an empty trail.

On both clients, `WithRelease`, `WithUpdateID` and `WithEnvironment` apply to every event,
including timings. Only error reports include the default environment, `production`.

Go has no chainable process-wide crash handler, so there are no automatic
error hooks or `capture_errors` option. Instead, put `defer events.Recover()`
at the top of a handler (or `defer client.Recover()` in a goroutine). It
reports a panic as unhandled with `$fatal` false, because a caller such as
`net/http` may still recover it, then panics again with the same value. A
context's `Recover` uses that context's ID and properties; the client's uses
`$server`. It skips `http.ErrAbortHandler`.

### Delivery and shutdown

The queue lives in memory. Nothing goes to disk. The client carries no user
identity between calls and adds no sessions or device metadata. Since one
process serves many users, there is no identify, reset, register, opt-in or
opt-out API. Go keeps the queue alive across requests, so there is no
`per_request` hook or `request_end` call.

- `Flush(ctx context.Context) error` starts delivery of pending work and leaves the client running.
- `Shutdown(ctx context.Context) error` stops timers and flushes pending work until delivery completes or the earlier of the context deadline and shutdown timeout. `WithShutdownTimeout` takes a Go duration. The default `shutdown_timeout_ms` is 5000, clamped to 0–60000 ms with a warning for out-of-range values. The SDK warns with the undelivered count if work remains. Later calls warn and do nothing.

Call `Shutdown` yourself before process exit. Defer it in `main` for normal
returns, or call it after `http.Server.Shutdown` finishes draining handlers.
Never shut down the shared client per request. The SDK installs no signal
hooks because `signal.Notify` would change the default SIGTERM behaviour.

## Conformance

Both clients meet duckpanel contract 1.3 in the untagged suite.

- [Device](docs/conformance/contract-1.3.txt) — 65 PASS / 0 FAIL / 22 SKIP (contract v1.3.0, untagged suite). Skips cover platform limits and features unavailable in headless Go (web source attribution, app start, frame measurements, network monitoring, hangs, exit reasons, screenshots and rage clicks).
- [Server](docs/conformance/contract-1.3-server.txt) — 49 PASS / 0 FAIL / 1 SKIP (contract v1.3.0, untagged suite). The suite automatically skips C-SRV-8 because Go lacks the `per_request` capability.
