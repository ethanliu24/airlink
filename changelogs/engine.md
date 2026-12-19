# ⚙️ Engine Changelog

## 🚧 Unreleased

### ✨ Features

#### 🌐 Node and Discovery

- Create and manage P2P nodes.
- Discover, advertise, and track nearby peers using mDNS.
- Support network visibility settings.
- Expose node APIs for settings, peer discovery, and transfer decisions.
- Clean up active transfers, connections, and discovery on node shutdown.
- Wait for transfer and discovery workers before releasing the node's UDP socket.

#### 🔐 Identity and Security

- Generate and persist cryptographic node identities.
- Store private keys in the system keyring or a local PEM file.
- Authenticate peers and verify key continuity.
- Manage trusted peers and remember trust after successful transfers.

#### 📦 File Transfers

- Send and receive files over QUIC.
- Support automatic acceptance of transfers from trusted peers.
- Request user approval for incoming transfers.
- Allow users to select a download destination or use a default directory.
- Handle duplicate destination files through configurable policies.
- Stage received files and commit them after successful writes.
- Validate transfer data against the advertised file size.
- Verify file integrity with SHA-256 and confirm successful destination commits to the sender.
- Include file metadata and filesystem creation timestamps in transfer requests.
- Support concurrent transfers with independent transfer IDs.
- Expose transfer progress and final outcomes through application events.
- Support cancellation and timeouts for transfers.
- Close outgoing connections when transfers finish.

#### 🛠️ Protocol and Configuration

- Validate discovery, peer authentication, and transfer protocol versions.
- Include engine name and version in transfer requests.
- Persist and validate node settings and profile documents.

#### 🔍 Diagnostics

- Provide structured per-node diagnostic logging and runtime failure reporting.
