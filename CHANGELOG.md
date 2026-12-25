# Changelog

## Unreleased

- The server client adds `WithGroups` for a single event and `Group` to update account properties.
- The device client adds `Group` and `ForgetGroup` to remember accounts across launches.
- The device client includes the current `$screen_name` on ordinary events.
- Both clients send configured release and update IDs and non-production environments on every event, including timings.
- The device client adds `$session_start: true` to the first event queued in each session.
- Both clients warn and drop reserved properties while keeping the event, and reject `Track` calls for `$group_set`.
- The server client and its contexts add `Recover` for panics. It reports them with `$handled` and `$fatal` false and re-panics.
- The device client adds `Time` and `TimeEnd` for timings, `Screen` for `$screen_name` on error reports, `RouteName` for paths and `Recover` for panics.
- The device client accepts `WithPerformance` and `WithPerformanceSampleRate`.
- The server client supports contract 1.3 timings with `Time` and `End`.
- Both clients warn and refuse reserved performance event names in `Track`.
- Error reports now set `$mechanism` to `exception`. Frames omit `column` instead of sending 0.

## 0.1.0 (2026-12-21)

This first release implements duckpanel contract 1.2.

- Both clients use the hosted endpoint by default. A custom HTTP or HTTPS endpoint can include a path prefix. An invalid endpoint triggers a warning and leaves the client uninitialised.
- The device client persists queued events in a journal before each Track call returns and groups writes into snapshots about 100 ms apart.
- The device client supports identity, user properties, opt-out, event lifetimes and manual error capture with optional context.
- The server client keeps events in memory and supports request contexts, explicit event times and bounded shutdown.
- Both clients batch events, compress payloads with gzip and retry failed deliveries.
