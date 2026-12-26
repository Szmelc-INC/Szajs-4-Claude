package doctrine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	size := 0
	for _, target := range Targets { // from the shortest to the longest
		text, err := Render(target)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"## Atomic ops", "## Rapid", "## Hand off to WrAPI", "## Recovery and done"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", target, want)
			}
		}
		for _, bad := range []string{"<!--", "/home/", "@done", "\n\n\n"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s contains %q", target, bad)
			}
		}
		if len(text) <= size {
			t.Errorf("%s is not longer than the target before it", target)
		}
		size = len(text)
	}
	if _, err := Render("nope"); err == nil {
		t.Error("an unknown target was rendered")
	}
}

func TestTargetFor(t *testing.T) {
	for path, want := range map[string]string{
		"/x/CLAUDE.md": "claude", "CLAUDE.template.md": "claude", "AGENTS.md": "agents", "/claude/x.md": "agents",
	} {
		if got := TargetFor(path); got != want {
			t.Errorf("TargetFor(%s) = %s, want %s", path, got, want)
		}
	}
}

func TestInstall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	const before, after = "# Mine\r\nkeep, no newline at the end", "\n\n# Below\n"
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.md")
	if err := os.Symlink(path, link); err != nil {
		t.Skip(err)
	}
	read := func() string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if changed, err := Install(link, "agents", true); err != nil || !changed || read() != before {
		t.Fatalf("check: changed %v, err %v", changed, err)
	}
	if changed, err := Install(link, "agents", false); err != nil || !changed {
		t.Fatalf("install: changed %v, err %v", changed, err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode is %v", fi.Mode())
	}
	first := read()
	if changed, err := Install(path, "agents", false); err != nil || changed || read() != first {
		t.Errorf("second install: changed %v, err %v", changed, err)
	}
	if err := os.WriteFile(path, []byte(first+after), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(path, "claude", false); err != nil {
		t.Fatal(err)
	}
	if got := read(); !strings.HasPrefix(got, before) || !strings.HasSuffix(got, after) || got == first+after {
		t.Errorf("the text around the block changed, or the block did not:\n%s", got)
	}
}

func TestBrokenMarkers(t *testing.T) {
	for _, text := range []string{markBegin, markEnd, markEnd + markBegin, strings.Repeat(markBegin+markEnd, 2)} {
		if _, err := Merge(text, "agents"); !errors.Is(err, ErrMarkers) {
			t.Errorf("%q: err %v", text, err)
		}
	}
}

// The CLAUDE.md template carries the claude rendering.
func TestTemplateInStep(t *testing.T) {
	changed, err := Install("../../../harnesses/claude-code/CLAUDE.template.md", "claude", true)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("stale: run agentic doctrine install harnesses/claude-code/CLAUDE.template.md")
	}
}
