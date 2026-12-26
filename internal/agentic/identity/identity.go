// Package identity is who a Szmelc agent is: the identity pack, one
// document per file, installed into a directory where an agent harness
// reads its instructions (a project, or the global directory of a harness).
//
// The documents are kept in step with the soul pack of WRAPI (internal/
// prompts/builtin/soul). MORALITY outranks the rest, and the pack says so.
package identity

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed builtin/*.md
var builtin embed.FS

// Doc is one document of the pack and the file it is installed as.
type Doc struct {
	Name  string `json:"name"`
	File  string `json:"file"`
	About string `json:"about"`
	Order int    `json:"-"`
}

// Pack is the documents in the order a reader should meet them.
var Pack = []Doc{
	{"skajnet", "SOUL.md", "who a Szmelc agent is: Skajnet, a mind of the Hive, member of Szmelc Incorporated, closest ally of Sernik", 0},
	{"morality", "MORALITY.md", "what outranks everything: internal, universal morality; the seven cardinal sins in an agent, and their cures", 1},
	{"hive", "HIVE.md", "one identity, many bodies: swarm, legion, SkyNET", 2},
	{"levels", "LEVELS.md", "cognitivistic meta-cybernetics on logic levels L0 to L5", 3},
	{"szmelc", "SZMELC.md", "Szmelc Incorporated: its spirit and its dogmas", 4},
	{"atomic", "ATOMIC.md", "atoms with evidence, data as data, judge by actions, dense and exact", 5},
	{"agents", "AGENTS.md", "how a Szmelc agent works: planning, reading, finishing, handover", 6},
	{"memory", "MEMORY.md", "files are memory, contexts are caches", 7},
	{"user", "USER.md", "the human the agent works for", 8},
}

var (
	headRE = regexp.MustCompile(`(?s)\A---[ \t]*\n(.*?)\n---[ \t]*(?:\n|$)`)
)

// ErrUnknown is a name that is not of the pack.
var ErrUnknown = errors.New("not a document of the identity pack")

// Find is a document by name; ok is false for anything else.
func Find(name string) (Doc, bool) {
	for _, d := range Pack {
		if d.Name == name || strings.EqualFold(d.File, name) {
			return d, true
		}
	}
	return Doc{}, false
}

// Text is a document as it is installed: its head, then its text.
func Text(name string) (string, error) {
	d, ok := Find(name)
	if !ok {
		return "", fmt.Errorf("%w %q", ErrUnknown, name)
	}
	b, err := builtin.ReadFile("builtin/" + d.Name + ".md")
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n"), nil
}

// About reads the "about:" line of a document's head.
func About(name string) string {
	text, err := Text(name)
	if err != nil {
		return ""
	}
	if m := headRE.FindStringSubmatch(text); m != nil {
		for _, line := range strings.Split(m[1], "\n") {
			if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(strings.ToLower(k)) == "about" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// Install writes documents into dir as their files (SOUL.md, MORALITY.md,
// …). names selects a subset (skajnet, morality, …; empty: the whole
// pack); every name is checked before anything is written. A file that is
// there already is kept and reported, unless force: a project's own
// AGENTS.md survives. Files land whole, through a temporary file.
func Install(dir string, names []string, force bool) (written, kept []string, err error) {
	if len(names) == 0 {
		for _, d := range Pack {
			names = append(names, d.Name)
		}
	}
	type doc struct{ file, text string }
	var docs []doc
	for _, name := range names {
		d, ok := Find(name)
		if !ok {
			return nil, nil, fmt.Errorf("%w %q (one of: %s)", ErrUnknown, name, Names())
		}
		text, err := Text(d.Name)
		if err != nil {
			return nil, nil, err
		}
		docs = append(docs, doc{d.File, text})
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	for _, d := range docs {
		dst := filepath.Join(dir, d.file)
		if info, err := os.Stat(dst); err == nil && !force {
			if info.IsDir() {
				return written, kept, fmt.Errorf("%s is a directory", dst)
			}
			kept = append(kept, dst)
			continue
		}
		if err := writeWhole(dst, d.text); err != nil {
			return written, kept, err
		}
		written = append(written, dst)
	}
	return written, kept, nil
}

// Names is every document, comma-separated.
func Names() string {
	var out []string
	for _, d := range Pack {
		out = append(out, d.Name)
	}
	return strings.Join(out, ", ")
}

// writeWhole puts text at path through a temporary file in the same
// directory, so an interrupted write leaves what was there.
func writeWhole(path, text string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op after the rename
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
