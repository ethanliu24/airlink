package main

import (
	"airlink/clients/cli/model"
	"errors"
	"flag"
	"fmt"
	"os"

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

	nodeOptions, err := defaultNodeOptions(os.Stdout)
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

	m, err := model.InitialModel(node)
	if err != nil {
		fmt.Printf("Error initializing model: %v\n", err)
		os.Exit(1)
	}

	p := tea.NewProgram(m)
	if _, err := p.Run(); err != nil {
		fmt.Printf("Alas, there's been an error: %v\n", err)
		os.Exit(1)
	}
}
