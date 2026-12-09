package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingIsDefault(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil || cfg.Rows != 3 || cfg.Keys.Prev != "C-Up" {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestLoadOverridesAndNormalizes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	_ = os.WriteFile(p, []byte(`{"rows": 99, "final": false, "colors": {"accent": "#123456"}}`), 0o644)
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Rows != 3 || cfg.Final || cfg.Colors.Accent != "#123456" || cfg.Colors.Live != "#7fffd4" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestWriteDefaultRefusesOverwrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x", "c.json")
	if err := WriteDefault(p); err != nil {
		t.Fatal(err)
	}
	if err := WriteDefault(p); err == nil {
		t.Error("second WriteDefault should refuse")
	}
}
