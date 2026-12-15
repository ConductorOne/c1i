//go:build windows

package cmd

// isBrokenPipeError always returns false on Windows: SIGPIPE does not exist
// there, and pipe-close errors already surface as ordinary write errors.
func isBrokenPipeError(err error) bool { return false }
