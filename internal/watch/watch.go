// Package watch watches files and directories with inotify and calls a
// reload function after they change.
package watch

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Debounce is how long the watched paths must stay unchanged before a
// reload. One update of a mounted ConfigMap or Secret produces a burst of
// events, and this turns the burst into a single reload.
const Debounce = time.Second

// maxWaitFactor caps the wait for a quiet period at this many times the
// debounce, so that paths that never stop changing still get reloads.
const maxWaitFactor = 10

// Run calls reload whenever something below the paths that patterns match is
// created, written, removed or renamed. Directories are watched recursively.
// Wildcards in patterns are expanded at start and again before each reload,
// so a path that starts to match later is watched from the next reload on.
// Run returns nil when ctx is done, and an error when a path can no longer
// be watched.
func Run(ctx context.Context, logger *slog.Logger, patterns []string, quiet time.Duration, reload func(context.Context) error) error {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create watcher: %w", err)
	}
	defer fw.Close()

	// fsnotify sends some errors while it holds the lock that Add, Remove
	// and WatchList take, so the loop below must not be the one that reads
	// them. The goroutine ends when Close closes the channel.
	overflow := make(chan struct{}, 1)
	go func() {
		for err := range fw.Errors {
			logger.WarnContext(ctx, "watch error", "error", err)
			// The kernel dropped events, so a change may have been missed.
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				select {
				case overflow <- struct{}{}:
				default:
				}
			}
		}
	}()

	w := &watcher{fw: fw, patterns: patterns}
	if err := w.addRoots(); err != nil {
		return err
	}

	timer := time.NewTimer(quiet)
	timer.Stop()
	// first is when the current burst of changes began.
	var first time.Time
	schedule := func() {
		if first.IsZero() {
			first = time.Now()
		}
		timer.Reset(min(quiet, time.Until(first.Add(maxWaitFactor*quiet))))
	}

	for {
		select {
		case <-ctx.Done():
			return nil

		case ev, ok := <-fw.Events:
			if !ok {
				return errors.New("watcher closed")
			}
			if w.handle(ctx, logger, ev) {
				schedule()
			}

		case <-overflow:
			schedule()

		case <-timer.C:
			first = time.Time{}
			// A watch follows the file or directory that a path pointed at
			// when the watch was added, and ends when that is removed. This
			// happens to a replaced file, and to a directory reached through
			// the ..data link of a mounted ConfigMap. Adding every path again
			// moves the watches to what the paths point at now. A path that
			// is gone still gets its reload before Run returns.
			addErr := w.addRoots()
			logger.InfoContext(ctx, "change detected, reloading")
			if err := reload(ctx); err != nil {
				logger.ErrorContext(ctx, "reload failed", "error", err)
			}
			if addErr != nil {
				return addErr
			}
		}
	}
}

type watcher struct {
	fw       *fsnotify.Watcher
	patterns []string
	// files holds each watched file and what it was when it was added.
	files map[string]os.FileInfo
}

// handle updates the watches for ev and reports whether ev is a change.
func (w *watcher) handle(ctx context.Context, logger *slog.Logger, ev fsnotify.Event) bool {
	if ev.Op == fsnotify.Chmod {
		// A watched file that is replaced while it is still open, or
		// linked elsewhere, only reports that its link count changed.
		old, ok := w.files[ev.Name]
		if !ok {
			return false
		}
		cur, err := os.Stat(ev.Name)
		return err != nil || !os.SameFile(old, cur)
	}
	// The watches below a directory that moved away would keep reporting
	// changes from outside the watched paths.
	if ev.Has(fsnotify.Rename) {
		prefix := ev.Name + string(filepath.Separator)
		for _, p := range w.fw.WatchList() {
			if strings.HasPrefix(p, prefix) {
				_ = w.fw.Remove(p) // Fails only for a watch that is already gone.
			}
		}
	}
	if ev.Has(fsnotify.Create) {
		if info, err := os.Lstat(ev.Name); err == nil && info.IsDir() {
			if err := addTree(w.fw, ev.Name); err != nil {
				logger.WarnContext(ctx, "cannot watch new directory", "path", ev.Name, "error", err)
			}
		}
	}
	return true
}

// addRoots watches every path that the patterns match. A pattern can hold
// the wildcards of filepath.Match. Adding a path that is already watched is
// harmless.
func (w *watcher) addRoots() error {
	files := map[string]os.FileInfo{}
	for _, pattern := range w.patterns {
		paths, err := glob(pattern)
		if err != nil {
			return fmt.Errorf("watch %s: %w", pattern, err)
		}
		if len(paths) == 0 {
			paths = []string{pattern}
		}
		for _, p := range paths {
			p = filepath.Clean(p)
			info, err := os.Stat(p)
			if err == nil {
				if info.IsDir() {
					err = addTree(w.fw, p)
				} else {
					files[p] = info
					err = w.fw.Add(p)
				}
			}
			if err != nil {
				return fmt.Errorf("watch %s: %w", p, err)
			}
		}
	}
	w.files = files
	return nil
}

// addTree watches dir and every directory below it. Symbolic links to
// directories are not followed, apart from dir itself.
func addTree(w *fsnotify.Watcher, dir string) error {
	if err := w.Add(dir); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// A directory removed since ReadDir listed it needs no watch, and
		// one the reloader may not read, such as lost+found, gets none.
		err := addTree(w, filepath.Join(dir, e.Name()))
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrPermission) {
			return err
		}
	}
	return nil
}

// glob returns the paths that pattern matches, with the rule of the shell
// that a wildcard does not match a name starting with a dot. Such a name
// matches only when its element in pattern starts with a dot too.
func glob(pattern string) ([]string, error) {
	pattern = filepath.Clean(pattern)
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}
	sep := string(filepath.Separator)
	elems := strings.Split(pattern, sep)
	return slices.DeleteFunc(matches, func(m string) bool {
		for i, e := range strings.Split(m, sep) {
			if strings.HasPrefix(e, ".") && i < len(elems) &&
				!strings.HasPrefix(elems[i], ".") && !strings.HasPrefix(elems[i], `\.`) {
				return true
			}
		}
		return false
	}), nil
}
