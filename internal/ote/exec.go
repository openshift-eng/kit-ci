package ote

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Runner runs a test binary and returns what it wrote to standard
// output. Keeping it behind an interface is what lets this package be
// tested without building real extensions.
type Runner interface {
	Run(ctx context.Context, binary string, args ...string) ([]byte, error)
}

// Command runs test binaries as child processes.
type Command struct{}

// Run executes the binary and returns its standard output. A failure
// carries the standard error with it: when an extension refuses to do
// something, that is where it says why.
func (Command) Run(ctx context.Context, binary string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, binary, args...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr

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
