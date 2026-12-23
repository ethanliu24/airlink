# CLI send workflow

This design records the interactive send workflow for Airlink's Bubble Tea client. The CLI assigns workflow IDs, preserves incomplete requests as in-memory drafts, collects missing inputs, and calls the node asynchronously. Draft navigation and engine transfer status reporting are planned.

## Command

```text
transfer send [--peer-id <id>] [--peer-addr <address>] [<file>]
```

Every argument after `transfer send` is optional. The Go `flag` parser currently requires flags to precede the positional file argument. A standalone `--` marks the end of flags.

A complete command starts the send immediately. An incomplete command becomes a pending request. The UI collects the remaining information when the user chooses to continue it.

## Architecture

Follow Bubble Tea's Elm Architecture. The application model owns global state, `Update()` handles messages and state transitions, and the view renders the current state. Use `tea.Cmd` for filesystem and network operations that could block the UI.

| Package | Responsibility |
| --- | --- |
| `clients/cli/commands` | Parse command input into `TransferSendMsg` |
| `clients/cli/workflows/transfer` | Own workflow state, resolve missing inputs, process transfer messages, and schedule send and cancel operations |
| `clients/cli/app` | Own application state, route messages, apply workflow results, and manage navigation |
| `clients/cli/views/sections` | Render persistent regions and host the active page |
| `clients/cli/views/pages/transfers` | Render the existing send prompts from workflow page state |
| `clients/cli/components` | Provide reusable interactive UI components |
| `clients/cli/views` | Compose the terminal layout |
| `internal/node` | Start file transfers and emit engine events |

The page only needs the workflow ID, the requested field, and any data needed for the prompt. It emits a typed message when the user submits a value. The transfer workflow model looks up the corresponding workflow and updates its request.

## Send input pages

The interactive send workflow has two input pages.

- **File picker** lets the user choose a source file and supplies its absolute path to `TransferSendMsg.AbsPath`.
- **Discovered peers** lists detected peers and lets the user select a recipient. Selecting a peer supplies both `TransferSendMsg.PeerId` and `TransferSendMsg.PeerAddr` from the same discovery record.

Skip the file picker when a file path was supplied in the command. Skip the peer selection page when both peer fields were supplied. When either peer field is missing, the peer selection page can complete the recipient information in a single action. If a peer field was already supplied, the selection must be consistent with that value or the user must explicitly change the recipient.

Both pages emit messages carrying the workflow ID so selections are applied to the correct draft. The model reruns missing-field resolution after each response and starts the transfer once the request is complete.

## Workflow state and identity

Each submitted send command creates a distinct CLI workflow, even when another workflow is waiting for input. Assign a unique workflow ID when the request is first accepted. Use that ID throughout the workflow's lifetime.

An illustrative state definition is shown below. Names and types may be refined during implementation.

```go
type SendWorkflow struct {
    ID              workflows.WorkflowId
    Request         commands.TransferSendMsg
    TransferID      engineTransfer.TransferId
    CancelRequested bool
}
```

The transfer workflow model owns a map of workflow IDs to workflow state. The transfer page state tracks the workflow ID for the visible prompt.

```go
Workflows  map[workflows.WorkflowId]*SendWorkflow
WorkflowId workflows.WorkflowId
```

Keep these drafts in memory initially. The transfers section can provide a list of drafts and active transfers with actions to resume or discard drafts.

The CLI workflow ID exists before a file transfer begins. The engine generates its own transfer ID when `node.SendFile()` succeeds. Associate the two IDs so the CLI can target cancellation. Missing inputs are derived from the request. The CLI does not maintain transfer lifecycle statuses. Eventually, the engine should expose authoritative transfer status for all clients to consume.

## Multiple workflows and navigation

Submitting a new send command while a prompt is open creates a new workflow. Preserve the previous request and all information already supplied. Moving away from a prompt saves the request as a draft. Opening a draft restores its next missing field.

| User action | Workflow A | Workflow B |
| --- | --- | --- |
| Submit `transfer send` | Awaiting file path | |
| Navigate away and submit another send | Draft | Awaiting peer ID |
| Complete workflow B | Draft | Submitted to engine |
| Resume workflow A | Awaiting file path | Engine-owned transfer |

Only the visible prompt needs to be active. Other workflows can remain drafts or continue sending independently.

## Data flow

```mermaid
flowchart TD
    A[Command input] --> B[TransferSendMsg]
    B --> C[Model.Update creates workflow]
    C --> D{Missing required input?}
    D -->|Yes| E[Render prompt for workflow ID]
    E --> F[User submits field]
    F --> G[Typed input message with workflow ID]
    G --> H[Model.Update merges field]
    H --> D
    D -->|No| I[Schedule tea.Cmd and close input step]
    I --> J[Validate request and call node.SendFile]
    J --> K[SendResultMsg with workflow ID]
    K --> L[Model.Update records result]
```

Resolve missing fields in a predictable order. The current send workflow checks the file path, peer ID, then peer address. Both missing peer fields lead to the same discovered peers page, which supplies the recipient's ID and address together.

Checking which fields are empty is synchronous and inexpensive. The workflow model can do this through a helper before scheduling work. Only schedule validation and send setup once the required inputs are present. Keep the final required-field checks in the send workflow as well.

## Message routing

Include the workflow ID in each message associated with an existing request. For example:

```go
type FileSelectedMsg struct {
    WorkflowId string
    Path       string
}

type SendResultMsg struct {
    WorkflowId string
    ID         engineTransfer.TransferId
    Err        error
}
```

Peer selection, address submission, resume, and discard messages will follow the same pattern. `SendResultMsg` carries the workflow ID, engine transfer ID, and error. The workflow model uses the workflow ID to locate the original request and apply the result.

- Resolve the workflow using the message's ID, even when a different workflow is visible.
- Process input only if that workflow is waiting for the corresponding field. Ignore stale responses from prompts that have been replaced or discarded.
- Close the input step before scheduling send setup to prevent duplicate submissions.
- Pass a copy of the request into the asynchronous command. Apply results to shared state only within `Update()`.
- Future engine status reporting should use the engine transfer ID. A successful call to `SendFile()` only establishes the transfer ID.

## Cancellation

Press `Ctrl+X` while the Transfers page is focused to discard an incomplete request or request cancellation of its submitted send. `Ctrl+C` remains the quit shortcut.

- If input is missing, discard the draft without calling the engine.
- If setup has been submitted and the engine transfer ID is still unavailable, remember the cancellation request until setup returns.
- If the engine transfer ID is available, call `node.CancelSend()` with that ID.

The cancellation request clears the visible prompt and returns focus to the command view. A setup failure removes the workflow and reports an error unless the user already canceled it. Transfer progress, completion, and other lifecycle outcomes belong to the engine and will be exposed to clients in a future implementation.

## Implementation sequence

1. Introduce CLI workflow IDs and the workflow registry. Implemented.
2. Separate missing-field resolution from asynchronous send setup. Implemented.
3. Create prompts and typed responses carrying the workflow ID. Implemented.
4. Add draft listing, resumption, and discard behavior in the transfers section.
5. Associate engine transfer IDs with CLI workflow IDs and support cancellation. Implemented. Add shared engine lifecycle reporting later.
6. Test interleaved input, out-of-order send results, navigation, stale messages, and duplicate submissions.

The underlying send path remains the same for complete commands and interactively completed drafts.
