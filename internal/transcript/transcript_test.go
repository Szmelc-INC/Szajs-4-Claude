package transcript

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"/home/u":                        "-home-u",
		"/home/u/.claude/jobs/x/tmp/e2e": "-home-u--claude-jobs-x-tmp-e2e",
		"/srv/my_app.v2":                 "-srv-my-app-v2",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReadAll(t *testing.T) {
	es, err := ReadAll("testdata/session.jsonl", Options{Final: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 3 {
		t.Fatalf("got %d entries, want 3: %+v", len(es), es)
	}
	if es[0].Text != "Step 1: reading the config." || len(es[0].Tools) != 1 || es[0].Tools[0] != "Read" {
		t.Errorf("entry 1 = %+v", es[0])
	}
	if got := es[1].Tools; len(got) != 2 || got[0] != "Edit" || got[1] != "Bash" {
		t.Errorf("entry 2 tools = %v", got)
	}
	if !es[2].Final || es[2].Text != "All done." {
		t.Errorf("entry 3 = %+v", es[2])
	}

	noFinal, _ := ReadAll("testdata/session.jsonl", Options{})
	if len(noFinal) != 2 {
		t.Errorf("without finals: %d entries, want 2", len(noFinal))
	}
	withSub, _ := ReadAll("testdata/session.jsonl", Options{Final: true, Subagents: true})
	if len(withSub) != 4 || !withSub[1].Subagent {
		t.Errorf("with subagents: %+v", withSub)
	}
}

func TestTailIncremental(t *testing.T) {
	data, _ := os.ReadFile("testdata/session.jsonl")
	path := filepath.Join(t.TempDir(), "s.jsonl")
	tail := NewTail(path, Options{Final: true})
	// Write in two chunks that split a line in the middle.
	cut := len(data) / 2
	if err := os.WriteFile(path, data[:cut], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tail.Poll(); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.Write(data[cut:])
	f.Close()
	changed, err := tail.Poll()
	if err != nil || !changed {
		t.Fatalf("second poll changed=%v err=%v", changed, err)
	}
	if n := len(tail.P.Entries()); n != 3 {
		t.Errorf("got %d entries after incremental read, want 3", n)
	}
}

func TestListSessionsNewestFirst(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a", "b"} {
		_ = os.WriteFile(filepath.Join(dir, n+".jsonl"), []byte("{}\n"), 0o644)
	}
	old := filepath.Join(dir, "a.jsonl")
	_ = os.Chtimes(old, mustTime(t, "2020-01-01T00:00:00Z"), mustTime(t, "2020-01-01T00:00:00Z"))
	ss, err := ListSessions(dir)
	if err != nil || len(ss) != 2 || ss[0].ID != "b" {
		t.Fatalf("ListSessions = %+v, %v", ss, err)
	}
}
