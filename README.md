# airlink
Share files across machines locally

## Dependencies
- [Go 1.26.5](https://go.dev/doc/install)
- [Protobuf](https://protobuf.dev/downloads/)
    - Mac homebrew: `brew install protobuf`
    - Linux: `sudo apt-get install -y protobuf-compiler`
    - Windows: [Precompiled binary](https://github.com/protocolbuffers/protobuf/releases)

## Compile proto files

Stay at project root and run: `protoc --go_out=. --go_opt=paths=source_relative <path-to-.proto>`

## Format codebase

Keep Go file linting clean and consistent: `go fmt ./...`

## Testing

```
$ go test ./...

# for testing race conditions
$ go test -race ./...
```

## Node identity storage

Startup still generates a fresh ID and key. The node opens a
`security.PrivateKeyStore` with `security.OpenPrivateKeyStore(dir, backend)`.
Opening the documents doesn't read or save a key. The public profile stays
in `identity.json`.

- macOS, Windows and Linux default to `AIRLINK_KEY_STORE=keyring` using
  [go-keyring](https://github.com/zalando/go-keyring/tree/v0.2.9).
  This requires macOS Keychain and `/usr/bin/security`, Windows Credential
  Manager, or a Linux session bus with an accessible Secret Service collection.
  A locked store may prompt. Errors never trigger a switch to a file.
- The service is `Airlink`. The account is `identity-` followed by the lowercase
  hex SHA-256 of the cleaned, absolute Airlink config directory path
  (`os.UserConfigDir()` joined with `airlink`). Moving the profile changes
  the lookup. The value is base64 of Go's PKCS#8 DER for the P-256 key.
- For headless use, set `AIRLINK_KEY_STORE=file` on **every launch**.
  Other platforms default to this backend. It stores one unencrypted
  `PRIVATE KEY` block in `private_key.pem` beside the profile. The writer
  requests 0600 for files and 0700 for new directories on Unix. Windows
  access depends on inherited ACLs. Keep the same backend across restarts.
  Switching does not migrate or copy keys.

In `newP2PNode`, only after confirming a new profile, save the generated
key before writing the profile or advertising the node.

```go
identity, err := security.GenerateIdentity()
if err != nil {
    return nil, err
}
if err := documents.privateKey.Save(identity); err != nil {
    return nil, err
}
```

For a returning profile, use `identity, err := documents.privateKey.Load()`
in place of generation. Check the error before using `identity.TLSConfig()`
or `identity.Fingerprint()`. Loading issues a fresh in-memory certificate
with the same public key. Profiles created before key persistence may have
no key. Treat `security.ErrPrivateKeyNotFound` as a recovery decision, never as proof
of first run. A key without a profile also needs recovery.

Save refuses existing entries. Native writes use a temporary, empty
`private_key.lock` directory to serialize Airlink writers for the same
profile. Other keyring clients do not honor this lock. After an interruption,
stop all writers before removing a stale empty lock directory. Check for a
saved key before retrying, since the key and public profile are separate writes.
