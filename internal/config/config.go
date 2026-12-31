// Package config stores settings in the user's config folder.
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"seam/internal/link"
)

// Host says whose keyboard and mouse are used.
type Host string

const (
	Mac Host = "mac"
	PC  Host = "pc"
)

type Config struct {
	ID    link.ID `json:"id"`
	Port  int     `json:"port"`
	Peers []Peer  `json:"peers"`

	// PC only: the Mac's address, for networks where it cannot be found.
	MacAddress string `json:"mac_address,omitempty"`

	// The Mac decides these; the PC keeps a copy to show while disconnected.
	Host           Host    `json:"host"`
	ShareClipboard bool    `json:"share_clipboard"`
	PointerSpeed   float64 `json:"pointer_speed"`
	ScrollSpeed    float64 `json:"scroll_speed"`

	// Devices of this computer that never control the other one.
	ExcludedDevices []string `json:"excluded_devices"`

	// Mac only: which PC key each Mac modifier matches: ctrl, alt or win.
	Command string `json:"command_key,omitempty"`
	Option  string `json:"option_key,omitempty"`
	Control string `json:"control_key,omitempty"`
}

type Peer struct {
	ID      link.ID `json:"id"`
	Name    string  `json:"name"`
	Key     []byte  `json:"key"`
	Address string  `json:"address,omitempty"` // where it was last seen
}

// Path is a variable so tests can use another place.
var Path = func() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "Seam", "config.json"), err
}

// Load returns the saved settings on top of the defaults.
func Load() (Config, error) {
	c := Config{
		Port: link.DefaultPort, Host: Mac, ShareClipboard: true,
		PointerSpeed: 1, ScrollSpeed: 1,
		Command: "ctrl", Option: "alt", Control: "win",
	}
	p, err := Path()
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return c, err
	}
	if err == nil {
		if err := json.Unmarshal(b, &c); err != nil {
			return c, err
		}
	}
	if c.Host != PC {
		c.Host = Mac
	}
	if c.ID == (link.ID{}) {
		c.ID = link.NewID()
		return c, Save(c)
	}
	return c, nil
}

// Save replaces the file in one step, so a crash cannot leave half of it.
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
	if err := os.WriteFile(p+".new", append(b, '\n'), 0o600); err != nil {
		return err
	}
	// Windows refuses while another program, such as a virus scanner, reads it.
	for range 20 {
		if err = os.Rename(p+".new", p); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return err
}
