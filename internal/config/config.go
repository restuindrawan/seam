// Package config stores settings in the user's config folder.
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"seam/internal/link"
)

type Config struct {
	Code string `json:"code"`
	Port int    `json:"port"`
	// Turning this off on either computer stops sharing in both directions.
	ShareClipboard bool `json:"share_clipboard"`

	// PC only: the Mac's address. Empty means find it automatically.
	Mac string `json:"mac,omitempty"`

	// Mac only.
	PointerSpeed float64 `json:"pointer_speed,omitempty"`
	ScrollSpeed  float64 `json:"scroll_speed,omitempty"`
	// What each Mac modifier becomes on the PC: ctrl, alt or win.
	Command string `json:"command_key,omitempty"`
	Option  string `json:"option_key,omitempty"`
	Control string `json:"control_key,omitempty"`
}

func Path() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "Seam", "config.json"), err
}

// Load returns the saved settings on top of defaults; a missing file is fine.
func Load(defaults Config) (Config, error) {
	c := defaults
	if c.Port == 0 {
		c.Port = link.DefaultPort
	}
	p, err := Path()
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

func Save(c Config) error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(b, '\n'), 0o600)
}
