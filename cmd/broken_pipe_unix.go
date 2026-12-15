//go:build !windows

package cmd

import (
	"errors"
	"os/signal"
	"syscall"
)

func init() {
	// Ignore SIGPIPE so writes to a closed pipe return EPIPE instead of killing
	// the process. exitCode maps EPIPE write failures to exitOK for read-only
	// commands; auth and mutation paths that check their writes exit non-zero.
	signal.Ignore(syscall.SIGPIPE)
}

func isBrokenPipeError(err error) bool {
	return errors.Is(err, syscall.EPIPE)
}
