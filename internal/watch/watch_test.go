package watch

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/neticdk/go-stdlib/assert"
	"github.com/neticdk/go-stdlib/require"
)

const quiet = 100 * time.Millisecond

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// startWatch runs watch on paths and returns a channel that receives one
// value per reload.
func startWatch(t *testing.T, paths ...string) <-chan struct{} {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	reloads := make(chan struct{}, 10)
	done := make(chan error)
	go func() {
		done <- Run(ctx, discard(), paths, quiet, func(context.Context) error {
			reloads <- struct{}{}
			return nil
		})
	}()
	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-done)
	})
	// Give the watcher time to add its watches.
	time.Sleep(quiet)
	return reloads
}

// expectReloads fails unless exactly n reloads happen.
func expectReloads(t *testing.T, reloads <-chan struct{}, n int) {
	t.Helper()
	for i := range n {
		select {
		case <-reloads:
		case <-time.After(5 * time.Second):
			t.Fatalf("reload %d of %d did not happen", i+1, n)
		}
	}
	select {
	case <-reloads:
		t.Fatalf("more than %d reloads", n)
	case <-time.After(3 * quiet):
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// atomicWrite updates dir the way the kubelet updates a mounted ConfigMap:
// it writes a new timestamped directory, swaps the ..data link to it and
// removes the previous directory.
func atomicWrite(t *testing.T, dir string, gen int, files map[string]string) {
	t.Helper()
	ts := fmt.Sprintf("..gen_%d", gen)
	require.NoError(t, os.Mkdir(filepath.Join(dir, ts), 0o750))
	for name, content := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, ts, name)), 0o750))
		write(t, filepath.Join(dir, ts, name), content)
	}
	tmp := filepath.Join(dir, "..data_tmp")
	require.NoError(t, os.Symlink(ts, tmp))
	require.NoError(t, os.Rename(tmp, filepath.Join(dir, "..data")))
	// Like the kubelet, link the first element of each path.
	for name := range files {
		first, _, _ := strings.Cut(name, "/")
		link := filepath.Join(dir, first)
		if _, err := os.Lstat(link); os.IsNotExist(err) {
			require.NoError(t, os.Symlink(filepath.Join("..data", first), link))
		}
	}
	require.NoError(t, os.RemoveAll(filepath.Join(dir, fmt.Sprintf("..gen_%d", gen-1))))
}

func TestWatchDirectoryBurstIsOneReload(t *testing.T) {
	dir := t.TempDir()
	reloads := startWatch(t, dir)
	for i := range 5 {
		write(t, filepath.Join(dir, "a.yml"), fmt.Sprint(i))
	}
	expectReloads(t, reloads, 1)
}

func TestWatchNewSubdirectory(t *testing.T) {
	dir := t.TempDir()
	reloads := startWatch(t, dir)
	sub := filepath.Join(dir, "sub")
	require.NoError(t, os.Mkdir(sub, 0o750))
	expectReloads(t, reloads, 1)
	write(t, filepath.Join(sub, "b.yml"), "x")
	expectReloads(t, reloads, 1)
}

func TestWatchConfigMapDirectory(t *testing.T) {
	dir := t.TempDir()
	atomicWrite(t, dir, 1, map[string]string{"config.yml": "1"})
	reloads := startWatch(t, dir)
	for gen := 2; gen <= 3; gen++ {
		atomicWrite(t, dir, gen, map[string]string{"config.yml": fmt.Sprint(gen)})
		expectReloads(t, reloads, 1)
	}
}

func TestWatchConfigMapFile(t *testing.T) {
	dir := t.TempDir()
	atomicWrite(t, dir, 1, map[string]string{"config.yml": "1"})
	reloads := startWatch(t, filepath.Join(dir, "config.yml"))
	for gen := 2; gen <= 3; gen++ {
		atomicWrite(t, dir, gen, map[string]string{"config.yml": fmt.Sprint(gen)})
		expectReloads(t, reloads, 1)
	}
}

// A path that links to a directory, as with a ConfigMap item whose path has
// a directory in it, must keep its watch across updates.
func TestWatchConfigMapLinkedDirectory(t *testing.T) {
	dir := t.TempDir()
	atomicWrite(t, dir, 1, map[string]string{"sub/config.yml": "1"})
	reloads := startWatch(t, filepath.Join(dir, "sub"))
	for gen := 2; gen <= 4; gen++ {
		atomicWrite(t, dir, gen, map[string]string{"sub/config.yml": fmt.Sprint(gen)})
		expectReloads(t, reloads, 1)
	}
}

func TestWatchReplacedFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yml")
	write(t, file, "1")
	reloads := startWatch(t, file)
	for i := 2; i <= 3; i++ {
		tmp := filepath.Join(dir, "config.yml.tmp")
		write(t, tmp, fmt.Sprint(i))
		require.NoError(t, os.Rename(tmp, file))
		expectReloads(t, reloads, 1)
	}
}

func TestWatchWildcard(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"a", "b"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, sub), 0o750))
	}
	reloads := startWatch(t, filepath.Join(dir, "*"))
	write(t, filepath.Join(dir, "a", "x"), "1")
	expectReloads(t, reloads, 1)
	write(t, filepath.Join(dir, "b", "x"), "1")
	expectReloads(t, reloads, 1)
}

// A watched path that disappears gets a last reload and then stops the
// reloader, so that Kubernetes restarts it.
func TestWatchRemovedRootStops(t *testing.T) {
	root := filepath.Join(t.TempDir(), "conf")
	require.NoError(t, os.Mkdir(root, 0o750))
	reloads := make(chan struct{}, 10)
	done := make(chan error)
	go func() {
		done <- Run(context.Background(), discard(), []string{root}, quiet, func(context.Context) error {
			reloads <- struct{}{}
			return nil
		})
	}()
	time.Sleep(quiet)
	require.NoError(t, os.Remove(root))
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("watch did not return")
	}
	assert.Len(t, reloads, 1)
}

// A file that is replaced while the service still holds it open only
// reports a change of its link count.
func TestWatchOpenReplacedFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yml")
	write(t, file, "1")
	old, err := os.Open(file)
	require.NoError(t, err)
	defer old.Close()

	reloads := startWatch(t, file)
	tmp := filepath.Join(dir, "config.yml.tmp")
	write(t, tmp, "2")
	require.NoError(t, os.Rename(tmp, file))
	expectReloads(t, reloads, 1)
	write(t, file, "3")
	expectReloads(t, reloads, 1)
}

func TestWatchOpenConfigMapFile(t *testing.T) {
	dir := t.TempDir()
	atomicWrite(t, dir, 1, map[string]string{"config.yml": "1"})
	file := filepath.Join(dir, "config.yml")
	reloads := startWatch(t, file)
	for gen := 2; gen <= 3; gen++ {
		old, err := os.Open(file)
		require.NoError(t, err)
		atomicWrite(t, dir, gen, map[string]string{"config.yml": fmt.Sprint(gen)})
		expectReloads(t, reloads, 1)
		require.NoError(t, old.Close())
	}
}

func TestWatchChmodIsNoChange(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yml")
	write(t, file, "1")
	reloads := startWatch(t, file)
	require.NoError(t, os.Chmod(file, 0o640))
	expectReloads(t, reloads, 0)
}

// Changes that never pause still get a reload after the maximum wait.
func TestWatchContinuousChanges(t *testing.T) {
	dir := t.TempDir()
	reloads := startWatch(t, dir)
	stop := time.After(2 * maxWaitFactor * quiet)
	for i := 0; ; i++ {
		select {
		case <-stop:
			assert.GreaterOrEqual(t, len(reloads), 1)
			return
		case <-time.After(quiet / 2):
			write(t, filepath.Join(dir, "busy.log"), fmt.Sprint(i))
		}
	}
}

// A directory moved out of the watched tree stops reporting changes.
func TestWatchMovedSubtree(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "config")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "group", "deep"), 0o750))
	reloads := startWatch(t, root)

	moved := filepath.Join(base, "group")
	require.NoError(t, os.Rename(filepath.Join(root, "group"), moved))
	expectReloads(t, reloads, 1)
	write(t, filepath.Join(moved, "deep", "x"), "1")
	expectReloads(t, reloads, 0)
}

// A watched directory that is renamed and then deleted makes fsnotify send
// an error while it holds the lock that adding a watch needs.
func TestWatchRenamedThenDeletedNoDeadlock(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "config")
	require.NoError(t, os.Mkdir(root, 0o750))
	reloads := startWatch(t, root)
	for i := range 200 {
		d := filepath.Join(root, fmt.Sprint("d", i))
		for j := range 3 {
			require.NoError(t, os.MkdirAll(filepath.Join(d, fmt.Sprint("s", j)), 0o750))
		}
		time.Sleep(5 * time.Millisecond)
		old := filepath.Join(base, fmt.Sprint("old", i))
		require.NoError(t, os.Rename(d, old))
		require.NoError(t, os.RemoveAll(old))
		require.NoError(t, os.Mkdir(filepath.Join(root, fmt.Sprint("n", i)), 0o750))
	}
	time.Sleep(3 * quiet)
	for len(reloads) > 0 {
		<-reloads
	}
	write(t, filepath.Join(root, "probe"), "x")
	expectReloads(t, reloads, 1)
}

// A wildcard does not match a name that starts with a dot, unless the
// pattern spells out the dot.
func TestWatchWildcardSkipsDotNames(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "app.yml"), "1")
	write(t, filepath.Join(dir, ".hidden"), "1")
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, ".disabled")))

	reloads := startWatch(t, filepath.Join(dir, "*"))
	write(t, filepath.Join(dir, ".hidden"), "2")
	expectReloads(t, reloads, 0)
	write(t, filepath.Join(dir, "app.yml"), "2")
	expectReloads(t, reloads, 1)
}

func TestGlobDotRule(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", ".b", "..data"} {
		write(t, filepath.Join(dir, name), "x")
	}
	got, err := glob(filepath.Join(dir, "*"))
	require.NoError(t, err)
	assert.Equal(t, got, []string{filepath.Join(dir, "a")})
	got, err = glob(filepath.Join(dir, ".*"))
	require.NoError(t, err)
	assert.Equal(t, got, []string{filepath.Join(dir, "..data"), filepath.Join(dir, ".b")})
}

// A subdirectory the reloader may not read, such as lost+found, is not
// watched and does not stop the reloader.
func TestWatchUnreadableSubdirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every directory")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "lost+found")
	require.NoError(t, os.Mkdir(locked, 0o750))
	require.NoError(t, os.Chmod(locked, 0))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o750) })

	reloads := startWatch(t, dir)
	write(t, filepath.Join(dir, "app.yml"), "1")
	expectReloads(t, reloads, 1)
}

func TestWatchMissingPath(t *testing.T) {
	err := Run(context.Background(), discard(), []string{filepath.Join(t.TempDir(), "missing")}, quiet, nil)
	require.Error(t, err)
}
