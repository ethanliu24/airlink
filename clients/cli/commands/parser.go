package commands

import (
	"errors"
	"fmt"
	"strings"

	"charm.land/bubbletea/v2"
)

type command string

const (
	transferCmd command = "transfer"
)

var InvalidCommandErr = errors.New("invalid command")
var FlagParseErr = errors.New("flag parse error")

func Parse(s string) (tea.Msg, error) {
	args := strings.Fields(s)

	if len(args) == 0 {
		// no errors if command is empty
		return nil, nil
	}

	var msg tea.Msg
	var err error

	switch command(args[0]) {
	case transferCmd:
		msg, err = parseTransferCmd(args[1:])
	default:
		msg, err = nil, fmt.Errorf("%w: %s", InvalidCommandErr, s)
	}

	return msg, err
}
