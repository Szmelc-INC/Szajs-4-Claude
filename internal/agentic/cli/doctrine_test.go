package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDoctrineCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AGENTS.md")
	exec := func(args ...string) error {
		var out bytes.Buffer
		root := NewRoot(&out, &out)
		root.SetArgs(args)
		return root.Execute()
	}
	var x ExitError
	if err := exec("doctrine", "install", path, "--check"); !errors.As(err, &x) || x.Code != 1 {
		t.Errorf("check of a missing file: %v", err)
	}
	if err := exec("doctrine", "install", path); err != nil {
		t.Fatal(err)
	}
	if err := exec("doctrine", "install", path, "--check"); err != nil {
		t.Errorf("check after install: %v", err)
	}
}

func TestWrapiPassthrough(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	bin := filepath.Join(t.TempDir(), "wrapi")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '[%s]' \"$a\"; done\ncat\nexit 7\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WRAPI_BIN", bin)
	for _, c := range []struct{ args, want string }{
		{"wrapi agent start --json --steps 5 x", "[agent][--steps][0][start][--json][--steps][5][x]"},
		{"wrapi agent -- start", "[agent][--steps][0][--][start]"},
		{"wrapi --help", "[help]"},
		{"wrapi ask --help", "[ask][--help]"},
		{"wrapi", ""},
	} {
		var out bytes.Buffer
		root := NewRoot(&out, &out)
		root.SetIn(strings.NewReader("<in>"))
		root.SetArgs(strings.Fields(c.args))
		err := root.Execute()
		var x ExitError
		if !errors.As(err, &x) || x.Code != 7 || x.Err != nil {
			t.Errorf("%s: err %v, want a quiet exit 7", c.args, err)
		}
		if out.String() != c.want+"<in>" {
			t.Errorf("%s: got %s, want %s", c.args, out.String(), c.want)
		}
	}
	t.Setenv("WRAPI_BIN", filepath.Join(t.TempDir(), "none"))
	root := NewRoot(&bytes.Buffer{}, &bytes.Buffer{})
	root.SetArgs([]string{"wrapi", "ask"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "wrapi not found") {
		t.Errorf("no wrapi: %v", err)
	}
}
