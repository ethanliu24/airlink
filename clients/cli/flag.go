package main

import (
	"airlink/internal/documents"
	"airlink/internal/node"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
)

type cliFlags struct {
	Node nodeFlags
}

type nodeFlags struct {
	ProfileDir string
	Port       *int
	KeyStore   documents.KeyStore
}

func parseFlags(args []string, output io.Writer) (cliFlags, error) {
	var config cliFlags
	flags := flag.NewFlagSet("airlink", flag.ContinueOnError)
	flags.SetOutput(output)
	registerNodeFlags(flags, &config.Node)

	if err := flags.Parse(args); err != nil {
		return cliFlags{}, err
	}

	if flags.NArg() != 0 {
		return cliFlags{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}

	if err := config.Node.validate(); err != nil {
		return cliFlags{}, err
	}

	return config, nil
}

func registerNodeFlags(flags *flag.FlagSet, config *nodeFlags) {
	flags.Func("profile-dir", "profile directory (default: user configuration directory)", func(value string) error {
		if value == "" {
			return errors.New("profile directory must not be empty")
		}

		absDir, err := filepath.Abs(value)
		if err != nil {
			return fmt.Errorf("resolve profile directory: %w", err)
		}

		config.ProfileDir = absDir
		return nil
	})

	flags.Func("port", "UDP listening port (default: automatic, 0 for automatic)", func(value string) error {
		port, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		config.Port = &port
		return nil
	})

	flags.Func("keystore", "private key storage (file or keyring, default: platform default)", func(value string) error {
		backend := documents.KeyStore(value)
		if backend != documents.KeyStoreFile && backend != documents.KeyStoreKeyring {
			return errors.New("keystore must be file or keyring")
		}

		config.KeyStore = backend
		return nil
	})
}

func (f nodeFlags) validate() error {
	if f.Port != nil && (*f.Port < 0 || *f.Port > 65535) {
		return errors.New("port must be between 0 and 65535")
	}

	return nil
}

func (f nodeFlags) apply(options node.NodeOptions) node.NodeOptions {
	if f.ProfileDir != "" {
		options.ProfileDir = f.ProfileDir
	}

	if f.KeyStore != "" {
		options.KeyStore = f.KeyStore
	}

	if f.Port != nil {
		options.Port = *f.Port
	}
	
	return options
}
