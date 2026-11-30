package testhub

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ErrLeased is returned when a working copy already holds the browser.
var ErrLeased = errors.New("testhub: this working copy already holds a browser lease")

// LeaseEvent is reported when a lease is acquired or released.
type LeaseEvent struct {
	Kind     string `json:"kind"` // "test-lease acquire" or "test-lease release"
	WorkCopy string `json:"workcopy"`
	Dir      string `json:"dir"`
}

// Leases hands out one browser per working copy, each with its own output directory under Root.
type Leases struct {
	// Root holds one directory per working copy.
	Root string
	// Events, when set, receives every acquire and release (the host forwards them to its event bus).
	Events func(LeaseEvent)

	mu   sync.Mutex
	held map[string]bool
}

// Acquire leases the browser to workcopy and returns its output directory and the release function, which
// may be called more than once. A second lease for the same working copy fails with ErrLeased.
func (l *Leases) Acquire(workcopy string) (string, func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held[workcopy] {
		return "", nil, ErrLeased
	}
	dir := filepath.Join(l.Root, safeName(workcopy))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", nil, fmt.Errorf("testhub: lease directory: %w", err)
	}
	if l.held == nil {
		l.held = map[string]bool{}
	}
	l.held[workcopy] = true
	l.emit("test-lease acquire", workcopy, dir)
	var once sync.Once
	release := func() {
		once.Do(func() {
			l.mu.Lock()
			delete(l.held, workcopy)
			l.mu.Unlock()
			l.emit("test-lease release", workcopy, dir)
		})
	}
	return dir, release, nil
}

func (l *Leases) emit(kind, workcopy, dir string) {
	if l.Events != nil {
		l.Events(LeaseEvent{Kind: kind, WorkCopy: workcopy, Dir: dir})
	}
}

// safeName turns a working-copy path into one directory name.
func safeName(workcopy string) string {
	name := strings.Trim(strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(workcopy), "_.")
	if name == "" {
		return "default"
	}
	return name
}
