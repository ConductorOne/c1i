package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func updateTestPTY(t *testing.T) *os.File {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("PTY device unavailable: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	var unlock int32
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); err != 0 {
		t.Skipf("PTY unlock unavailable: %v", err)
	}
	var number uint32
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&number))); err != 0 {
		t.Skipf("PTY number unavailable: %v", err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("PTY slave unavailable: %v", err)
	}
	t.Cleanup(func() { _ = slave.Close() })
	return slave
}

func TestUpdateNotifierRealTerminalGating(t *testing.T) {
	probe := updateIsTerminal
	out, stderr, path := setupUpdateNotifier(t)
	updateIsTerminal = probe
	terminal := updateTestPTY(t)
	nonTerminal, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nonTerminal.Close() }()
	for _, condition := range []string{"both terminals", "stdout redirected", "stderr redirected"} {
		t.Run(condition, func(t *testing.T) {
			out.Reset()
			stderr.Reset()
			cacheUpdate(t, path, updateCache{CheckedAt: updateNow(), Stable: "v1.1.0"})
			oldOut, oldErr := os.Stdout, os.Stderr
			t.Cleanup(func() { os.Stdout, os.Stderr = oldOut, oldErr })
			os.Stdout, os.Stderr = terminal, terminal
			if condition == "stdout redirected" {
				os.Stdout = nonTerminal
			}
			if condition == "stderr redirected" {
				os.Stderr = nonTerminal
			}
			n := startUpdateNotifier(context.Background(), []string{"version"})
			n.finish(rootCmd, true)
			if shown := strings.Contains(stderr.String(), "Update available"); shown != (condition == "both terminals") {
				t.Errorf("real terminal gating: condition=%s notice=%q", condition, stderr)
			}
			if out.Len() != 0 {
				t.Errorf("notifier wrote stdout: %q", out)
			}
		})
	}
}
