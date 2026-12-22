package commands

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
)

type transferSubCommand string

const (
	transferSendCmd transferSubCommand = "send"
)

func parseTransferCmd(args []string) (tea.Msg, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("%w: transfer command must have an action", InvalidCommandErr)
	}

	subCmd := args[0]
	subArgs := args[1:]

	switch subCmd {
	case string(transferSendCmd):
		return parseTransferSendCmd(subArgs)
	default:
		return nil, fmt.Errorf("%w: unrecognized transfer command '%s'", InvalidCommandErr, subCmd)
	}
}