# CLI send workflow

Airlink's transfer engine owns outgoing requests, assigns transfer IDs, and collects missing inputs through app-level events. The Bubble Tea client submits send commands and renders the prompts requested by the engine.

## Command

```text
transfer send [--peer-id <id>] [--peer-addr <address>] [<file>]
```

Every argument after `transfer send` is optional. The Go `flag` parser currently requires flags to precede the positional file argument. A standalone `--` marks the end of flags.

The CLI passes the supplied values to `node.SendFile()` asynchronously. A complete request proceeds directly to connection setup. An incomplete request receives a transfer ID and waits for the missing input.

## Architecture

Follow Bubble Tea's Elm Architecture. The application model owns global UI state, `Update()` handles messages and state transitions, and the view renders the current state. Use `tea.Cmd` for filesystem and network operations that could block the UI.

| Package | Responsibility |
| --- | --- |
| `clients/cli/commands` | Parse command input into `TransferSendMsg` |
| `clients/cli/workflows/transfer` | Submit sends, render engine input requests through page state, and forward selections and cancellation |
| `clients/cli/app` | Own application state, route messages, apply workflow results, and manage navigation |
| `clients/cli/views/sections` | Render persistent regions and host the active page |
| `clients/cli/views/pages/transfers` | Render send prompts from the current page state |
| `clients/cli/components` | Provide reusable interactive UI components |
| `clients/cli/views` | Compose the terminal layout |
| `internal/node` | Expose transfer APIs and emit app-level events |
| `internal/transfer` | Own send requests, input collection, transfer IDs, cancellation, and execution |

## Send input pages

The engine requests missing fields in file path, peer address, then peer ID order.

- `RequestSendFilePath` opens the file picker. Selecting a file submits its absolute path with `SubmitSendFilePath`.
- `RequestSendPeerAddr` and `RequestSendPeerId` open the discovered peers picker. The event includes the selected file and any supplied recipient field. Selecting a peer submits both address and ID using `SubmitSendPeer`, so one selection provides both missing fields. The engine checks that the selection matches any existing recipient information.
- Backspace on the recipient picker reopens the file picker at the selected file. The CLI submits the replacement path through `UpdateSendFilePath` and returns to recipient selection using the same transfer ID.

Skipped prompts require no client bookkeeping. Each prompt is associated with the engine transfer ID and expires when its `Done` channel closes.

## Data flow

```mermaid
flowchart TD
    A[Command input] --> B[TransferSendMsg]
    B --> C[Schedule node.SendFile]
    C --> D[Engine owns send request]
    D --> E{Missing input?}
    E -->|Yes| F[App-level request event with transfer ID]
    F --> G[Show file or recipient picker]
    G --> H[Submit input to node using transfer ID]
    H --> E
    E -->|No| I[Engine connects and transfers file]
    I --> J[transfer.finished event]
```

The CLI forwards the node's send request events to Bubble Tea. The visible page stores the transfer ID, the information needed to render that prompt, and its picker instances. Stale picker messages are ignored when the corresponding picker has been replaced, and expired prompts cannot submit input.

The engine retains independent incomplete sends when a new command is submitted. The CLI currently shows one send prompt at a time. Draft listing and navigation remain planned.

## Cancellation

Press `Ctrl+X` while the Transfers page is focused to invoke `CancelSend` using its engine transfer ID. The engine handles cancellation even while waiting for an input. A fully specified command can still be canceled from the page while connection setup is returning its transfer ID. The client remembers that cancellation only until the initial call returns.

Successful cancellation clears the visible prompt and returns focus to the command input. `Ctrl+C` remains the quit shortcut.

Engine completion events invalidate the corresponding visible prompt. Shared lifecycle status reporting and transfer history remain planned.
