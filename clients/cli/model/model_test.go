package model

import (
	"os"
	"testing"
)

func TestInitialModelWithoutTerminal(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	originalStdout := os.Stdout
	os.Stdout = writer
	t.Cleanup(func() {
		os.Stdout = originalStdout
		reader.Close()
		writer.Close()
	})

	m, err := InitialModel(nil)
	if err == nil || m != nil {
		t.Fatalf("expected initialization without a terminal to fail, got model %v, error %v", m, err)
	}
}
