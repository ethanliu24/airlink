# airlink
Share files across machines locally

## Dependencies
- [Go 1.26.5](https://go.dev/doc/install)
- [Protobuf](https://protobuf.dev/downloads/)
    - Mac homebrew: `brew install protobuf`
    - Linux: `sudo apt-get install -y protobuf-compiler`
    - Windows: [Precompiled binary](https://github.com/protocolbuffers/protobuf/releases)

## Private key storage

- `AIRLINK_KEY_STORE=keyring` (default on macOS, Windows and Linux). Linux requires Secret Service.
- `AIRLINK_KEY_STORE=file` (default on other platforms). For headless setups, set this on every launch.

Stores the key unencrypted in `private_key.pem`.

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
