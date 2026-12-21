package main

import (
	"airlink/internal/documents"
	"airlink/internal/metadata"
	"airlink/internal/node"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
)

const LOCAL_IP string = "127.0.0.1"
const PORT_1 int = 1111
const PORT_2 int = 2222

func checkIdentity(dir string, backend documents.KeyStore) error {
	fmt.Printf("Backend: %s\nProfile directory: %s\n", backend, dir)

	profile, identity, err := node.LoadOrCreateIdentityIn(dir, backend)
	if err != nil {
		return err
	}

	fmt.Printf("Node ID: %s\nFingerprint: %x\n", profile.NodeId, identity.Fingerprint())

	reopened, restored, err := node.LoadOrCreateIdentityIn(dir, backend)
	if err != nil {
		return err
	}

	if *profile != *reopened || identity.Fingerprint() != restored.Fingerprint() {
		return fmt.Errorf("profile or fingerprint changed after reopening")
	}

	fmt.Println("PASS: profile and fingerprint survived reload")
	return nil
}

func writeIdentityRecovery(w io.Writer, err error) bool {
	var incomplete *node.IncompleteIdentityError
	if !errors.As(err, &incomplete) {
		return false
	}

	switch incomplete.Missing {
	case node.IdentityPrivateKey:
		fmt.Fprintf(w, "The original private key is missing from the %q backend.\n", incomplete.Backend)
		fmt.Fprintf(w, "Check %s and any --identity override, then restore the original private key to the correct backend.\n", metadata.KeyStoreEnvVar)
	case node.IdentityProfile:
		fmt.Fprintf(w, "The node profile is missing. Restore %s from a backup of this device's profile.\n", metadata.IdentityDocumentName)
	default:
		return false
	}

	fmt.Fprintln(w, "After restoring it, run the command again. With a fresh identity, peers will need to trust this device again.")

	return true
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("airlink-test", flag.ContinueOnError)
	flags.SetOutput(os.Stdout)
	isSender := flags.Bool("sender", false, "run sender (true) or receiver (false)")
	identity := flags.String("identity", "", "file or keyring. Without --sender, only check persistence")
	logLevel := flags.String("log-level", "info", "debug, info, warn, error, or off")
	logFormat := flags.String("log-format", "text", "text or json")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}

		return 1
	}

	logger, err := newHarnessLogger(os.Stderr, *logLevel, *logFormat)
	if err != nil {
		fmt.Fprintln(os.Stdout, err)
		return 1
	}

	roleSet := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "sender" {
			roleSet = true
		}
	})

	config, err := os.UserConfigDir()
	if err != nil {
		fmt.Fprintln(os.Stdout, "Could not find the user configuration directory. Check your home or application data directory.")
		return 1
	}

	backend := documents.KeyStore(*identity)
	if backend == "" {
		backend = documents.KeyStore(os.Getenv(metadata.KeyStoreEnvVar))
	}

	if backend == "" {
		backend = documents.DefaultKeyStore()
	}

	if backend != documents.KeyStoreFile && backend != documents.KeyStoreKeyring {
		fmt.Fprintln(os.Stdout, "Choose file or keyring for --identity or AIRLINK_KEY_STORE.")
		return 1
	}

	root := filepath.Join(config, "airlink-test")
	if *identity != "" && !roleSet {
		if err := checkIdentity(filepath.Join(root, string(backend)), backend); err != nil {
			writeNodeSetupError(os.Stdout, err)
			return 1
		}

		return 0
	}

	role, port := "receiver", PORT_2
	if *isSender {
		role, port = "sender", PORT_1
	}

	// quic-go's buffer warning bypasses slog. Keep it out of JSON and off mode.
	if *logFormat == "json" || *logLevel == "off" {
		if err := os.Setenv("QUIC_GO_DISABLE_RECEIVE_BUFFER_WARNING", "true"); err != nil {
			fmt.Fprintln(os.Stdout, "Could not configure QUIC diagnostics for the harness.")
			return 1
		}
	}

	dir := filepath.Join(root, role, string(backend))
	p2pNode, err := node.NewP2PNode(node.NodeOptions{
		IP:         LOCAL_IP,
		Port:       port,
		ProfileDir: dir,
		KeyStore:   backend,
		Logger:     logger,
	})
	if err != nil {
		writeNodeSetupError(os.Stdout, err)
		return 1
	}

	defer p2pNode.Cleanup()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	inputDevice, outputDevice := consoleDevices()
	out := os.Stdout
	if terminal, err := os.OpenFile(outputDevice, os.O_WRONLY, 0); err == nil {
		defer terminal.Close()
		out = terminal
	}

	console := newPromptConsole(out, os.Stdout)
	if err := p2pNode.RegisterEventHandler(console.eventHandler(p2pNode)); err != nil {
		fmt.Fprintln(os.Stdout, "Could not register the transfer handler.")
		return 1
	}

	if err := p2pNode.Start(); err != nil {
		fmt.Fprintln(os.Stdout, "Could not start receiving or peer discovery. Check that the local ports are available and try again.")
		return 1
	}

	var fallbackInput io.ReadCloser
	if terminal, err := os.Open(inputDevice); err == nil {
		fallbackInput = terminal
	}

	fmt.Printf("%s listening on %s\nProfile directory: %s\nNode ID: %s\n", role, p2pNode.LocalAddr(), dir, p2pNode.NodeID())
	if err := console.run(ctx, os.Stdin, fallbackInput, p2pNode, *isSender); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stdout, "Could not read terminal input.")
		return 1
	}

	return 0
}

func newHarnessLogger(out io.Writer, level, format string) (*slog.Logger, error) {
	if format != "text" && format != "json" {
		return nil, errors.New("Choose text or json for --log-format.")
	}

	var options slog.HandlerOptions
	switch level {
	case "debug":
		options.Level = slog.LevelDebug
	case "info":
		options.Level = slog.LevelInfo
	case "warn":
		options.Level = slog.LevelWarn
	case "error":
		options.Level = slog.LevelError
	case "off":
		return slog.New(slog.DiscardHandler), nil
	default:
		return nil, errors.New("Choose debug, info, warn, error, or off for --log-level.")
	}

	if format == "json" {
		return slog.New(slog.NewJSONHandler(out, &options)), nil
	}

	return slog.New(slog.NewTextHandler(out, &options)), nil
}

func writeNodeSetupError(w io.Writer, err error) {
	if writeIdentityRecovery(w, err) {
		return
	}

	if opErr, ok := errors.AsType[*net.OpError](err); ok && opErr.Op == "listen" {
		fmt.Fprintln(w, "Could not bind the local UDP port. Check for another harness process and try again.")
		return
	}

	var addrErr *net.AddrError
	var dnsErr *net.DNSError
	if errors.As(err, &addrErr) || errors.As(err, &dnsErr) {
		fmt.Fprintln(w, "Could not resolve the local UDP address.")
		return
	}

	fmt.Fprintln(w, "Could not load the node profile. Check the selected private key backend and profile files.")
}
