package main

import (
	"airlink/internal/event"
	"airlink/internal/security"
	"airlink/internal/transfer"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const promptTestTimeout = 2 * time.Second

func TestSendSetupMessageUsesTypedErrors(t *testing.T) {
	const marker = "private path or peer data"
	require.Equal(t, "Source file was not found. Check the file path and retry.",
		sendSetupMessage(fmt.Errorf("%s: %w", marker, os.ErrNotExist)))
	require.Equal(t, "The peer's identity changed. Confirm the peer's identity before retrying.",
		sendSetupMessage(fmt.Errorf("%s: %w", marker, &security.PeerFingerprintChangedError{PeerId: marker})))
	require.NotContains(t, sendSetupMessage(fmt.Errorf("%s", marker)), marker)
}

func TestCommandNoticeKeepsPromptInPlace(t *testing.T) {
	var terminal, output bytes.Buffer
	console := newPromptConsole(&terminal, &output)

	console.printNotice(terminalNotice{message: "Peers:", command: true}, "Enter file path: ")

	require.Empty(t, terminal.String())
	require.Contains(t, output.String(), "Peers:")
}

func TestConsoleShowsOnlyFinalTransferOutcome(t *testing.T) {
	var terminal, output bytes.Buffer
	console := newPromptConsole(&terminal, &output)
	handle := console.eventHandler(nil)

	timeout, err := event.NewEvent(transfer.TransferTimedOutEvtName, &transfer.TransferTimedOutPayload{
		TransferId: "test-timeout",
	})
	require.NoError(t, err)
	require.NoError(t, handle(timeout))
	require.Empty(t, console.notices)

	for _, result := range []*transfer.TransferFinishedPayload{
		{TransferId: "test-timeout", Direction: transfer.TransferSend, Outcome: transfer.TransferTimedOut},
		{TransferId: "test-send", Direction: transfer.TransferSend, Outcome: transfer.TransferSucceeded},
		{TransferId: "test-trust", Direction: transfer.TransferReceive, Outcome: transfer.TransferSucceeded, WarningCode: transfer.TrustSaveFailedWarningCode},
	} {
		finished, err := event.NewEvent(transfer.TransferFinishedEvtName, result)
		require.NoError(t, err)
		require.NoError(t, handle(finished))
	}

	require.Len(t, console.notices, 3)
	for _, want := range []string{
		"Transfer test-timeout (send) timed out.",
		"Transfer test-send (send) completed.",
		"Transfer test-trust (receive) completed. Could not save peer trust. You may be asked again.",
	} {
		notice := <-console.notices
		require.False(t, notice.command)
		console.printNotice(notice, "Enter file path: ")
		require.Equal(t, "\n"+want+"\nEnter file path: ", terminal.String())
		require.Empty(t, output.String())
		terminal.Reset()
	}
}

func TestConsoleShowsTransferProgress(t *testing.T) {
	var terminal, output bytes.Buffer
	console := newPromptConsole(&terminal, &output)
	handle := console.eventHandler(nil)

	for _, tc := range []struct {
		payload transfer.ProgressReportPayload
		want    string
	}{
		{
			payload: transfer.ProgressReportPayload{TransferId: "test-send", Direction: transfer.TransferSend, BytesProcessed: 25, TotalBytes: 100},
			want:    "Transfer test-send (send) 25/100 bytes (25.0%)",
		},
		{
			payload: transfer.ProgressReportPayload{TransferId: "empty", Direction: transfer.TransferReceive},
			want:    "Transfer empty (receive) 0/0 bytes (100.0%)",
		},
		{
			payload: transfer.ProgressReportPayload{TransferId: "test-receive", Direction: transfer.TransferReceive, BytesProcessed: 101, TotalBytes: 100},
			want:    "Transfer test-receive (receive) 101/100 bytes (100.0%)",
		},
	} {
		e, err := event.NewEvent(transfer.ProgressReportEvtName, &tc.payload)
		require.NoError(t, err)
		require.NoError(t, handle(e))
		require.Len(t, console.notices, 1)
		notice := <-console.notices
		require.False(t, notice.command)
		console.printNotice(notice, "Enter file path: ")
		require.Equal(t, "\n"+tc.want+"\nEnter file path: ", terminal.String())
		require.Empty(t, output.String())
		terminal.Reset()
	}
}

type promptOutput chan string

func (out promptOutput) Write(p []byte) (int, error) {
	out <- string(p)
	return len(p), nil
}

func waitForPrompt(t *testing.T, out promptOutput, question string) {
	t.Helper()

	timeout := time.After(promptTestTimeout)
	for {
		select {
		case line := <-out:
			if strings.Contains(line, question) {
				return
			}
		case <-timeout:
			t.Fatalf("did not see prompt %q", question)
		}
	}
}

func TestPromptQueueFullCancelsRequest(t *testing.T) {
	console := newPromptConsole(io.Discard, io.Discard)
	canceled := 0
	request := promptRequest{
		cancel: func() error {
			canceled++
			return nil
		},
	}

	for range promptQueueSize {
		require.NoError(t, console.enqueue(request))
	}

	require.ErrorIs(t, console.enqueue(request), errPromptQueueFull)
	require.Equal(t, 1, canceled)
	require.Len(t, console.prompts, promptQueueSize)
}

func TestExpiredPromptDiscardsPendingInput(t *testing.T) {
	output := make(promptOutput, 16)
	console := newPromptConsole(output, io.Discard)
	lines := make(chan inputLine, 1)
	expired := make(chan struct{})
	done := make(chan error, 1)
	submitted := make(chan string, 1)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		done <- console.resolve(ctx, lines, promptRequest{
			question: "Approve transfer?",
			done:     expired,
			submit: func(line string) error {
				submitted <- line
				return nil
			},
		})
	}()

	waitForPrompt(t, output, "Approve transfer?")
	close(expired)
	waitForPrompt(t, output, "Press Enter to continue")
	lines <- inputLine{text: "yes"}

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(promptTestTimeout):
		t.Fatal("expired prompt did not finish")
	}

	require.Empty(t, submitted)
	require.Empty(t, lines)
}

func TestEventCleanupWithIdlePrompt(t *testing.T) {
	output := make(promptOutput, 16)
	console := newPromptConsole(output, io.Discard)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()

	consoleDone := make(chan struct{})
	go func() {
		console.run(ctx, reader, nil, nil, false)
		close(consoleDone)
	}()

	manager := event.NewManager(context.Background(), nil)
	require.NoError(t, manager.RegisterEventHandler(func(event.Event) error {
		return console.enqueue(promptRequest{question: "Approve transfer?"})
	}))

	manager.StartListening()
	e, err := event.NewEvent("decision", &struct{}{})
	require.NoError(t, err)
	require.NoError(t, manager.EmitEvent(e))
	waitForPrompt(t, output, "Approve transfer?")

	cleaned := make(chan struct{})
	go func() {
		manager.CleanUp()
		close(cleaned)
	}()

	select {
	case <-cleaned:
	case <-time.After(promptTestTimeout):
		t.Fatal("event manager waited for the terminal")
	}

	cancel()
	select {
	case <-consoleDone:
	case <-time.After(promptTestTimeout):
		t.Fatal("console waited for input after shutdown")
	}
}
