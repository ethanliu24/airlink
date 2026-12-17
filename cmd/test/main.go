package main

import (
	"airlink/internal/metadata"
	"airlink/internal/node"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
)

const LOCAL_IP string = "127.0.0.1"
const PORT_1 int = 1111
const PORT_2 int = 2222

func checkIdentity(dir, backend string) error {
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

// Run the commands in two terminals:
// go run ./cmd/test --sender=false > tmp/listener.txt --identity=file
// go run ./cmd/test --sender=true > tmp/sender.txt 2> >(grep -v "mdns:") --identity=file
// source: cmd/test/file.txt
// destination: tmp/file.txt
//
// Check node identity: go run cmd/test --identity=[keyring,file]
func main() {
	if err := run(); err != nil {
		if !writeIdentityRecovery(os.Stderr, err) {
			log.Print(err)
		}

		os.Exit(1)
	}
}

func run() error {
	isSender := flag.Bool("sender", false, "run sender (true) or receiver (false)")
	identity := flag.String("identity", "", "file or keyring. Without --sender, only check persistence")
	flag.Parse()

	roleSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "sender" {
			roleSet = true
		}
	})

	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}

	backend := *identity
	if backend == "" {
		backend = os.Getenv(metadata.KeyStoreEnvVar)
	}

	if backend == "" {
		backend = node.DefaultKeyStore()
	}

	if backend != "file" && backend != "keyring" {
		return errors.New("use file or keyring for identity storage")
	}

	root := filepath.Join(config, "airlink-test")
	if *identity != "" && !roleSet {
		return checkIdentity(filepath.Join(root, backend), backend)
	}

	role, port := "receiver", PORT_2
	if *isSender {
		role, port = "sender", PORT_1
	}

	listeningAddr, err := node.CreateUDPAddress(LOCAL_IP, port)
	if err != nil {
		return err
	}

	dir := filepath.Join(root, role, backend)
	node, err := node.NewP2PNodeIn(listeningAddr, dir, backend)
	if err != nil {
		return fmt.Errorf("node creation failed: %w", err)
	}

	defer node.Cleanup()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	inputDevice, outputDevice := consoleDevices()
	var fallbackInput io.ReadCloser
	if terminal, err := os.Open(inputDevice); err == nil {
		fallbackInput = terminal
	}

	out := os.Stderr
	if terminal, err := os.OpenFile(outputDevice, os.O_WRONLY, 0); err == nil {
		defer terminal.Close()
		out = terminal
	}

	console := newPromptConsole(out, os.Stdout)
	err = node.RegisterEventHandler(console.eventHandler(node))
	if err != nil {
		return fmt.Errorf("node event handler registration failed: %w", err)
	}

	err = node.Start()
	if err != nil {
		return fmt.Errorf("node listen failed: %w", err)
	}

	fmt.Printf("%s listening on %s\nProfile directory: %s\nNode ID: %s\n", role, listeningAddr, dir, node.NodeID())
	console.run(ctx, os.Stdin, fallbackInput, node, *isSender)

	return nil
}
