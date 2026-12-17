package game

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLatestSaveGamePath(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, mod time.Time) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	write("SaveGame01.rah", base)
	write("SaveGame02.rah", base.Add(time.Hour))

	got, err := latestSaveGamePath(dir)
	if err != nil {
		t.Fatalf("latestSaveGamePath: %v", err)
	}
	want := filepath.Join(dir, "SaveGame02.rah")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLatestSaveGamePathMissing(t *testing.T) {
	_, err := latestSaveGamePath(t.TempDir())
	if !os.IsNotExist(err) {
		t.Fatalf("got err %v, want ErrNotExist", err)
	}
}
