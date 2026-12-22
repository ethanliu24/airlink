package commands

import (
	"airlink/internal/metadata"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"charm.land/bubbletea/v2"
)

type TransferSendMsg struct {
	AbsPath  string
	PeerId   metadata.PeerId
	PeerAddr string
}

func (m *TransferSendMsg) FieldEmpty(field string) (bool, error) {
	if m == nil {
		return true, nil
	}

	switch field {
	case "AbsPath":
		return m.AbsPath == "", nil
	case "PeerId":
		return m.PeerId == "", nil
	case "PeerAddr":
		return m.PeerAddr == "", nil
	default:
		return false, fmt.Errorf("unknown TransferSendMsg field: %s", field)
	}
}

func parseTransferSendCmd(args []string) (tea.Msg, error) {
    msg := &TransferSendMsg{}

	// Flags
    fs := flag.NewFlagSet("transfer send", flag.ContinueOnError)
    fs.SetOutput(io.Discard)

    fs.StringVar(&msg.PeerId, "peer-id", "", "Recipient peer ID")
    fs.StringVar(&msg.PeerAddr, "peer-addr", "", "Recipient address")

    if err := fs.Parse(args); err != nil {
        return nil, fmt.Errorf("%w: %v", FlagParseErr, err)
    }

	// Positional args
	args = fs.Args()
	positionalHandlers := []func(string) error{
		func(path string) error {
			absPath, err := filepath.Abs(path)
			msg.AbsPath = absPath
			return err
		},
	}

	if len(args) > len(positionalHandlers) {
		return nil, fmt.Errorf("%w: too many positional arguments", FlagParseErr)
	}

	for i, arg := range args {
		if err := positionalHandlers[i](arg); err != nil {
			return nil, err
		}
	}

    return msg, nil
}
