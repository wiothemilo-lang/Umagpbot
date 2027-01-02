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
	"strings"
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
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %q", flag.Args())
	}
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
			return fmt.Errorf("cannot read legacy source from Git; fetch full history before --verify-history: %s", commandFailure(ctx, err))
		}
		if err = validation.VerifyLegacySource(source); err != nil {
			return err
		}
	}
	raw, err := exec.CommandContext(ctx, path, "--list-commands").Output()
	if err != nil {
		return fmt.Errorf("cannot read command registry from the supplied executable: %s", commandFailure(ctx, err))
	}
	result, err := validation.CheckCommands(raw)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func commandFailure(ctx context.Context, err error) string {
	if ctx.Err() != nil {
		return ctx.Err().Error()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if detail := summarizeOutput(exitErr.Stderr); detail != "" {
			return detail
		}
	}
	return summarizeOutput([]byte(err.Error()))
}

func summarizeOutput(raw []byte) string {
	const limit = 512
	runes := []rune(strings.Join(strings.Fields(string(raw)), " "))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "..."
}
