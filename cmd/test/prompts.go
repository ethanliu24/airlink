package main

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/node"
	"airlink/internal/security"
	"airlink/internal/transfer"
	"airlink/internal/transport"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/quic-go/quic-go"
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
		case transfer.TransferStatusChangedEvtName:
			return nil
		case transfer.RequestSendFilePathEvtName:
			payload, ok := e.Payload().(*transfer.RequestSendFilePathPayload)
			if !ok || payload == nil {
				return errors.New("invalid send file path payload")
			}
			return c.enqueue(promptRequest{
				question: "Enter file path: ",
				done:     payload.Done,
				submit:   func(input string) error { return n.SubmitSendFilePath(payload.TransferId, input) },
				cancel:   func() error { return n.CancelSend(payload.TransferId) },
			})
		case transfer.RequestSendPeerAddrEvtName:
			payload, ok := e.Payload().(*transfer.RequestSendPeerAddrPayload)
			if !ok || payload == nil {
				return errors.New("invalid send peer address payload")
			}
			return c.enqueue(promptRequest{
				question: "Enter peer IP:PORT: ",
				done:     payload.Done,
				submit: func(input string) error {
					addr, err := net.ResolveUDPAddr("udp", input)
					if err != nil {
						return err
					}
					return n.SubmitSendPeerAddr(payload.TransferId, addr)
				},
				cancel: func() error { return n.CancelSend(payload.TransferId) },
			})
		case transfer.RequestSendPeerIdEvtName:
			payload, ok := e.Payload().(*transfer.RequestSendPeerIdPayload)
			if !ok || payload == nil {
				return errors.New("invalid send peer ID payload")
			}
			return c.enqueue(promptRequest{
				question: "Enter expected peer ID: ",
				done:     payload.Done,
				submit:   func(input string) error { return n.SubmitSendPeerId(payload.TransferId, input) },
				cancel:   func() error { return n.CancelSend(payload.TransferId) },
			})
		case transfer.RequestTransferAcceptanceEvtName:
			payload, ok := e.Payload().(*transfer.RequestTransferAcceptancePayload)
			if !ok || payload == nil {
				return errors.New("invalid transfer acceptance payload")
			}

			return c.enqueue(promptRequest{
				question: fmt.Sprintf("\nIncoming transfer %s\nSender: %q\nFile: %q (%d bytes)\nMIME type: %q\nAccept transfer? [y]es, [n]o, accept and [t]rust: ",
					payload.TransferId, payload.SenderName, payload.Filename, payload.FileSize, payload.Mime),
				done: payload.Done,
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

		case transfer.ProgressReportEvtName:
			payload, ok := e.Payload().(*transfer.ProgressReportPayload)
			if !ok || payload == nil {
				return errors.New("invalid transfer progress payload")
			}

			percent := 100.0
			if payload.TotalBytes > 0 {
				percent = min(100, float64(payload.BytesProcessed)/float64(payload.TotalBytes)*100)
			}

			return c.notify(terminalNotice{
				message: fmt.Sprintf("Transfer %s (%s) %d/%d bytes (%.1f%%)",
					payload.TransferId, payload.Direction, payload.BytesProcessed, payload.TotalBytes, percent),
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
			payload, ok := e.Payload().(*node.ReceivingUnavailablePayload)
			if !ok || payload == nil {
				return errors.New("invalid receiving-unavailable payload")
			}

			return c.notify(terminalNotice{message: "Receiving is unavailable. Restart the receiver to accept new transfers."})
		case node.PeerTrustWarningEvtName:
			payload, ok := e.Payload().(*node.PeerTrustWarningPayload)
			if !ok || payload == nil {
				return errors.New("invalid peer trust warning payload")
			}

			return c.notify(terminalNotice{message: "A trusted peer's identity changed. Confirm the peer's identity before retrying."})
		default:
			return errors.New("unrecognized app event")
		}
	}
}

func (c *promptConsole) showTransferOutcome(payload *transfer.TransferFinishedPayload) error {
	var status string
	switch payload.Outcome {
	case metadata.TransferSucceeded:
		status = "completed"
	case metadata.TransferDeclined:
		status = "was declined"
	case metadata.TransferCanceled:
		status = "was canceled"
	case metadata.TransferTimedOut:
		status = "timed out"
	case metadata.TransferFailed:
		status = "failed"
	default:
		return errors.New("unrecognized transfer outcome")
	}

	message := fmt.Sprintf("Transfer %s (%s) %s.", payload.TransferId, payload.Direction, status)
	if payload.WarningCode == metadata.TrustSaveFailedWarningCode {
		message += " Could not save peer trust. You may be asked again."
	}

	return c.notify(terminalNotice{message: message})
}

func promptExpired(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

type inputLine struct {
	text string
	err  error
}

func readInputLines(ctx context.Context, in io.Reader, fallback io.ReadCloser) <-chan inputLine {
	lines := make(chan inputLine)
	go func() {
		defer close(lines)

		if fallback != nil {
			defer fallback.Close()
			in = io.MultiReader(in, fallback)
		}

		scanner := bufio.NewScanner(in)
		for scanner.Scan() {
			select {
			case lines <- inputLine{text: strings.TrimSpace(scanner.Text())}:
			case <-ctx.Done():
				return
			}
		}

		if err := scanner.Err(); err != nil {
			select {
			case lines <- inputLine{err: err}:
			case <-ctx.Done():
			}
		}
	}()

	return lines
}

func (c *promptConsole) readLine(ctx context.Context, lines <-chan inputLine, question string, expires <-chan struct{}) (string, error) {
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

			if line.err != nil {
				return "", line.err
			}

			return line.text, ctx.Err()
		}
	}
}

func (c *promptConsole) resolve(ctx context.Context, lines <-chan inputLine, request promptRequest) error {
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
			fmt.Fprintln(c.out, "Could not cancel the transfer.")
		}
	}

	return nil
}

func (c *promptConsole) sendFile(ctx context.Context, n *node.P2PNode, path string) error {
	transferID, err := n.SendFile("", nil, path)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		fmt.Fprintln(c.commandOut, sendSetupMessage(err))
		return nil
	}

	fmt.Fprintf(c.commandOut, "Started send %s.\n", transferID)
	return nil
}

func sendSetupMessage(err error) string {
	_, changed := errors.AsType[*security.PeerFingerprintChangedError](err)
	_, limit := errors.AsType[*quic.StreamLimitReachedError](err)
	switch {
	case changed:
		return "The peer's identity changed. Confirm the peer's identity before retrying."
	case errors.Is(err, security.ErrPeerTrustLookup):
		return "Could not read saved peer trust. Check trusted_peers.json in the profile directory."
	case errors.Is(err, transport.ErrUnexpectedPeerID):
		return "The address belongs to a different peer. Check the address and expected peer ID."
	case errors.Is(err, os.ErrNotExist):
		return "Source file was not found. Check the file path and retry."
	case errors.Is(err, os.ErrPermission):
		return "Permission denied while setting up the transfer. Check access to the source file and local network."
	case limit:
		return "The peer has no available transfer streams. Try again shortly."
	case errors.Is(err, context.DeadlineExceeded):
		return "The peer did not respond in time. Check the address and try again."
	case errors.Is(err, context.Canceled), errors.Is(err, node.ErrNodeClosed):
		return "The node is shutting down. The transfer could not start."
	default:
		return "Could not start the transfer. Check the peer address, node ID, and source file."
	}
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
				if err := uuid.Validate(peer.Id); err != nil {
					continue
				}

				fmt.Fprintf(&listing, "| %q: %s | ID: %s | First seen: %s | Last seen: %s |\n",
					peer.Name, peer.Address, peer.Id, record.FirstSeenAt, record.LastSeenAt)
			}

			// The next poll will refresh the listing if the console is busy.
			_ = c.notify(terminalNotice{message: strings.TrimRight(listing.String(), "\n"), command: true})
		}
	}
}

func (c *promptConsole) run(ctx context.Context, in io.Reader, fallback io.ReadCloser, n *node.P2PNode, sender bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	lines := readInputLines(ctx, in, fallback)
	idle := "Waiting for transfers. Enter q to quit: "

	if sender {
		idle = "Enter file path, send, or cancel <transfer ID>: "
		n.StartPeerDiscovery(time.Second)
		defer n.StopPeerDiscovery()
		go c.listPeers(ctx, n)
	}

	fmt.Fprint(c.out, idle)
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case notice := <-c.notices:
			c.printNotice(notice, idle)
		case request := <-c.prompts:
			fmt.Fprintln(c.out)
			if err := c.resolve(ctx, lines, request); err != nil {
				return err
			}

			fmt.Fprint(c.out, idle)
		case line, ok := <-lines:
			if !ok {
				return io.EOF
			}
			if line.err != nil {
				return line.err
			}
			if line.text == "q" || line.text == "quit" || line.text == "exit" {
				return nil
			}

			if sender && line.text != "" {
				if id, ok := strings.CutPrefix(line.text, "cancel "); ok {
					if err := n.CancelSend(strings.TrimSpace(id)); err != nil {
						fmt.Fprintln(c.commandOut, "Could not cancel send. Check the active transfer ID.")
					}
				} else if line.text == "send" {
					if err := c.sendFile(ctx, n, ""); err != nil {
						return err
					}
				} else if err := c.sendFile(ctx, n, line.text); err != nil {
					return err
				}
			}

			fmt.Fprint(c.out, idle)
		}
	}

	return ctx.Err()
}
