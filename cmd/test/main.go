package main

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/node"
	"airlink/internal/transfer"
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const LOCAL_IP string = "127.0.0.1"
const PORT_1 int = 1111
const PORT_2 int = 2222

func printToTerminal(format string, a ...any) {
	// Determine the system-specific standard console device
	ttyDevice := "/dev/tty"
	if runtime.GOOS == "windows" {
		ttyDevice = "CON"
	}

	// Open the terminal device for writing
	f, err := os.OpenFile(ttyDevice, os.O_WRONLY, 0)
	if err != nil {
		// Fallback to stderr if opening the specific TTY device fails
		fmt.Fprintf(os.Stderr, format, a...)
		return
	}
	defer f.Close()

	fmt.Fprintf(f, format, a...)
}

func eventHandler(node *node.P2PNode) event.EventHandlerFunc {
	return func(e event.Event) error {
		switch e.Name() {
		case transfer.RequestTransferAcceptanceEvtName:
			payload := e.Payload().(*transfer.RequestTransferAcceptancePayload)
			scanner := bufio.NewScanner(os.Stdin)

			printToTerminal("Accept transfer? [y]es, [n]o, accept and [t]rust: ")
			if scanner.Scan() {
				input := strings.TrimSpace(scanner.Text())

				decision := transfer.TransferDecline
				switch strings.ToLower(input) {
				case "y", "yes", "1":
					decision = transfer.TransferAccept
				case "t", "trust":
					decision = transfer.TransferAcceptAndTrust
				}

				err := node.SubmitTransferAcceptDecision(payload.TransferId, decision)
				if err != nil {
					return err
				}
			}
		case transfer.RequestDownloadDestinationEvtName:
			payload := e.Payload().(*transfer.RequestDownloadDestinationPayload)
			scanner := bufio.NewScanner(os.Stdin)

			printToTerminal("Enter destination: ")
			if scanner.Scan() {
				input := strings.TrimSpace(scanner.Text())

				destination, err := filepath.Abs(input)
				if err != nil {
					return err
				}

				err = node.SubmitDownloadDestination(payload.TransferId, destination)
				if err != nil {
					return err
				}
			}
		case transfer.ReceiveDuplicateFileNameEvtName:
			payload := e.Payload().(*transfer.ReceiveDuplicateFileNamePayload)
			scanner := bufio.NewScanner(os.Stdin)

			printToTerminal(
				"Destination already exists - resolve? [%s/%s/%s] ",
				file.WriteCommitRaise,
				file.WriteCommitReplace,
				file.WriteCommitAbort,
			)

			if scanner.Scan() {
				input := strings.TrimSpace(scanner.Text())

				mode, err := file.ParseWriteCommitMode(input)
				if err != nil {
					return err
				}

				err = node.SubmitDuplicatedDestinationHandling(payload.TransferId, mode)
				if err != nil {
					return err
				}
			}
		case transfer.TransferTimedOutEvtName:
			payload := e.Payload().(*transfer.TransferTimedOutPayload)
			printToTerminal("Transfer timed out - message: %s, id: %s\n", payload.Message, payload.TransferId)
		default:
			return fmt.Errorf("unrecognized event name for node: %s", e.Name())
		}

		return nil
	}
}

func startSender(p2pNode *node.P2PNode) {
	p2pNode.StartPeerDiscovery(1 * time.Second)
	defer p2pNode.StopPeerDiscovery()

	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()

		fmt.Println("Peers: ")
		for range ticker.C {
			for _, record := range p2pNode.GetPeers() {
				peer := record.Peer
				fmt.Printf(
					"| %s: %s | ID: %s | First seen: %s | Last seen: %s |\n",
					peer.Name,
					peer.Address,
					peer.Id,
					record.FirstSeenAt,
					record.LastSeenAt,
				)
			}
		}
	}()

	for {
		printToTerminal("Enter file path: ")
		reader := bufio.NewReader(os.Stdin)
		input, _ := reader.ReadString('\n')
		userInput := strings.TrimSpace(input)

		switch userInput {
		case "q", "quit", "exit":
			os.Exit(0)
		}

		printToTerminal("Enter peer IP:PORT: ")
		input, _ = reader.ReadString('\n')
		receiverAddr, err := net.ResolveUDPAddr("udp", strings.TrimSpace(input))
		if err != nil {
			fmt.Printf("Invalid peer address: %v\n", err)
			continue
		}

		printToTerminal("Enter expected peer ID: ")
		input, _ = reader.ReadString('\n')
		err = p2pNode.SendFile(strings.TrimSpace(input), receiverAddr, userInput)
		if err != nil {
			fmt.Printf("send file err: %v\n", err)
			continue
		}
	}
}

func startReceiver() {
	select {}
}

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
// go run cmd/test/main.go --sender=false > tmp/listener.txt --identity=file
// go run cmd/test/main.go --sender=true > tmp/sender.txt 2> >(grep -v "mdns:") --identity=file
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

	err = node.RegisterEventHandler(eventHandler(node))
	if err != nil {
		return fmt.Errorf("node event handler registration failed: %w", err)
	}

	err = node.Start()
	if err != nil {
		return fmt.Errorf("node listen failed: %w", err)
	}

	fmt.Printf("%s listening on %s\nProfile directory: %s\nNode ID: %s\n", role, listeningAddr, dir, node.NodeID())
	if *isSender {
		startSender(node)
	} else {
		startReceiver()
	}

	return nil
}
