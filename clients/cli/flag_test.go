package main

import (
	"airlink/internal/documents"
	"bytes"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseFlagsDefaults(t *testing.T) {
	defaults, err := defaultNodeOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	defaults.Port = 3000
	config, err := parseFlags(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	options := config.Node.apply(defaults)
	if options != defaults {
		t.Errorf("options = %+v, want %+v", options, defaults)
	}
}

func TestParseFlagsOverrides(t *testing.T) {
	defaults, err := defaultNodeOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	config, err := parseFlags([]string{"--profile-dir", "test-profile", "--port", "3000", "--keystore", "file"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	wantDir, err := filepath.Abs("test-profile")
	if err != nil {
		t.Fatal(err)
	}
	options := config.Node.apply(defaults)
	if options.ProfileDir != wantDir || options.Port != 3000 || options.KeyStore != documents.KeyStoreFile {
		t.Errorf("unexpected overrides: %+v", options)
	}
	if options.IP != defaults.IP || options.Logger != defaults.Logger {
		t.Error("overrides changed unrelated options")
	}
}

func TestParseFlagsInvalidFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--port", "-1"}, "port must be between"},
		{[]string{"--port", "65536"}, "port must be between"},
		{[]string{"--port", "abc"}, "invalid value"},
		{[]string{"--keystore", "unknown"}, "keystore must be"},
		{[]string{"--profile-dir="}, "profile directory must not be empty"},
		{[]string{"--unknown"}, "flag provided but not defined"},
		{[]string{"extra"}, "unexpected argument"},
	} {
		_, err := parseFlags(tc.args, io.Discard)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("args %v: got %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestParseFlagsHelp(t *testing.T) {
	var output bytes.Buffer
	_, err := parseFlags([]string{"--help"}, &output)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("expected help, got %v", err)
	}
	for _, name := range []string{"-profile-dir", "-port", "-keystore"} {
		if !strings.Contains(output.String(), name) {
			t.Errorf("help is missing %s", name)
		}
	}
}

func TestParseFlagsExplicitAutomaticPort(t *testing.T) {
	defaults, err := defaultNodeOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	defaults.Port = 3000
	config, err := parseFlags([]string{"--port", "0"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if options := config.Node.apply(defaults); options.Port != 0 {
		t.Errorf("port = %d, want 0", options.Port)
	}
}
