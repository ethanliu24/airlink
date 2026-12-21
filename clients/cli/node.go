package main

import (
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/metadata"
	"airlink/internal/node"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

func nodeEventHandler(_ *node.P2PNode) event.EventHandlerFunc {
	return func(e event.Event) error {
		// TODO fill this up later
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
	node, err := node.NewP2PNode(options)
	if err != nil {
		return nil, err
	}

	if err := node.RegisterEventHandler(nodeEventHandler(node)); err != nil {
		return nil, err
	}

	return node, nil
}
