//go:build !windows

package cmd

import (
	"errors"
	"os/signal"
	"syscall"
)

func init() {
	// A write to a closed pipe returns EPIPE instead of killing the process;
	// runExitCode decides which commands exit 0 on it.
	signal.Ignore(syscall.SIGPIPE)
}

func isBrokenPipeError(err error) bool {
	return errors.Is(err, syscall.EPIPE)
}
