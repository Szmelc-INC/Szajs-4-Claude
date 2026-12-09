// Package config loads ctp's JSON config file.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Colors used by the TUI and the help output.
type Colors struct {
	Accent string `json:"accent"` // bar, tools, counters
	Live   string `json:"live"`   // LIVE badge background (black text)
	Muted  string `json:"muted"`  // HOLD badge, secondary text
	Danger string `json:"danger"` // errors
	Dim    string `json:"dim"`    // timestamps, hints
	Line   string `json:"line"`   // pane border between the strip and Claude
}

// TmuxKeys are tmux key names bound by `ctp split` (root table). Empty disables one.
type TmuxKeys struct {
	Prev   string `json:"prev"`
	Next   string `json:"next"`
	Live   string `json:"live"`
	Toggle string `json:"toggle"`
}

// Config is the whole file; every field has a default.
type Config struct {
	Rows      int      `json:"rows"`       // text rows in the top pane (pane height = rows + 1)
	Subagents bool     `json:"subagents"`  // include subagent narration
	Final     bool     `json:"final"`      // include final answers
	Markdown  bool     `json:"markdown"`   // render entries with glamour
	PollMS    int      `json:"poll_ms"`    // transcript poll interval
	Claude    string   `json:"claude"`     // command `ctp split` runs below the strip
	Keys      TmuxKeys `json:"tmux_keys"`  // global tmux bindings installed by split
	TmuxExtra []string `json:"tmux_extra"` // extra tmux commands for the private tmux ctp starts
	Colors    Colors   `json:"colors"`
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		Rows:     3,
		Final:    true,
		Markdown: true,
		PollMS:   250,
		Claude:   "claude",
		Keys:     TmuxKeys{Prev: "C-Up", Next: "C-Down", Live: "M-g", Toggle: "M-z"},
		Colors:   Colors{Accent: "#1f8a8a", Live: "#7fffd4", Muted: "#c0c0c0", Danger: "#b83a3a", Dim: "#6c6c6c", Line: "#262626"},
	}
}

// Path is $CTP_CONFIG, else $XDG_CONFIG_HOME/ctp/config.json, else ~/.config/ctp/config.json.
func Path() string {
	if p := os.Getenv("CTP_CONFIG"); p != "" {
		return p
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "ctp", "config.json")
}

// Load reads path over the defaults; a missing file is not an error.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), err
	}
	cfg.normalize()
	return cfg, nil
}

func (c *Config) normalize() {
	d := Default()
	if c.Rows < 1 || c.Rows > 40 {
		c.Rows = d.Rows
	}
	if c.PollMS < 50 || c.PollMS > 10000 {
		c.PollMS = d.PollMS
	}
	if c.Claude == "" {
		c.Claude = d.Claude
	}
	fill := func(v *string, def string) {
		if *v == "" {
			*v = def
		}
	}
	fill(&c.Colors.Accent, d.Colors.Accent)
	fill(&c.Colors.Live, d.Colors.Live)
	fill(&c.Colors.Muted, d.Colors.Muted)
	fill(&c.Colors.Danger, d.Colors.Danger)
	fill(&c.Colors.Dim, d.Colors.Dim)
	fill(&c.Colors.Line, d.Colors.Line)
}

// WriteDefault writes the defaults to path and refuses to overwrite.
func WriteDefault(path string) error {
	if _, err := os.Stat(path); err == nil {
		return errors.New("refusing to overwrite " + path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(Default(), "", "  ")
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
