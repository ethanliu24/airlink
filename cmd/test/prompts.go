package main

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/node"
	"airlink/internal/transfer"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const promptQueueSize = 8

var (
	errPromptExpired   = errors.New("transfer prompt expired")
	errPromptQueueFull = errors.New("transfer prompt queue is full")
	errNoticeQueueFull = errors.New("terminal notice queue is full")
)

type promptRequest struct {
	question string
	done     <-chan struct{}
	submit   func(string) error
	cancel   func() error
}

type terminalNotice struct {
	message string
	command bool
}

type promptConsole struct {
	out        io.Writer
	commandOut io.Writer
	prompts    chan promptRequest
	notices    chan terminalNotice
}

func newPromptConsole(out, commandOut io.Writer) *promptConsole {
	return &promptConsole{
		out:        out,
		commandOut: commandOut,
		prompts:    make(chan promptRequest, promptQueueSize),
		notices:    make(chan terminalNotice, promptQueueSize),
	}
}

func consoleDevices() (input, output string) {
	if runtime.GOOS == "windows" {
		return "CONIN$", "CONOUT$"
	}

	return "/dev/tty", "/dev/tty"
}

func (c *promptConsole) notify(notice terminalNotice) error {
	select {
	case c.notices <- notice:
		return nil
	default:
		return errNoticeQueueFull
	}
}

func (c *promptConsole) printNotice(notice terminalNotice, question string) {
	if notice.command {
		fmt.Fprintf(c.commandOut, "\n%s\n", notice.message)
		return
	}

	fmt.Fprintf(c.out, "\n%s\n%s", notice.message, question)
}

func (c *promptConsole) enqueue(request promptRequest) error {
	if promptExpired(request.done) {
		return nil
	}

	select {
	case c.prompts <- request:
		return nil
	default:
		if promptExpired(request.done) {
			return nil
		}

		_ = c.notify(terminalNotice{message: "Too many pending transfer prompts."})
		return errors.Join(errPromptQueueFull, request.cancel())
	}
}

func (c *promptConsole) eventHandler(n *node.P2PNode) event.EventHandlerFunc {
	return func(e event.Event) error {
		switch e.Name() {
		case transfer.RequestTransferAcceptanceEvtName:
			payload, ok := e.Payload().(*transfer.RequestTransferAcceptancePayload)
			if !ok || payload == nil {
				return errors.New("invalid transfer acceptance payload")
			}

			return c.enqueue(promptRequest{
				question: "Accept transfer? [y]es, [n]o, accept and [t]rust: ",
				done:     payload.Done,
				submit: func(input string) error {
					decision := transfer.TransferDecline
					switch strings.ToLower(input) {
					case "y", "yes", "1":
						decision = transfer.TransferAccept
					case "t", "trust":
						decision = transfer.TransferAcceptAndTrust
					}

					return n.SubmitTransferAcceptDecision(payload.TransferId, decision)
				},
				cancel: func() error { return n.SubmitTransferAcceptDecision(payload.TransferId, transfer.TransferDecline) },
			})

		case transfer.RequestDownloadDestinationEvtName:
			payload, ok := e.Payload().(*transfer.RequestDownloadDestinationPayload)
			if !ok || payload == nil {
				return errors.New("invalid download destination payload")
			}

			return c.enqueue(promptRequest{
				question: "Enter destination: ",
				done:     payload.Done,
				submit: func(input string) error {
					if input == "" {
						return errors.New("empty download destination")
					}

					destination, err := filepath.Abs(input)
					if err != nil {
						return err
					}

					return n.SubmitDownloadDestination(payload.TransferId, destination)
				},
				cancel: func() error { return n.CancelReceive(payload.TransferId) },
			})

		case transfer.ReceiveDuplicateFileNameEvtName:
			payload, ok := e.Payload().(*transfer.ReceiveDuplicateFileNamePayload)
			if !ok || payload == nil {
				return errors.New("invalid duplicate file payload")
			}

			return c.enqueue(promptRequest{
				question: fmt.Sprintf("Destination already exists. Choose [%s/%s/%s]: ",
					file.WriteCommitRaise, file.WriteCommitReplace, file.WriteCommitAbort),
				done: payload.Done,
				submit: func(input string) error {
					mode, err := file.ParseWriteCommitMode(input)
					if err != nil {
						return err
					}

					if mode == file.WriteCommitAbort {
						return n.CancelReceive(payload.TransferId)
					}

					return n.SubmitDuplicatedDestinationHandling(payload.TransferId, mode)
				},
				cancel: func() error { return n.CancelReceive(payload.TransferId) },
			})

		case transfer.TransferFinishedEvtName:
			payload, ok := e.Payload().(*transfer.TransferFinishedPayload)
			if !ok || payload == nil {
				return errors.New("invalid transfer outcome payload")
			}

			return c.showTransferOutcome(payload)
		case transfer.TransferTimedOutEvtName:
			return nil
		case node.ReceivingUnavailableEvtName:
			return c.notify(terminalNotice{message: "Receiving is unavailable."})
		case node.PeerTrustWarningEvtName:
			return c.notify(terminalNotice{message: "A trusted peer's identity changed. The connection was rejected."})
		default:
			return errors.New("unrecognized app event")
		}
	}
}

func (c *promptConsole) showTransferOutcome(payload *transfer.TransferFinishedPayload) error {
	var status string
	switch payload.Outcome {
	case transfer.TransferSucceeded:
		status = "completed"
	case transfer.TransferDeclined:
		status = "was declined"
	case transfer.TransferCanceled:
		status = "was canceled"
	case transfer.TransferTimedOut:
		status = "timed out"
	case transfer.TransferFailed:
		status = "failed"
	default:
		return errors.New("unrecognized transfer outcome")
	}

	message := fmt.Sprintf("Transfer %s (%s) %s.", payload.TransferId, payload.Direction, status)
	if payload.WarningCode == transfer.TrustSaveFailedWarningCode {
		message += " Could not save peer trust. You may be asked again."
	}

	return c.notify(terminalNotice{message: message, command: true})
}

func promptExpired(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func readInputLines(ctx context.Context, in io.Reader, fallback io.ReadCloser) <-chan string {
	lines := make(chan string)
	go func() {
		defer close(lines)

		if fallback != nil {
			defer fallback.Close()
			in = io.MultiReader(in, fallback)
		}

		scanner := bufio.NewScanner(in)
		for scanner.Scan() {
			select {
			case lines <- strings.TrimSpace(scanner.Text()):
			case <-ctx.Done():
				return
			}
		}

		if err := scanner.Err(); err != nil {
			return
		}
	}()

	return lines
}

func (c *promptConsole) readLine(ctx context.Context, lines <-chan string, question string, expires <-chan struct{}) (string, error) {
	fmt.Fprint(c.out, question)

	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-expires:
			return "", errPromptExpired
		case notice := <-c.notices:
			c.printNotice(notice, question)
		case line, ok := <-lines:
			if !ok {
				return "", io.EOF
			}

			return line, ctx.Err()
		}
	}
}

func (c *promptConsole) resolve(ctx context.Context, lines <-chan string, request promptRequest) error {
	if promptExpired(request.done) {
		return nil
	}

	input, err := c.readLine(ctx, lines, request.question, request.done)
	if errors.Is(err, errPromptExpired) {
		// Discard any answer already being typed before showing a different prompt.
		_, err = c.readLine(ctx, lines, "\nTransfer prompt expired. Press Enter to continue: ", nil)
	}

	if err != nil || promptExpired(request.done) {
		return err
	}

	if err := request.submit(input); err != nil && !promptExpired(request.done) {
		fmt.Fprintln(c.out, "Could not apply the transfer decision.")
		if err := request.cancel(); err != nil {
			fmt.Fprintln(c.out, "Could not cancel the incoming transfer.")
		}
	}

	return nil
}

func (c *promptConsole) sendFile(ctx context.Context, lines <-chan string, n *node.P2PNode, path string) error {
	address, err := c.readLine(ctx, lines, "Enter peer IP:PORT: ", nil)
	if err != nil {
		return err
	}

	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		fmt.Fprintln(c.commandOut, "Invalid peer address.")
		return nil
	}

	id, err := c.readLine(ctx, lines, "Enter expected peer ID: ", nil)
	if err != nil {
		return err
	}

	if _, err := n.SendFile(id, addr, path); err != nil {
		fmt.Fprintf(c.commandOut, "send file err: %v\n", err)
	}

	return nil
}

func (c *promptConsole) listPeers(ctx context.Context, n *node.P2PNode) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			peers := n.GetPeers()
			if len(peers) == 0 {
				continue
			}

			var listing strings.Builder
			fmt.Fprintln(&listing, "Peers:")
			for _, record := range peers {
				peer := record.Peer
				fmt.Fprintf(&listing, "| %s: %s | ID: %s | First seen: %s | Last seen: %s |\n",
					peer.Name, peer.Address, peer.Id, record.FirstSeenAt, record.LastSeenAt)
			}

			// The next poll will refresh the listing if the console is busy.
			_ = c.notify(terminalNotice{message: strings.TrimRight(listing.String(), "\n"), command: true})
		}
	}
}

func (c *promptConsole) run(ctx context.Context, in io.Reader, fallback io.ReadCloser, n *node.P2PNode, sender bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	lines := readInputLines(ctx, in, fallback)
	idle := "Waiting for transfers. Enter q to quit: "

	if sender {
		idle = "Enter file path: "
		n.StartPeerDiscovery(time.Second)
		defer n.StopPeerDiscovery()
		go c.listPeers(ctx, n)
	}

	fmt.Fprint(c.out, idle)
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case notice := <-c.notices:
			c.printNotice(notice, idle)
		case request := <-c.prompts:
			fmt.Fprintln(c.out)
			if err := c.resolve(ctx, lines, request); err != nil {
				return
			}

			fmt.Fprint(c.out, idle)
		case line, ok := <-lines:
			if !ok || line == "q" || line == "quit" || line == "exit" {
				return
			}

			if sender && line != "" {
				if err := c.sendFile(ctx, lines, n, line); err != nil {
					return
				}
			}

			fmt.Fprint(c.out, idle)
		}
	}
}
