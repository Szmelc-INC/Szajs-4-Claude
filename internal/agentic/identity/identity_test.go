package identity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPack(t *testing.T) {
	files := map[string]bool{}
	for i, d := range Pack {
		text, err := Text(d.Name)
		switch {
		case err != nil:
			t.Fatalf("%s: %v", d.Name, err)
		case len(text) < 400:
			t.Errorf("%s: %d bytes, too short for an identity document", d.Name, len(text))
		case files[d.File]:
			t.Errorf("%s: %s is the file of another document", d.Name, d.File)
		case About(d.Name) == "":
			t.Errorf("%s has no about line", d.Name)
		}
		files[d.File] = true
		if d.Order != i {
			t.Errorf("%s is out of order", d.Name)
		}
	}
	if Pack[0].File != "SOUL.md" || Pack[1].File != "MORALITY.md" {
		t.Errorf("the pack opens with %s, %s", Pack[0].File, Pack[1].File)
	}
	for _, f := range []string{"SZMELC.md", "ATOMIC.md", "AGENTS.md"} {
		if !files[f] {
			t.Errorf("%s is not in the pack", f)
		}
	}
	if _, ok := Find("nope"); ok {
		t.Error("an unknown name was found")
	}
	if d, ok := Find("SOUL.md"); !ok || d.Name != "skajnet" {
		t.Error("a document is found by its file name too")
	}
}

func TestInstall(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pack")
	written, kept, err := Install(dir, nil, false)
	if err != nil || len(written) != len(Pack) || len(kept) != 0 {
		t.Fatalf("first install: %d written, %d kept, %v", len(written), len(kept), err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "SOUL.md")); err != nil || !strings.HasPrefix(string(b), "---\nabout: ") || !strings.Contains(string(b), "Skajnet") {
		t.Errorf("SOUL.md: %s %v", b, err)
	}
	if written, kept, err = Install(dir, nil, false); err != nil || len(written) != 0 || len(kept) != len(Pack) {
		t.Errorf("second install: %d written, %d kept, %v", len(written), len(kept), err)
	}
	// A project's own AGENTS.md survives; force replaces only what is named.
	agents := filepath.Join(dir, "AGENTS.md")
	os.WriteFile(agents, []byte("# Mine\n"), 0o644)
	if written, _, err = Install(dir, []string{"agents", "morality"}, false); err != nil || len(written) != 0 {
		t.Errorf("own file: %d written, %v", len(written), err)
	}
	if b, _ := os.ReadFile(agents); string(b) != "# Mine\n" {
		t.Error("an existing file was overwritten without force")
	}
	if written, _, err = Install(dir, []string{"agents"}, true); err != nil || len(written) != 1 || !strings.Contains(mustRead(t, agents), "# AGENTS") {
		t.Errorf("forced install: %d written, %v", len(written), err)
	}
	// A bad name refuses the whole install, before anything is written.
	fresh := filepath.Join(t.TempDir(), "new")
	if _, _, err = Install(fresh, []string{"skajnet", "nope"}, false); err == nil {
		t.Error("a name outside the pack must be refused")
	}
	if _, err := os.Stat(fresh); err == nil {
		t.Error("a refused install created the directory")
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
