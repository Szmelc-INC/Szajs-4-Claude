// Package transcript finds Claude Code session transcripts and turns their
// JSONL lines into narration entries: the short text Claude writes between
// tool calls, each tagged with its time and the tools that followed it.
package transcript

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Entry is one narration line: the text block of one model response.
type Entry struct {
	ID       int       `json:"id"`
	Time     time.Time `json:"time"`
	Text     string    `json:"text"`
	Tools    []string  `json:"tools,omitempty"`
	Final    bool      `json:"final,omitempty"`
	Subagent bool      `json:"subagent,omitempty"`
	msgID    string
}

var nonAlnum = regexp.MustCompile(`[^a-zA-Z0-9]`)

// Slug is the folder name Claude Code gives a working directory under
// ~/.claude/projects: every character outside [A-Za-z0-9] becomes "-".
func Slug(dir string) string { return nonAlnum.ReplaceAllString(dir, "-") }

// ProjectsRoot honours CLAUDE_CONFIG_DIR like Claude Code does.
func ProjectsRoot() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "projects")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "projects")
}

// ProjectDir is the transcript folder for a working directory.
func ProjectDir(cwd string) string {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		abs = cwd
	}
	return filepath.Join(ProjectsRoot(), Slug(abs))
}

// Session is one transcript file.
type Session struct {
	ID       string    `json:"id"`
	Path     string    `json:"path"`
	Modified time.Time `json:"modified"`
	Size     int64     `json:"size"`
}

// ListSessions returns the transcripts in dir, newest first.
func ListSessions(dir string) ([]Session, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(matches))
	for _, m := range matches {
		st, err := os.Stat(m)
		if err != nil || st.IsDir() {
			continue
		}
		out = append(out, Session{
			ID:       strings.TrimSuffix(filepath.Base(m), ".jsonl"),
			Path:     m,
			Modified: st.ModTime(),
			Size:     st.Size(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	return out, nil
}

// Resolve turns a session id, a path, or "" (newest in cwd's project) into a path.
func Resolve(session, cwd string) (string, error) {
	if session != "" {
		if strings.ContainsRune(session, os.PathSeparator) || strings.HasSuffix(session, ".jsonl") {
			return session, nil
		}
		// An id: look in cwd's project first, then everywhere.
		p := filepath.Join(ProjectDir(cwd), session+".jsonl")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
		all, _ := filepath.Glob(filepath.Join(ProjectsRoot(), "*", session+".jsonl"))
		if len(all) > 0 {
			return all[0], nil
		}
		return "", os.ErrNotExist
	}
	list, err := ListSessions(ProjectDir(cwd))
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", os.ErrNotExist
	}
	return list[0].Path, nil
}

// Options decide which steps become entries.
type Options struct {
	Subagents bool // include sidechain (subagent) narration
	Final     bool // include final answers (end_turn text)
}

// Parser accumulates entries from transcript lines.
type Parser struct {
	Opt     Options
	entries []Entry
}

type rawLine struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	Timestamp   string `json:"timestamp"`
	Message     struct {
		ID         string          `json:"id"`
		StopReason string          `json:"stop_reason"`
		Content    json.RawMessage `json:"content"`
	} `json:"message"`
}

type block struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Name string `json:"name"`
}

var assistantTag = []byte(`"assistant"`)

// Feed parses one JSONL line and reports whether the entries changed.
func (p *Parser) Feed(line []byte) bool {
	// Cheap filter: most lines (requests, snapshots, tool results) are skipped
	// before any JSON decoding.
	if !bytes.Contains(line, assistantTag) {
		return false
	}
	var r rawLine
	if err := json.Unmarshal(line, &r); err != nil || r.Type != "assistant" {
		return false
	}
	if r.IsSidechain && !p.Opt.Subagents {
		return false
	}
	var blocks []block
	if err := json.Unmarshal(r.Message.Content, &blocks); err != nil {
		return false
	}
	ts, _ := time.Parse(time.RFC3339Nano, r.Timestamp)
	changed := false
	for _, b := range blocks {
		switch b.Type {
		case "text":
			text := strings.TrimSpace(b.Text)
			if text == "" {
				continue
			}
			final := r.Message.StopReason == "end_turn"
			if final && !p.Opt.Final {
				continue
			}
			p.entries = append(p.entries, Entry{
				ID:       len(p.entries) + 1,
				Time:     ts,
				Text:     text,
				Final:    final,
				Subagent: r.IsSidechain,
				msgID:    r.Message.ID,
			})
			changed = true
		case "tool_use", "server_tool_use":
			// Attach to the newest entry of the same response.
			for i := len(p.entries) - 1; i >= 0 && i >= len(p.entries)-4; i-- {
				if p.entries[i].msgID == r.Message.ID && r.Message.ID != "" {
					p.entries[i].Tools = append(p.entries[i].Tools, b.Name)
					p.entries[i].Final = false
					changed = true
					break
				}
			}
		}
	}
	return changed
}

// Entries returns the entries so far (shared slice: do not modify).
func (p *Parser) Entries() []Entry { return p.entries }

// Tail reads a growing transcript incrementally.
type Tail struct {
	Path    string
	P       *Parser
	off     int64
	partial []byte
}

// NewTail starts at the beginning of path.
func NewTail(path string, opt Options) *Tail { return &Tail{Path: path, P: &Parser{Opt: opt}} }

// Poll reads what was appended since the last call.
func (t *Tail) Poll() (bool, error) {
	f, err := os.Open(t.Path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	if st.Size() < t.off { // truncated or replaced: start over
		t.off, t.partial = 0, nil
		t.P.entries = nil
	}
	if st.Size() == t.off {
		return false, nil
	}
	if _, err := f.Seek(t.off, io.SeekStart); err != nil {
		return false, err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return false, err
	}
	t.off += int64(len(data))
	if len(t.partial) > 0 {
		data = append(t.partial, data...)
		t.partial = nil
	}
	changed := false
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		if t.P.Feed(data[:i]) {
			changed = true
		}
		data = data[i+1:]
	}
	if len(data) > 0 {
		t.partial = append([]byte(nil), data...)
	}
	return changed, nil
}

// ReadAll parses a whole transcript at once.
func ReadAll(path string, opt Options) ([]Entry, error) {
	t := NewTail(path, opt)
	if _, err := t.Poll(); err != nil {
		return nil, err
	}
	if len(t.partial) > 0 {
		t.P.Feed(t.partial)
	}
	return t.P.Entries(), nil
}
