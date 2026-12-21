# Node lifecycle

Create a node with `node.NewP2PNode`, register its app event handler, then call `Start` before sending files. `Start` starts the receiver and event managers and applies the configured network visibility.

Pass the local IP or hostname and UDP port through `node.NodeOptions.IP` and `node.NodeOptions.Port`. An empty IP binds all available interfaces, and port `0` lets the OS allocate the port. `LocalAddr()` returns the actual bound address.

Call `Cleanup` when the client exits. Cleanup is safe to call repeatedly or concurrently. A closed node is single-use. Construct a new node to start again, using the same profile directory to keep its identity and settings.

## Resource ownership

| Owner | Resources |
| --- | --- |
| Node | UDP socket, QUIC transport, app and node event managers, peer discovery workers and send setup workers |
| Sender | Outgoing QUIC connections and authentication streams |
| Receiver | QUIC listener, incoming connections, authentication streams and stream admission workers |
| Transfer manager | Admitted send and receive workers, transfer contexts, data streams and source or staging files |

A successful outgoing transfer closes its connection after receiving the destination commit receipt. Failed and canceled transfers close their connections during worker completion. The receiver removes incoming connections when they close.

## Shutdown order

1. Mark the node closed to new operations and cancel event publication, transfers and peer discovery.
2. Stop the sender, receiver and discovery services, closing the listener and active connections.
3. Wait for node and transfer workers, then stop the event managers.
4. Close the QUIC transport and its UDP socket.

Canceled receives abort staging files before the destination is committed. A completed destination commit remains on disk. App event handlers must return promptly. Clients invoke `Cleanup` outside event handlers.
