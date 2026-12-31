package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSaveWhileRead matters on Windows, where a file that is being read cannot
// be replaced.
func TestSaveWhileRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	Path = func() (string, error) { return path, nil }
	if err := Save(Config{PointerSpeed: 1}); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, func() { reader.Close() })
	if err := Save(Config{PointerSpeed: 2}); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(); err != nil || c.PointerSpeed != 2 {
		t.Errorf("speed %v, %v", c.PointerSpeed, err)
	}
}
