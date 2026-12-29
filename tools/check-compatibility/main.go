// Command check-compatibility checks a built bot against the frozen legacy contract.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/wiothemilo-lang/Umagpbot/internal/validation"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	binary := flag.String("binary", "", "Trusted bot executable to inspect without connecting to Discord")
	history := flag.Bool("verify-history", false, "Verify the original source Git blob against the contract SHA-256 (needs Git history)")
	flag.Parse()
	if *binary == "" {
		return errors.New("--binary is required")
	}
	path, err := filepath.Abs(*binary)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if *history {
		c, err := validation.LegacyContract()
		if err != nil {
			return err
		}
		source, err := exec.CommandContext(ctx, "git", "show", c.SourceCommit+":"+c.SourcePath).Output()
		if err != nil {
			return errors.New("cannot read legacy source from Git; fetch full history before --verify-history")
		}
		if err = validation.VerifyLegacySource(source); err != nil {
			return err
		}
	}
	raw, err := exec.CommandContext(ctx, path, "--list-commands").Output()
	if err != nil {
		return errors.New("cannot read command registry from the supplied executable")
	}
	result, err := validation.CheckCommands(raw)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
