package commands

import (
	"errors"
	"testing"
)

func TestParseEmptyCommand(t *testing.T) {
	for _, input := range []string{"", " ", "\t", " \t\n "} {
		event, err := Parse(input)
		if event != nil || err != nil {
			t.Errorf("Parse(%q) = (%v, %v), want (nil, nil)", input, event, err)
		}
	}
}

func TestParseInvalidCommand(t *testing.T) {
	for _, input := range []string{"sned", "unknown argument", "  unknown\t argument  "} {
		event, err := Parse(input)
		if event != nil {
			t.Errorf("Parse(%q) returned an event for an invalid command: %v", input, event)
		}
		if !errors.Is(err, InvalidCommandErr) {
			t.Errorf("Parse(%q) = %v, want InvalidCommandErr", input, err)
			continue
		}
		if want := "invalid command: " + input; err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	}
}
