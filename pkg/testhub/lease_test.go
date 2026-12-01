package testhub

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLeasesOneBrowserPerWorkCopy(t *testing.T) {
	var events []LeaseEvent
	l := &Leases{Root: t.TempDir(), Events: func(e LeaseEvent) { events = append(events, e) }}
	dir, release, err := l.Acquire("/work/Dendrite-DEN-954")
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() || filepath.Base(dir) != "work_Dendrite-DEN-954" {
		t.Errorf("lease dir %q: %v", dir, err)
	}
	if _, _, err := l.Acquire("/work/Dendrite-DEN-954"); !errors.Is(err, ErrLeased) {
		t.Errorf("a second lease for the same copy: %v, want ErrLeased", err)
	}
	if _, other, err := l.Acquire("/work/other"); err != nil {
		t.Errorf("another copy gets its own lease: %v", err)
	} else {
		other()
	}
	release()
	release() // releasing twice is harmless and reported once
	if _, again, err := l.Acquire("/work/Dendrite-DEN-954"); err != nil {
		t.Errorf("a released copy can lease again: %v", err)
	} else {
		again()
	}
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	want := []string{"test-lease acquire", "test-lease acquire", "test-lease release", "test-lease release", "test-lease acquire", "test-lease release"}
	if !reflect.DeepEqual(kinds, want) {
		t.Errorf("events = %v, want %v", kinds, want)
	}
}

func TestLeasesWithoutEventsOrDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(root, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (&Leases{Root: root}).Acquire("x"); err == nil {
		t.Error("a lease directory under a file must fail")
	}
	_, release, err := (&Leases{Root: t.TempDir()}).Acquire("x")
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"/a/b":   "a_b",
		`C:\a\b`: "C__a_b",
		"":       "default",
		"/":      "default",
		".hid":   "hid",
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}
