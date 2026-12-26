package autopilot

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

// recTasks records every change.
type recTasks struct {
	tasks []Task
	shows map[string]string
	sets  []string // "ID field field… | msg"
	logs  []string
	adds  []string
}

func (r *recTasks) List(context.Context) ([]Task, error) { return r.tasks, nil }
func (r *recTasks) Set(_ context.Context, id string, f []string, msg string) error {
	r.sets = append(r.sets, id+" "+strings.Join(f, " ")+" | "+msg)
	return nil
}
func (r *recTasks) LastLog(context.Context, string) string { return "" }
func (r *recTasks) Show(_ context.Context, id string) (string, error) {
	return r.shows[id], nil
}
func (r *recTasks) Log(_ context.Context, id, msg string) error {
	r.logs = append(r.logs, id+" "+msg)
	return nil
}
func (r *recTasks) Add(_ context.Context, kind, title, prio string, tags []string, body string) (string, error) {
	r.adds = append(r.adds, fmt.Sprintf("%s|%s|%s|%s|%s", kind, title, prio, strings.Join(tags, ","), body))
	return "T-0900", nil
}

type fakeWrapi struct {
	prepared []Workspace
	starts   []WrapiStart
	runs     []WrapiRun
	logs     map[string][]string
	drivers  []WrapiDriver
	startErr error
	removed  []string
}

func (f *fakeWrapi) Prepare(_ context.Context, w Workspace) error {
	f.prepared = append(f.prepared, w)
	return nil
}
func (f *fakeWrapi) Start(_ context.Context, s WrapiStart) (string, error) {
	if f.startErr != nil {
		return "", f.startErr
	}
	f.starts = append(f.starts, s)
	return fmt.Sprintf("run-%d", len(f.starts)), nil
}
func (f *fakeWrapi) Runs(context.Context) ([]WrapiRun, error) { return f.runs, nil }
func (f *fakeWrapi) Log(_ context.Context, id string, _ int) ([]string, error) {
	return f.logs[id], nil
}
func (f *fakeWrapi) Drivers(context.Context) ([]WrapiDriver, error) { return f.drivers, nil }
func (f *fakeWrapi) Remove(_ context.Context, w Workspace) error {
	f.removed = append(f.removed, w.Dir)
	return os.RemoveAll(w.Dir)
}

type recNotify struct{ titles []string }

func (n *recNotify) Notify(_ context.Context, _, title string, _ ...string) error {
	n.titles = append(n.titles, title)
	return nil
}

func laneEngine(t *testing.T, p plan.Result, tasks ...Task) (*Engine, *fakeUnits, *recTasks, *fakeWrapi) {
	t.Helper()
	e, u := engine(t, p)
	e.Cfg.Wrapi.Enabled = true
	e.Cfg.Wrapi.OutDir, e.Cfg.Wrapi.Worktree = t.TempDir(), t.TempDir()
	rt := &recTasks{tasks: tasks, shows: map[string]string{}}
	w := &fakeWrapi{logs: map[string][]string{}}
	e.Tasks, e.Wrapi = rt, w
	return e, u, rt, w
}

func TestLaneConfigDefaults(t *testing.T) {
	w := DefaultConfig().Wrapi
	if w.Enabled || w.Max != 4 || w.Attempts != 3 || w.Driver != "pool" || w.Timeout != "1h" || w.Patience != "10m" ||
		w.Steps != 0 || !slices.Equal(w.Tags, []string{"research", "chore", "chores", "via-wrapi"}) ||
		!slices.Equal(w.Roles, []string{RoleReview}) || w.Assignee != "wrapi" {
		t.Fatalf("defaults: %+v", w)
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "autopilot.json")
	_ = os.WriteFile(f, []byte(`{"wrapi_lane": {"enabled": true, "max": 2, "driver": "mercury"}}`), 0o644)
	c, err := LoadConfig(f)
	if err != nil || c.Wrapi.Max != 2 || c.Wrapi.Driver != "mercury" || c.Wrapi.Attempts != 3 || len(c.Wrapi.Tags) != 4 {
		t.Fatalf("partial file: %+v %v", c.Wrapi, err)
	}
	for bad, want := range map[string]string{
		`{"wrapi_lane": {"enabled": true, "tags": ["research", "wrapi"]}}`: "WrAPI development",
		`{"wrapi_lane": {"enabled": true, "roles": ["curator"]}}`:          "can't run on the lane",
		`{"wrapi_lane": {"enabled": true, "timeout": "soon"}}`:             "timeout",
		`{"wrapi_lane": {"enabled": true, "out_dir": "rel/dir"}}`:          "absolute",
	} {
		_ = os.WriteFile(f, []byte(bad), 0o644)
		if _, err := LoadConfig(f); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	_ = os.WriteFile(f, []byte(`{"wrapi_lane": {"enabled": false, "tags": ["wrapi"]}}`), 0o644)
	if _, err := LoadConfig(f); err != nil {
		t.Errorf("disabled lane is not checked: %v", err)
	}
}

func TestLaneQueueSplit(t *testing.T) {
	c := DefaultConfig()
	c.Wrapi.Enabled = true
	priv := task("T-0004", "todo", "P1", "autopilot research")
	priv.Vis = "private"
	person := task("T-0005", "todo", "P1", "autopilot chore")
	person.Assignee = "sernik"
	lock := task("T-0007", "todo", "P1", "autopilot chores")
	lock.Title = "🔒 keys"
	tasks := []Task{
		task("T-0001", "todo", "P1", "autopilot research"),
		task("T-0002", "todo", "P1", "autopilot"),
		task("T-0003", "todo", "P1", "autopilot wrapi"), // WrAPI dev work stays with Claude
		priv, person,
		task("T-0006", "todo", "P1", "research"), // not in the queue at all
		lock,                                     // private by title
		task("T-0008", "doing", "P1", "autopilot via-wrapi"),     // mid-run on Claude: stays there
		task("T-0009", "inbox", "P2", "autopilot via-wrapi top"), // lane
	}
	ids := func(items []Item) (out []string) {
		for _, i := range items {
			out = append(out, i.ID)
		}
		return
	}
	if got := ids(c.LaneQueue(tasks, nil)); !slices.Equal(got, []string{"T-0009", "T-0001"}) {
		t.Errorf("lane queue %v", got)
	}
	if got := ids(c.Rank(tasks, nil, false)); !slices.Equal(got, []string{"T-0008", "T-0002", "T-0003", "T-0004", "T-0005", "T-0007"}) {
		t.Errorf("claude queue %v", got)
	}
	c.Wrapi.Enabled = false
	if got := ids(c.Rank(tasks, nil, false)); len(got) != 8 || len(c.LaneQueue(tasks, nil)) != 0 {
		t.Errorf("lane off: claude %v", got)
	}
}

// The lane runs during a Claude budget hold, with its own cap, and never via Claude units.
func TestLaneSpawnDuringHold(t *testing.T) {
	var tasks []Task
	for i := 1; i <= 6; i++ {
		tasks = append(tasks, task(fmt.Sprintf("T-%04d", i), "todo", "P1", "autopilot research"))
	}
	e, u, rt, w := laneEngine(t, at("HIGH", 4, 0.98, 0.5), tasks...)
	rt.shows["T-0001"] = "---\nid: T-0001\n---\nFind the five best papers on X.\nrepo: ~/code/secret-place\nverify: list has 5 items\nnotes in " +
		home() + "/notes\n\n## Log\n- 2026-12-26 13:37 sernik: private note"
	if err := e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(w.starts) != 4 || len(u.jobs) != 0 {
		t.Fatalf("starts %d (want the lane cap 4), claude jobs %v", len(w.starts), u.jobs)
	}
	s := w.starts[0]
	if s.Driver != "pool" || s.Steps != 0 || s.Timeout != "1h" || s.Patience != "10m" {
		t.Errorf("start %+v", s)
	}
	if !strings.Contains(s.Brief, "Find the five best papers") || !strings.Contains(s.Brief, "verify: list has 5 items") ||
		strings.Contains(s.Brief, "secret-place") || strings.Contains(s.Brief, "private note") || !strings.Contains(s.Brief, "DONE:") ||
		strings.Contains(s.Brief, home()) || !strings.Contains(s.Brief, "notes in ~/notes") {
		t.Errorf("brief:\n%s", s.Brief)
	}
	ws := w.prepared[0]
	if ws.Repo == "" || !strings.HasPrefix(ws.Branch, "wrapi/T-0001-1") || !under(ws.Dir, e.Cfg.Wrapi.Worktree) {
		t.Errorf("repo workspace %+v", ws)
	}
	if p := w.prepared[1]; p.Repo != "" || !under(p.Dir, e.Cfg.Wrapi.OutDir) || !strings.Contains(p.Dir, "T-0002/1-") {
		t.Errorf("plain workspace %+v", p)
	}
	if !slices.ContainsFunc(rt.sets, func(l string) bool {
		return strings.HasPrefix(l, "T-0001 status=doing assignee=wrapi | wrapi run-1 on pool (attempt 1)")
	}) {
		t.Errorf("sets %v", rt.sets)
	}
	if rows := e.laneRuns(); len(rows) != 4 || rows[0].Status != "active" {
		t.Errorf("runs.tsv %+v", rows)
	}
	if c := e.counts()["pool"]; c.req != 4 {
		t.Errorf("counts %+v", c)
	}
	// stopped stops both lanes
	_ = e.St.Touch("stopped")
	w.starts = nil
	_ = e.Tick(context.Background())
	if len(w.starts) != 0 {
		t.Error("lane ran while the autopilot is stopped")
	}
}

func seedRun(t *testing.T, e *Engine, rows ...laneRun) {
	t.Helper()
	if err := e.saveRuns(rows); err != nil {
		t.Fatal(err)
	}
}

func TestLaneDone(t *testing.T) {
	e, _, rt, w := laneEngine(t, at("HIGH", 0, 0.1, 0.5),
		task("T-0001", "doing", "P1", "autopilot research top"), task("T-0002", "doing", "P1", "autopilot chore"))
	rt.tasks[0].Assignee, rt.tasks[1].Assignee = "wrapi", "wrapi"
	start := time.Now().Add(-30 * time.Minute).Unix()
	seedRun(t, e, laneRun{Task: "T-0001", Run: "r1", Driver: "pool", Attempt: 1, Started: start, Status: "active", Dir: "/out/T-0001/1-1"},
		laneRun{Task: "T-0002", Run: "r2", Driver: "pool", Attempt: 1, Started: start, Status: "active", Dir: "/wt/T-0002-1", Branch: "wrapi/T-0002-1", Repo: "/repo"})
	w.runs = []WrapiRun{{ID: "r1", Status: "done", Driver: "mercury", Text: "DONE: papers.md — five papers"}, {ID: "r2", Status: "done"}}
	w.logs["r1"] = []string{"12-26 14:00:01 1 read x", "12-26 14:00:02 2 reply timed out", "12-26 14:00:03 3 done"}
	e.laneTick(context.Background(), rt.tasks)
	joined := strings.Join(rt.sets, "\n")
	if !strings.Contains(joined, "T-0001 status=todo assignee= tags=autopilot,top,verify,via-wrapi-done | wrapi done → Claude verifies") ||
		!strings.Contains(joined, "T-0002 status=todo assignee= tags=autopilot,verify,via-wrapi-done,verify-diff") {
		t.Errorf("sets:\n%s", joined)
	}
	if !strings.Contains(strings.Join(rt.logs, "\n"), "T-0001 wrapi r1 done on mercury: DONE: papers.md — five papers — out: /out/T-0001/1-1") ||
		!strings.Contains(strings.Join(rt.logs, "\n"), "worktree: /wt/T-0002-1 (branch wrapi/T-0002-1") {
		t.Errorf("logs %v", rt.logs)
	}
	if rows := e.laneRuns(); rows[0].Status != "done" || rows[1].Status != "done" {
		t.Errorf("rows %+v", rows)
	}
	r := e.ratings()
	if r[[2]string{"mercury", "reliability"}].n != 1 || r[[2]string{"mercury", "speed"}].n != 1 {
		t.Errorf("ratings %v", r)
	}
	es := e.LaneErrors(10, "")
	if len(es) != 1 || es[0].Driver != "mercury" || len(es[0].Before) != 1 || len(es[0].After) != 1 || !strings.HasSuffix(es[0].TS[:19], "12-26T14:00:02") {
		t.Errorf("journal %+v", es)
	}
}

func TestLaneFailRetriesThenHandsToClaude(t *testing.T) {
	e, _, rt, w := laneEngine(t, at("HIGH", 0, 0.1, 0.5), task("T-0001", "doing", "P1", "autopilot research"))
	rt.tasks[0].Assignee = "wrapi"
	w.drivers = []WrapiDriver{{Site: "mercury", Score: 90}, {Site: "lumo", Score: 80, Cooldown: 30}, {Site: "low", Score: 40},
		{Site: "ex", Score: 85, Excluded: "broken"}, {Site: "chatgpt", Score: 70}}
	old := time.Now().Add(-20 * time.Minute).Unix()
	seedRun(t, e, laneRun{Task: "T-0001", Run: "r1", Driver: "pool", Attempt: 1, Started: old, Status: "active", Dir: "/o/1"})
	w.runs = []WrapiRun{{ID: "r1", Status: "failed", Text: "site refused"}}
	e.laneTick(context.Background(), rt.tasks)
	if len(w.starts) != 1 || w.starts[0].Driver != "mercury" {
		t.Fatalf("retry 1: %+v", w.starts)
	}
	rows := e.laneRuns()
	if rows[0].Status != "failed" || rows[1].Attempt != 2 || rows[1].Status != "active" || e.counts()["pool"].err != 1 {
		t.Fatalf("rows %+v counts %v", rows, e.counts())
	}
	// attempt 2 fails → the best driver not used yet
	rows[1].Started = old
	seedRun(t, e, rows...)
	w.runs = append(w.runs, WrapiRun{ID: "run-1", Status: "stopped"})
	e.laneTick(context.Background(), rt.tasks)
	if len(w.starts) != 2 || w.starts[1].Driver != "chatgpt" {
		t.Fatalf("retry 2: %+v", w.starts)
	}
	// attempt 3 fails → Claude lane
	rows = e.laneRuns()
	rows[2].Started = old
	seedRun(t, e, rows...)
	w.runs = append(w.runs, WrapiRun{ID: "run-2", Status: "interrupted"})
	rt.sets = nil
	e.laneTick(context.Background(), rt.tasks)
	if len(w.starts) != 2 || len(rt.sets) != 1 ||
		!strings.Contains(rt.sets[0], "T-0001 status=todo assignee= tags=autopilot | lane: wrapi failed 3× → claude") {
		t.Fatalf("hand-off: starts %d sets %v", len(w.starts), rt.sets)
	}
	if rows := e.laneRuns(); rows[2].Status != "handed" {
		t.Errorf("rows %+v", rows)
	}
	handed := task("T-0001", "todo", "P1", "autopilot")
	if q := e.Cfg.Rank([]Task{handed}, nil, false); len(q) != 1 {
		t.Error("handed task is not on the Claude queue")
	}
}

func TestLaneFastFailuresStopLane(t *testing.T) {
	e, u, rt, w := laneEngine(t, at("HIGH", 1, 0.1, 0.5),
		task("T-0001", "todo", "P1", "autopilot research"), task("T-0002", "todo", "P1", "autopilot chore"),
		task("T-0003", "todo", "P1", "autopilot chores"), task("T-0004", "todo", "P1", "autopilot"))
	n := &recNotify{}
	e.Notify = n
	w.startErr = errors.New("wrapi: connection refused")
	_ = e.St.Put("rank.for", time.Now().Unix()+200*60)
	for i := range 3 { // one failure per tick: one bad minute does not stop the lane
		if err := e.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := e.St.Int("wrapi/fastfail", 0); got != int64(i+1) {
			t.Fatalf("tick %d: fastfail %d", i, got)
		}
		u.running = nil
	}
	if !e.St.Has("wrapi/stopped") || len(n.titles) != 1 || e.St.Has("stopped") {
		t.Fatalf("lane stopped=%v autopilot stopped=%v notes %v", e.St.Has("wrapi/stopped"), e.St.Has("stopped"), n.titles)
	}
	if len(u.jobs) == 0 || u.jobs[0].ID != "T-0004" {
		t.Errorf("the Claude lane goes on: %+v", u.jobs)
	}
	for _, s := range rt.sets {
		if strings.Contains(s, "assignee=wrapi") {
			t.Errorf("claimed without a run: %s", s)
		}
	}
	if err := e.SetLane(true); err != nil || e.St.Has("wrapi/stopped") || e.St.Has("wrapi/fastfail") {
		t.Error("start does not clear the lane stop")
	}
}

func TestRateStep(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	if v, n := RateStep(0, 0, 6, 1); n != 1 || !near(v, 1.2) { // α = clamp(1/2) = 0.2
		t.Errorf("first: %v %d", v, n)
	}
	if v, _ := RateStep(0, 0, 6, 3); !near(v, 0.4) { // w = 1/(1+2)
		t.Errorf("rho 3 up: %v", v)
	}
	if v, _ := RateStep(5, 0, -5, 3); !near(v, 3) { // w only when the score is above the value
		t.Errorf("rho 3 down: %v", v)
	}
	if v, _ := RateStep(0, 9, 10, 1); !near(v, 1/11.0*10) { // α = 1/11
		t.Errorf("n=10: %v", v)
	}
	if v, _ := RateStep(0, 999, 10, 1); !near(v, 0.2) { // floor 0.02
		t.Errorf("floor: %v", v)
	}
	c := map[string]driverCount{"a": {10, 5}, "b": {10, 0}}
	if r := rho(c, "a"); !near(r, 2) || rho(c, "b") != 0 || rho(map[string]driverCount{}, "x") != 1 {
		t.Errorf("rho a=%v", r)
	}
	e, _, _, _ := laneEngine(t, plan.Result{})
	if _, err := e.Rate("mercury", "vibes", 5, ""); err == nil {
		t.Error("bad metric accepted")
	}
	if _, err := e.Rate("mercury", "quality", 11, ""); err == nil {
		t.Error("score 11 accepted")
	}
	if v, err := e.Rate("mercury", "quality", 5, "ok"); err != nil || !near(v, 1) {
		t.Errorf("rate: %v %v", v, err)
	}
	if rs := e.Ratings(); len(rs) != 1 || rs[0].Overall != 1 || rs[0].N["quality"] != 1 {
		t.Errorf("ratings %+v", rs)
	}
}

func TestReviewOnLane(t *testing.T) {
	priv := task("T-0002", "todo", "P1", "autopilot")
	priv.Vis = "private"
	priv.Title = "secret plan"
	e, u, rt, w := laneEngine(t, at("HIGH", 2, 0.1, 0.5), task("T-0001", "todo", "P1", "autopilot"), priv)
	e.Cfg.Limits.ReviewEveryS = 3600
	_ = e.St.Put("rank.for", time.Now().Unix()+200*60)
	if err := e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(w.starts) != 1 || slices.ContainsFunc(u.jobs, func(j Job) bool { return j.ID == RoleReview }) {
		t.Fatalf("review: lane %d, claude %+v", len(w.starts), u.jobs)
	}
	files := w.prepared[0].Files
	if !strings.Contains(files["tasks.json"], "T-0001") || strings.Contains(files["tasks.json"], "secret plan") ||
		!strings.Contains(w.starts[0].Brief, "tasks.sz") {
		t.Errorf("review inputs: %v", files["tasks.json"])
	}
	// a failed start does not eat the day's review
	w2 := *w
	w2.startErr = errors.New("down")
	e.Wrapi = &w2
	_ = e.St.Remove("review.last")
	_ = e.saveRuns(nil)
	e.laneTick(context.Background(), rt.tasks)
	if e.St.Has("review.last") {
		t.Error("review.last kept after a failed start")
	}
	e.Wrapi = w
	_ = e.St.Remove("wrapi/fastfail")
	_ = e.saveRuns(rows0(t, e, w))
	// done → a verify task for Claude, nothing applied
	rows := e.laneRuns()
	w.runs = []WrapiRun{{ID: rows[0].Run, Status: "done", Driver: "mercury"}}
	e.laneTick(context.Background(), rt.tasks)
	if len(rt.adds) != 1 || !strings.Contains(rt.adds[0], "|P1|autopilot,verify,via-wrapi-done|") {
		t.Errorf("adds %v", rt.adds)
	}
	// handed to Claude after failures → the Claude review runs on the next tick
	_ = e.St.Touch("wrapi/review.claude")
	_ = e.St.Remove("review.last")
	u.jobs = nil
	_ = e.Tick(context.Background())
	if !slices.ContainsFunc(u.jobs, func(j Job) bool { return j.ID == RoleReview }) || e.St.Has("wrapi/review.claude") {
		t.Errorf("claude review: %+v", u.jobs)
	}
}

func TestVerifyRunsEco(t *testing.T) {
	e, u := engine(t, at("MAX", 2, 0.1, 0.5), task("T-0001", "todo", "P1", "autopilot verify"),
		task("T-0002", "todo", "P1", "autopilot verify verify-diff"))
	_ = e.St.Put("rank.for", time.Now().Unix()+200*60)
	_ = e.Tick(context.Background())
	if len(u.jobs) != 2 {
		t.Fatalf("jobs %+v", u.jobs)
	}
	for _, j := range u.jobs {
		eco := j.Model == e.Cfg.Models.Eco && j.Effort == "low"
		if eco != (j.ID == "T-0001") {
			t.Errorf("%s: model %s effort %s", j.ID, j.Model, j.Effort)
		}
	}
}

func TestLaneClean(t *testing.T) {
	e, _, _, w := laneEngine(t, plan.Result{})
	in := filepath.Join(e.Cfg.Wrapi.OutDir, "T-0001", "1-1")
	_ = os.MkdirAll(in, 0o755)
	outside := t.TempDir()
	seedRun(t, e, laneRun{Task: "T-0001", Run: "r1", Status: "done", Dir: in},
		laneRun{Task: "T-0001", Run: "r2", Status: "failed", Dir: outside},
		laneRun{Task: "T-0001", Run: "r3", Status: "active", Dir: filepath.Join(e.Cfg.Wrapi.OutDir, "T-0001", "3-1")})
	gone, err := e.Clean(context.Background(), "T-0001")
	if len(gone) != 1 || gone[0] != in || err == nil || !strings.Contains(err.Error(), "left alone") {
		t.Fatalf("gone %v err %v", gone, err)
	}
	if _, err := os.Stat(outside); err != nil || len(w.removed) != 1 {
		t.Error("touched a dir outside the lane roots or an active run")
	}
}

func TestTaskBody(t *testing.T) {
	body, repo := taskBody("---\nid: T-1\ntags: [a]\n---\nDo X.\n  repo: ~/code/Y\nThen Z.\n## Log\n- x")
	if body != "Do X.\nThen Z." || repo != "~/code/Y" {
		t.Errorf("%q %q", body, repo)
	}
}

// The real backend never asks WrAPI for network access or extra mounts.
func TestCLIWrapiStartArgs(t *testing.T) {
	dir := t.TempDir()
	argv := filepath.Join(dir, "argv")
	bin := filepath.Join(dir, "wrapi")
	_ = os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > "+argv+"\ncat > "+argv+".in\necho '{\"id\":\"agent-1\",\"unit\":\"wrapi-agent-1\"}'\n"), 0o755)
	id, err := CLIWrapi{Cmd: bin}.Start(context.Background(), WrapiStart{Dir: "/x", Driver: "pool", Brief: "$HOME do it", Timeout: "1h", Patience: "10m"})
	if err != nil || id != "agent-1" {
		t.Fatalf("%q %v", id, err)
	}
	b, _ := os.ReadFile(argv)
	got := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := []string{"agent", "start", "--json", "--no-color", "--steps", "0", "--timeout", "1h", "--patience", "10m",
		"--driver", "pool", "-C", "/x", "-"}
	if !slices.Equal(got, want) || slices.Contains(got, "--") || slices.Contains(got, "--net") {
		t.Errorf("argv %q", got)
	}
	if in, _ := os.ReadFile(argv + ".in"); string(in) != "$HOME do it" {
		t.Errorf("stdin %q", in)
	}
}

// rows0 is the review run of TestReviewOnLane again (it was cleared for the failed-start check).
func rows0(t *testing.T, e *Engine, w *fakeWrapi) []laneRun {
	t.Helper()
	return []laneRun{{Task: RoleReview, Run: "run-1", Driver: "pool", Attempt: 1, Started: time.Now().Unix(), Status: "active", Dir: w.prepared[0].Dir}}
}

// A task dropped or finished while its run went on is left alone.
func TestLaneLeavesChangedTasks(t *testing.T) {
	e, _, rt, w := laneEngine(t, plan.Result{}, task("T-0001", "dropped", "P1", "autopilot research"),
		task("T-0002", "done", "P1", "autopilot chore"))
	old := time.Now().Add(-20 * time.Minute).Unix()
	seedRun(t, e, laneRun{Task: "T-0001", Run: "r1", Driver: "pool", Attempt: 1, Started: old, Status: "active", Dir: "/o/1"},
		laneRun{Task: "T-0002", Run: "r2", Driver: "pool", Attempt: 1, Started: old, Status: "active", Dir: "/o/2"})
	w.runs = []WrapiRun{{ID: "r1", Status: "done"}, {ID: "r2", Status: "failed"}}
	e.laneTick(context.Background(), rt.tasks)
	if len(rt.sets) != 0 || len(w.starts) != 0 || len(rt.logs) != 2 {
		t.Fatalf("sets %v starts %d logs %v", rt.sets, len(w.starts), rt.logs)
	}
	if rows := e.laneRuns(); rows[0].Status != "done" || rows[1].Status != "failed" {
		t.Errorf("rows %+v", rows)
	}
}
