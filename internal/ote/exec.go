package ote

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Runner runs a test binary and returns what it wrote to standard
// output.
type Runner interface {
	// Run executes the binary with the given arguments and
	// environment, and returns what it wrote to standard output,
	// including whatever it wrote before being killed. A failure
	// carries the standard error with it.
	Run(ctx context.Context, binary string, args, env []string) ([]byte, error)
}

// Command runs test binaries as child processes.
type Command struct{}

// Run implements Runner. A nil env inherits the parent's.
func (Command) Run(ctx context.Context, binary string, args, env []string) ([]byte, error) {
	command := exec.CommandContext(ctx, binary, args...)
	// A killed process can leave children holding its pipes.
	command.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if env != nil {
		command.Env = env
	}

	if err := command.Run(); err != nil {
		return stdout.Bytes(), fmt.Errorf("%s %s: %w%s",
			binary, strings.Join(args, " "), err, reason(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func reason(stderr string) string {
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return ""
	}
	return "\n" + stderr
}
