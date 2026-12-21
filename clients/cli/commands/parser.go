package commands

import (
	"errors"
	"fmt"
	"strings"
)

var InvalidCommandErr = errors.New("invalid command")

func Parse(s string) (any, error) {
	args := strings.Fields(s)

	if len(args) == 0 {
		// no errors if command is empty
		return nil, nil
	}

	// TODO rn theres no commands so anything is invalid
	return nil, fmt.Errorf("%w: %s", InvalidCommandErr, s)
}
