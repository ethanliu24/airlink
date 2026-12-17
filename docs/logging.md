# Logging and reporting

| Kind | When to use it | How |
| --- | --- | --- |
| Returned error | A caller is waiting for a result, such as startup or send setup | Wrap the cause with `%w`. Callers use `errors.Is` or `errors.As`. |
| Internal node event | A worker needs the node to coordinate the next step | Emit through the node event manager. A receive completion lets the node save peer trust and publish the outcome. |
| App event | The app needs to react to a prompt, a transfer outcome, or a runtime warning | Subscribe with `RegisterEventHandler`. Use `transfer.finished` for final transfer status. |
| User feedback | Someone needs a status, a decision prompt, or recovery steps | The CLI or GUI renders returned errors and app events in its own wording. |
| Diagnostic log | A developer needs context to troubleshoot | Use the injected `slog.Logger`. |

A missing source file returns an error from `SendFile`. A registered send returns a local ID and later publishes `transfer.finished` with that ID. The app displays the outcome even with logging off.

## Log levels

| Level | Use it for |
| --- | --- |
| Debug | Expected disconnects, shutdown, and rejected handshakes |
| Info | Startup, discovery recovery, successful transfers, and declines |
| Warn | Recoverable failures, transfer timeouts, and changed peer trust |
| Error | A service becoming unavailable or a required event failing to reach the app |

## `internal/logging` API

Apps supply a `*slog.Logger` through `node.NodeOptions.Logger`. Node construction sets up the loggers that workers use.

```go
func Node(logger *slog.Logger) *slog.Logger
func Component(logger *slog.Logger, name string) *slog.Logger
func Failure(logger *slog.Logger, level slog.Level, message, op, code string, err error, fields ...slog.Attr)
```

- `Node` adds a process-local `node` label. Call it once per node.
- `Component` adds a `component` field to the parent logger. Call it when setting up a component. Both it and `Node` use `slog.Default()` if the input logger is nil.
- `Failure` logs at the given level. Pass a component logger, a constant message, a stable operation and failure code, and the original error. The helper records a safe `cause_type`. Pass extra fields as `slog.Attr` values.

## Writing diagnostic logs

```go
logger.Info("Peer discovery recovered", "op", "poll")

logging.Failure(logger, slog.LevelWarn, "Peer discovery failed", "poll", "discovery_poll_failed", err)
```

Include `op` on each record. Keep raw errors, file paths, addresses, peer IDs, and key material out of log fields. Transfer summaries use the local `transfer_id`, `direction`, and `outcome`, with `warning_code` when applicable.

When a failure needs a log, the component that owns it logs it once.

See the [local transfer harness guide](local-transfer-harness.md#diagnostics) for CLI flags and examples.
