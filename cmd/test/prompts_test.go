package main

import (
	"airlink/internal/event"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const promptTestTimeout = 2 * time.Second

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
	lines := make(chan string, 1)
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
	lines <- "yes"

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
		console.run(ctx, reader, nil, false)
		close(consoleDone)
	}()

	manager := event.NewManager(nil, "decision")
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
