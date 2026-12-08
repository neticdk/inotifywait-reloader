package reload

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

// SIGHUP returns a function that sends SIGHUP to every process in procDir
// whose command line matches pattern.
func SIGHUP(logger *slog.Logger, procDir string, pattern *regexp.Regexp) func(context.Context) error {
	return func(ctx context.Context) error {
		pids, err := findProcesses(procDir, pattern, os.Getpid())
		if err != nil {
			return err
		}
		if len(pids) == 0 {
			return fmt.Errorf("no process matches SERVICE_NAME %q", pattern)
		}
		var errs []error
		for _, pid := range pids {
			if err := syscall.Kill(pid, syscall.SIGHUP); err != nil {
				errs = append(errs, fmt.Errorf("send SIGHUP to process %d: %w", pid, err))
				continue
			}
			logger.InfoContext(ctx, "sent SIGHUP", "pid", pid)
		}
		return errors.Join(errs...)
	}
}

// CheckSharedProcessNamespace fails unless process 1 in procDir is the pod's
// pause container, which is the case only when the pod shares one process
// namespace between its containers.
func CheckSharedProcessNamespace(procDir string) error {
	raw, err := os.ReadFile(filepath.Join(procDir, "1", "cmdline")) // #nosec G304 -- procDir is the fixed /proc root
	if err != nil {
		return fmt.Errorf("read the command line of process 1: %w", err)
	}
	if strings.TrimRight(string(raw), "\x00") != "/pause" {
		return errors.New("RELOAD_METHOD SIGHUP needs shareProcessNamespace: true on the pod")
	}
	return nil
}

// findProcesses returns the processes in procDir whose command line, with its
// arguments joined by spaces, matches pattern. It skips the process self.
func findProcesses(procDir string, pattern *regexp.Regexp, self int) ([]int, error) {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		// The process can exit while the directory is read; skip it.
		raw, err := os.ReadFile(filepath.Join(procDir, e.Name(), "cmdline")) // #nosec G304 -- procDir is the fixed /proc root
		if err != nil || len(raw) == 0 {
			continue
		}
		cmdline := string(bytes.ReplaceAll(bytes.TrimRight(raw, "\x00"), []byte{0}, []byte{' '}))
		if pattern.MatchString(cmdline) {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}
