// Package doctrine is how an agent works: ATOMIC-OPS, RAPID, WrAPI hand-off
// and the completion gate as one canonical text, rendered per harness and
// installed as a managed block in the file the harness reads.
//
// It is not the ATOMIC of the identity pack, which is a way of analyzing.
package doctrine

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed doctrine.md
var source string

// Targets are the renderings: claude is the short block for a CLAUDE.md that
// is loaded every session, agents a full AGENTS.md (wrapi agent reads it
// too), szmelc-code adds the rules a small local model needs.
var Targets = []string{"claude", "agents", "szmelc-code"}

const (
	markBegin = "<!-- agentic:doctrine:begin -->"
	markEnd   = "<!-- agentic:doctrine:end -->"
	forPrefix = "<!-- for:"
	forEnd    = "<!-- end -->"
)

// ErrMarkers is a file whose managed block cannot be told apart from the rest.
var ErrMarkers = errors.New("broken doctrine markers")

// TargetFor picks the rendering for a file by its name.
func TargetFor(path string) string {
	if strings.HasPrefix(strings.ToUpper(filepath.Base(path)), "CLAUDE") {
		return "claude"
	}
	return "agents"
}

// Render is the doctrine for one target. In the source, lines between
// "<!-- for: A B -->" and "<!-- end -->" (or the next "for") belong to the
// named targets only; all others belong to every target.
func Render(target string) (string, error) {
	if !slices.Contains(Targets, target) {
		return "", fmt.Errorf("unknown target %q (one of: %s)", target, strings.Join(Targets, ", "))
	}
	var b strings.Builder
	keep := true
	for line := range strings.Lines(strings.ReplaceAll(source, "\r\n", "\n")) {
		trimmed := strings.TrimSpace(line)
		if names, ok := strings.CutPrefix(trimmed, forPrefix); ok {
			keep = slices.Contains(strings.Fields(strings.TrimSuffix(names, "-->")), target)
			continue
		}
		if trimmed == forEnd {
			keep = true
			continue
		}
		if keep {
			b.WriteString(line)
		}
	}
	return b.String(), nil
}

// Merge puts the rendering into text as the managed block: in place of the
// block that is there, else at the end. Everything outside stays as it is.
func Merge(text, target string) (string, error) {
	body, err := Render(target)
	if err != nil {
		return "", err
	}
	block := markBegin + "\n" + body + markEnd
	begins, ends := strings.Count(text, markBegin), strings.Count(text, markEnd)
	if begins == 0 && ends == 0 {
		switch {
		case text == "":
		case strings.HasSuffix(text, "\n"):
			text += "\n"
		default:
			text += "\n\n"
		}
		return text + block + "\n", nil
	}
	i, j := strings.Index(text, markBegin), strings.Index(text, markEnd)
	if begins != 1 || ends != 1 || j < i {
		return "", fmt.Errorf("%w: want one %s before one %s", ErrMarkers, markBegin, markEnd)
	}
	return text[:i] + block + text[j+len(markEnd):], nil
}

// Install merges the rendering into the file at path and reports whether it
// differed. With check nothing is written. A symlink stays a symlink, the
// mode of an existing file is kept, and the file lands whole.
func Install(path, target string, check bool) (changed bool, err error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	mode := os.FileMode(0o644)
	old, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if exists {
		info, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		mode = info.Mode().Perm()
	}
	text, err := Merge(string(old), target)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if exists && text == string(old) {
		return false, nil
	}
	if check {
		return true, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name()) // a no-op after the rename
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return false, err
	}
	return true, os.Rename(tmp.Name(), path)
}
