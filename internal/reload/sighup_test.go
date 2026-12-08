package reload

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/neticdk/go-stdlib/assert"
	"github.com/neticdk/go-stdlib/require"
)

// fakeProc writes a /proc-like directory with the given command lines.
func fakeProc(t *testing.T, cmdlines map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for pid, cmd := range cmdlines {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, pid), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(dir, pid, "cmdline"), []byte(cmd), 0o600))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "self"), 0o750))
	return dir
}

func TestFindProcesses(t *testing.T) {
	proc := fakeProc(t, map[string]string{
		"1":  "/pause\x00",
		"7":  "/bin/prometheus\x00--config.file=/etc/p.yml\x00",
		"8":  "/bin/prometheus-config-reloader\x00",
		"9":  "/bin/sh\x00-c\x00/bin/prometheus\x00",
		"10": "",
		"42": "/bin/prometheus\x00",
	})
	got, err := findProcesses(proc, regexp.MustCompile(`^(?:/bin/prometheus )`), 42)
	require.NoError(t, err)
	assert.ElementsMatch(t, got, []int{7})
}

func TestCheckSharedProcessNamespace(t *testing.T) {
	assert.NoError(t, CheckSharedProcessNamespace(fakeProc(t, map[string]string{"1": "/pause\x00"})))
	assert.Error(t, CheckSharedProcessNamespace(fakeProc(t, map[string]string{"1": "/inotifywait-reloader\x00"})),
		"process 1 is not pause")
}
