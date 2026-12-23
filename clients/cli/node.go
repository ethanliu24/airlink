package main

import (
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/metadata"
	"airlink/internal/node"
	"airlink/internal/transfer"
	tea "charm.land/bubbletea/v2"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

func nodeEventHandler(send func(tea.Msg)) event.EventHandlerFunc {
	return func(e event.Event) error {
		switch payload := e.Payload().(type) {
		case *transfer.RequestSendFilePathPayload, *transfer.RequestSendPeerAddrPayload, *transfer.RequestSendPeerIdPayload:
			send(payload)
		case *transfer.TransferFinishedPayload:
			if payload != nil && payload.Direction == transfer.TransferSend {
				send(payload)
			}
		}
		return nil
	}
}

func defaultNodeOptions(logOutput io.Writer) (node.NodeOptions, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return node.NodeOptions{}, fmt.Errorf("resolve user config directory: %w", err)
	}

	if logOutput == nil {
		logOutput = io.Discard
	}

	return node.NodeOptions{
		ProfileDir: filepath.Join(configDir, metadata.StorageDirectoryName),
		KeyStore:   documents.DefaultKeyStore(),
		Logger: slog.New(slog.NewTextHandler(logOutput, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		})),
		IP:   "",
		Port: 0,
	}, nil
}

func initNode(options node.NodeOptions) (*node.P2PNode, error) {
	return node.NewP2PNode(options)
}
