package commands

import (
	"errors"
	"testing"
)

func TestParseInvalidTransferCommand(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"transfer", "invalid command: transfer command must have an action"},
		{"transfer   ", "invalid command: transfer command must have an action"},
		{"transfer unknown", "invalid command: unrecognized transfer command 'unknown'"},
		{"transfer receive", "invalid command: unrecognized transfer command 'receive'"},
		{"transfer SEND", "invalid command: unrecognized transfer command 'SEND'"},
		{"transfer --peer-id=abc", "invalid command: unrecognized transfer command '--peer-id=abc'"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			msg, err := Parse(tt.input)
			if msg != nil {
				t.Errorf("Parse(%q) returned a message: %v", tt.input, msg)
			}
			if !errors.Is(err, InvalidCommandErr) {
				t.Fatalf("Parse(%q) returned %v, want InvalidCommandErr", tt.input, err)
			}
			if err.Error() != tt.want {
				t.Errorf("error = %q, want %q", err, tt.want)
			}
		})
	}
}
