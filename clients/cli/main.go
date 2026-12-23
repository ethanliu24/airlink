package main

import (
	"airlink/clients/cli/app"
	"airlink/internal/node"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"charm.land/bubbletea/v2"
)

func main() {
	config, err := parseFlags(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// Background node logs must not overwrite the alternate-screen UI.
	nodeOptions, err := defaultNodeOptions(nil)
	if err != nil {
		fmt.Printf("Error creating node configuration: %v\n", err)
		os.Exit(1)
	}
	nodeOptions = config.Node.apply(nodeOptions)

	node, err := initNode(nodeOptions)
	if err != nil {
		fmt.Printf("Error initializing node: %v\n", err)
		os.Exit(1)
	}

	if err := runCLI(node); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runCLI(n *node.P2PNode) error {
	defer n.Cleanup()
	m, err := app.InitialModel(n)
	if err != nil {
		return fmt.Errorf("initialize model: %w", err)
	}

	p := tea.NewProgram(m)
	if err := n.RegisterEventHandler(nodeEventHandler(p.Send)); err != nil {
		return fmt.Errorf("register node event handler: %w", err)
	}

	if err := n.Start(); err != nil {
		return fmt.Errorf("start node: %w", err)
	}

	n.StartPeerDiscovery(time.Second)

	if _, err := p.Run(); err != nil {
		return fmt.Errorf("run CLI: %w", err)
	}

	return nil
}
