# Local transfer harness

Run these in separate terminals from the repository root.

```sh
go run ./cmd/test --sender=false --identity=file
go run ./cmd/test --sender=true --identity=file
```

At the sender, enter `cmd/test/file.txt`, `127.0.0.1:2222`, and the node ID printed by the receiver. Accept or decline in the receiver terminal. For an accepted transfer, enter a destination path. To cancel an active send, enter `cancel <transfer ID>` using the ID printed when the send starts. Each role prints a final status for its local transfer ID. The sender listens on port `1111`. Enter `q` at the idle prompt or press Ctrl+C to stop either role.

## Diagnostics

The harness writes text logs to stderr at `info` level. Prompts use the terminal when available. Command output and transfer statuses use stdout, so they remain visible with logging off.

```sh
go run ./cmd/test --sender=false --identity=file --log-level=debug --log-format=json 2>receiver.jsonl
go run ./cmd/test --sender=true --identity=file --log-level=off
```

Use `--log-level` to choose `debug`, `info`, `warn`, `error`, or `off`. See the [logging and reporting guide](logging.md) for what each level means and how to log from Go.

Leave `QUIC_GO_LOG_LEVEL` unset when capturing JSON. quic-go's own tracing uses a separate logger. Airlink scopes mDNS output locally, and the harness suppresses quic-go's plain-text buffer warning in JSON and off modes.

## Identity recovery

Run `go run ./cmd/test --identity=file` to check that a file-backed identity survives reopening. The command prints the profile directory. The sender and receiver each use their own profile directory.

- If the private key is missing, check `AIRLINK_KEY_STORE` and any `--identity` override. Restore the original key to the selected backend and rerun the command.
- If the profile is missing, restore the original `identity.json` and rerun the command. With a fresh identity, peers will need to trust the device again.
- If a receipt succeeds and the trust save fails, the received file is already in place. The receiver may ask about peer trust on a later transfer.
