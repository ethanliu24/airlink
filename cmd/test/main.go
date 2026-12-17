package main

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/node"
	"airlink/internal/transfer"
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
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
					"| %s: %s | First seen: %s | Last seen: %s |\n",
					peer.Name,
					peer.Address,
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
		peerInput := strings.TrimSpace(input)
		parts := strings.Split(peerInput, ":")
		ip := parts[0]
		port, err := strconv.Atoi(parts[1])
		if err != nil {
			fmt.Printf("port parse err: %v\n", err)
			continue
		}

		receiverAddr, err := node.CreateUDPAddress(ip, port)
		if err != nil {
			fmt.Printf("receive upd addres creation err: %v\n", err)
			continue
		}

		err = p2pNode.SendFile(receiverAddr, userInput)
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

// Run the commands in two terminals:
// go run cmd/test/main.go --sender=false > tmp/listener.txt --identity=file
// go run cmd/test/main.go --sender=true > tmp/sender.txt 2> >(grep -v "mdns:") --identity=file
// source: cmd/test/file.txt
// destination: tmp/file.txt
//
// Check node identity: go run cmd/test --identity=[keyring,file]
func main() {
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
		log.Fatal(err)
	}

	backend := *identity
	if backend == "" {
		backend = os.Getenv("AIRLINK_KEY_STORE")
	}

	if backend == "" {
		backend = node.DefaultKeyStore()
	}

	if backend != "file" && backend != "keyring" {
		log.Fatal("use file or keyring for identity storage")
	}

	root := filepath.Join(config, "airlink-test")
	if *identity != "" && !roleSet {
		if err := checkIdentity(filepath.Join(root, backend), backend); err != nil {
			log.Fatal(err)
		}
		return
	}

	role, port := "receiver", PORT_2
	if *isSender {
		role, port = "sender", PORT_1
	}

	listeningAddr, err := node.CreateUDPAddress(LOCAL_IP, port)
	if err != nil {
		log.Fatal(err)
	}

	dir := filepath.Join(root, role, backend)
	node, err := node.NewP2PNodeIn(listeningAddr, dir, backend)
	if err != nil {
		log.Fatalf("node creation failed: %v", err)
	}

	err = node.RegisterEventHandler(eventHandler(node))
	if err != nil {
		log.Fatalf("node event handler registration failed: %v\n", err)
	}

	defer node.Cleanup()

	err = node.Start()
	if err != nil {
		log.Fatalf("node listen failed: %v\n", err)
	}

	fmt.Printf("%s listening on %s\nProfile directory: %s\nNode ID: %s\n", role, listeningAddr, dir, node.NodeID())
	if *isSender {
		startSender(node)
	} else {
		startReceiver()
	}
}
