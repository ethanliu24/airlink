package main

import (
	"airlink/clients/cli/model"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
)

func main() {
	m, err := model.InitialModel()
	if err != nil {
		fmt.Printf("Error initializing model: %v", err)
		os.Exit(1)
	}

	p := tea.NewProgram(*m)
	if _, err := p.Run(); err != nil {
		fmt.Printf("Alas, there's been an error: %v", err)
		os.Exit(1)
	}
}
