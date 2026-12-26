package autopilot

// The WrAPI lane: queue tasks tagged with one of wrapi_lane.tags (and the
// roles in wrapi_lane.roles) run as sandboxed `wrapi agent` runs on free web
// AIs instead of Claude workers. The lane has its own cap; the Claude budget
// (hold, kill, spawn stop, ranker gate) does not limit it.
//
// WrAPI agents are less trusted than Claude: every run gets a fresh throw-away
// directory (a repo task: its own worktree and branch wrapi/<ID>-<attempt>
// from origin/main), never the network, never a secret; the lane never
// pushes, merges, tags or sets a task done. A finished run sends the task
// back to the Claude lane tagged `verify`, where a worker reviews the output
// (eco for plain outputs, normal for diffs) and rates the driver. Failed runs
// retry on the best ranked driver not used yet; after `attempts` runs the task
// is handed to the Claude lane.
//
// State, under <state_dir>/wrapi/:
//
//	runs.tsv      task run driver attempt started status dir branch repo
//	              (status: active done failed fastfail handed)
//	ratings.tsv   driver metric value n  (value = EMA in -10..10)
//	counts.tsv    driver requests errors
//	errors.jsonl  one WrapiError per error line seen in a run log
//	max, stopped, fastfail, review.claude (the next daily review runs on Claude)

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Tags the lane sets on the tasks it hands back.
const (
	TagVerify     = "verify"         // a WrAPI result waits for a Claude review
	TagVerifyDiff = "verify-diff"    // … and it is a diff in a worktree (not eco)
	TagWrapiDone  = "via-wrapi-done" // WrAPI did the work: the daily review spot-checks these
)

// Metrics a driver is rated on (`autopilot wrapi rate`).
var Metrics = []string{"quality", "speed", "reliability", "instructions", "honesty"}

const (
	laneFastS    = 120 // a run that ends sooner without a result is a fast failure
	laneFastStop = 3   // consecutive fast failures that pause the lane
	laneLogLines = 2000
	laneKeepRows = 500
)

var laneErrRe = regexp.MustCompile(`(?i)error|timeout|timed out|refused|failed|not submitted|rate.?limit|captcha`)

// laneRun is one row of runs.tsv.
type laneRun struct {
	Task, Run, Driver string
	Attempt           int
	Started           int64
	Status            string
	Dir, Branch, Repo string
}

// WrapiError is one entry of errors.jsonl. Before and after are the log lines
// around the error, up to the neighbouring errors (40 at most each).
type WrapiError struct {
	TS      string   `json:"ts"`
	Run     string   `json:"run"`
	Task    string   `json:"task"`
	Driver  string   `json:"driver"`
	Error   string   `json:"error"`
	Before  []string `json:"before"`
	After   []string `json:"after"`
	Attempt int      `json:"attempt"`
}

// takes reports whether a queue task belongs to the lane: one of the exact
// lane tags, not private, not claimed by someone else, not mid-run on Claude.
func (w Wrapi) takes(t Task) bool {
	if !w.Enabled || private(t) || t.Status == "doing" ||
		!slices.ContainsFunc(t.Tags, func(g string) bool { return slices.Contains(w.Tags, g) }) {
		return false
	}
	return t.Assignee == "" || t.Assignee == w.Assignee
}

// private items never leave the machine.
func private(t Task) bool {
	return t.Vis == "private" || slices.Contains(t.Tags, "private") || strings.Contains(t.Title, "🔒")
}

func (e *Engine) laneOn() bool { return e.Cfg.Wrapi.Enabled && e.Wrapi != nil }

// reviewOnLane: the daily review runs on the lane, not on Claude.
func (e *Engine) reviewOnLane() bool {
	return e.laneOn() && slices.Contains(e.Cfg.Wrapi.Roles, RoleReview) &&
		!e.St.Has("wrapi/stopped") && !e.St.Has("wrapi/review.claude")
}

// LaneMax is the lane cap: state file, else config.
func (e *Engine) LaneMax() int { return int(e.St.Int("wrapi/max", int64(e.Cfg.Wrapi.Max))) }

func (e *Engine) laneRuns() []laneRun {
	var out []laneRun
	b, _ := os.ReadFile(e.St.path("wrapi/runs.tsv"))
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, "\t")
		if len(f) < 9 {
			continue
		}
		a, _ := strconv.Atoi(f[3])
		s, _ := strconv.ParseInt(f[4], 10, 64)
		out = append(out, laneRun{f[0], f[1], f[2], a, s, f[5], f[6], f[7], f[8]})
	}
	return out
}

func (e *Engine) saveRuns(rows []laneRun) error {
	rows = rows[max(0, len(rows)-laneKeepRows):]
	var b strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%d\t%d\t%s\t%s\t%s\t%s\n", r.Task, r.Run, r.Driver, r.Attempt, r.Started, r.Status, r.Dir, r.Branch, r.Repo)
	}
	return e.St.Put("wrapi/runs.tsv", strings.TrimSuffix(b.String(), "\n"))
}

func activeRun(rows []laneRun, id string) bool {
	return slices.ContainsFunc(rows, func(r laneRun) bool { return r.Task == id && r.Status == "active" })
}

// cycle is the rows of the task's current lane cycle (after its last done or handed run).
func cycle(rows []laneRun, id string) []laneRun {
	var out []laneRun
	for _, r := range rows {
		if r.Task != id {
			continue
		}
		if r.Status == "done" || r.Status == "handed" {
			out = nil
			continue
		}
		out = append(out, r)
	}
	return out
}

// laneTick is the lane's part of a tick: reconcile ended runs, then start new
// ones up to the lane cap. tasks is a fresh listing.
func (e *Engine) laneTick(ctx context.Context, tasks []Task) {
	if !e.laneOn() || e.St.Has("wrapi/stopped") {
		return
	}
	release, _, err := e.St.lock("wrapi/lock", true)
	if err != nil {
		e.St.Log("wrapi lock FAILED: %v", err)
		return
	}
	defer release()
	rows := e.laneRuns()
	rows, ended := e.reconcile(ctx, rows, tasks)
	// A claim without a run on record (crash between start and bookkeeping) goes back to the queue.
	for _, t := range tasks {
		if t.Kind == "task" && t.Status == "doing" && t.Assignee == e.Cfg.Wrapi.Assignee && !activeRun(rows, t.ID) && !ended[t.ID] &&
			slices.ContainsFunc(t.Tags, func(g string) bool { return slices.Contains(e.Cfg.Wrapi.Tags, g) }) {
			_ = e.Tasks.Set(ctx, t.ID, []string{"status=todo", "assignee="}, "wrapi lane: no run on record → back to the queue")
		}
	}
	slots := e.LaneMax()
	for _, r := range rows {
		if r.Status == "active" {
			slots--
		}
	}
	now := e.St.Now()
	if every := time.Duration(e.Cfg.Limits.ReviewEveryS) * time.Second; slots > 0 && every > 0 && e.reviewOnLane() &&
		!activeRun(rows, RoleReview) && now.Sub(e.St.ModTime("review.last")) > every {
		_ = e.St.Touch("review.last")
		if rows, err = e.laneStart(ctx, rows, Task{ID: RoleReview, Title: "daily review"}, tasks, 1, e.Cfg.Wrapi.Driver); err == nil {
			slots--
		} else {
			_ = e.St.Remove("review.last") // retry on the next tick, on Claude if the lane stops
		}
	}
	for _, it := range e.Cfg.LaneQueue(tasks, e.St.scores()) {
		if slots <= 0 || e.St.Has("wrapi/stopped") {
			break
		}
		if activeRun(rows, it.ID) {
			continue
		}
		attempt := 1
		if c := cycle(rows, it.ID); len(c) > 0 {
			attempt = c[len(c)-1].Attempt + 1
		}
		if rows, err = e.laneStart(ctx, rows, it.Task, tasks, attempt, e.Cfg.Wrapi.Driver); err != nil {
			break // one failure per tick: a short WrAPI outage must not stop the lane at once
		}
		slots--
	}
	if err := e.saveRuns(rows); err != nil {
		e.St.Log("wrapi runs.tsv FAILED: %v", err)
	}
}

// laneStart prepares a fresh workspace and starts one run.
func (e *Engine) laneStart(ctx context.Context, rows []laneRun, t Task, tasks []Task, attempt int, driver string) ([]laneRun, error) {
	w, now := e.Cfg.Wrapi, e.St.Now()
	ws := Workspace{Dir: filepath.Join(w.OutDir, t.ID, fmt.Sprintf("%d-%d", attempt, now.Unix()))}
	var brief string
	var err error
	if t.ID == RoleReview {
		ws.Files = e.reviewFiles(tasks)
		brief, err = e.Cfg.Prompt("wrapi-review", PromptData{ID: t.ID, Title: t.Title})
	} else {
		var text string
		if text, err = e.Tasks.Show(ctx, t.ID); err == nil {
			body, repo := taskBody(text)
			if repo != "" {
				ws.Repo = expand(repo)
				ws.Branch = fmt.Sprintf("wrapi/%s-%d", t.ID, attempt)
				ws.Dir = filepath.Join(w.Worktree, fmt.Sprintf("%s-%d", t.ID, attempt))
				if slices.ContainsFunc(rows, func(r laneRun) bool { return r.Branch == ws.Branch }) {
					ws.Branch += fmt.Sprintf("-%d", now.Unix())
					ws.Dir += fmt.Sprintf("-%d", now.Unix())
				}
			}
			h := home() // no private paths to a web site
			brief, err = e.Cfg.Prompt("wrapi", PromptData{ID: t.ID, Title: strings.ReplaceAll(t.Title, h, "~"),
				Body: strings.ReplaceAll(body, h, "~"), Repo: repo != ""})
		}
	}
	run := ""
	if err == nil {
		err = e.Wrapi.Prepare(ctx, ws)
	}
	if err == nil {
		run, err = e.Wrapi.Start(ctx, WrapiStart{Dir: ws.Dir, Driver: driver, Brief: brief, Steps: w.Steps, Timeout: w.Timeout, Patience: w.Patience})
	}
	if err != nil {
		e.St.Log("wrapi start FAILED %s on %s: %v", t.ID, driver, err)
		e.laneFastFailure(ctx, t.ID)
		return rows, err
	}
	rows = append(rows, laneRun{Task: t.ID, Run: run, Driver: driver, Attempt: attempt, Started: now.Unix(), Status: "active",
		Dir: ws.Dir, Branch: ws.Branch, Repo: ws.Repo})
	e.count(driver, 1, 0)
	if !IsRole(t.ID) {
		_ = e.Tasks.Set(ctx, t.ID, []string{"status=doing", "assignee=" + w.Assignee},
			fmt.Sprintf("wrapi %s on %s (attempt %d)", run, driver, attempt))
	}
	e.St.Log("wrapi spawn %s run=%s driver=%s attempt=%d", t.ID, run, driver, attempt)
	return rows, nil
}

// reconcile handles the active runs that ended; ended has their tasks.
func (e *Engine) reconcile(ctx context.Context, rows []laneRun, tasks []Task) ([]laneRun, map[string]bool) {
	ended := map[string]bool{}
	if !slices.ContainsFunc(rows, func(r laneRun) bool { return r.Status == "active" }) {
		return rows, ended
	}
	list, err := e.Wrapi.Runs(ctx)
	if err != nil {
		e.St.Log("wrapi ps FAILED: %v", err)
		for _, r := range rows {
			ended[r.Task] = ended[r.Task] || r.Status == "active" // unknown: leave their claims alone
		}
		return rows, ended
	}
	byID := map[string]Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	runs := map[string]WrapiRun{}
	for _, r := range list {
		runs[r.ID] = r
	}
	now := e.St.Now().Unix()
	for i := 0; i < len(rows); i++ { // retries append rows
		r := rows[i]
		if r.Status != "active" {
			continue
		}
		x, ok := runs[r.Run]
		switch {
		case !ok && now-r.Started < 300:
			continue // not listed yet
		case !ok:
			x = WrapiRun{ID: r.Run, Status: "failed", Text: "run vanished from wrapi agent ps"}
		case x.Status == "done":
			rows[i], ended[r.Task] = e.laneDone(ctx, r, x, byID[r.Task]), true
			continue
		case x.Status != "failed" && x.Status != "stopped" && x.Status != "interrupted":
			continue // queued, running
		}
		rows, ended[r.Task] = e.laneFail(ctx, rows, i, x, byID[r.Task], tasks), true
	}
	return rows, ended
}

func (r laneRun) driverOf(x WrapiRun) string { return cmp.Or(x.Driver, r.Driver) }

// owned: the lane still holds the task (nobody dropped, finished or took it meanwhile).
func (e *Engine) owned(t Task) bool {
	return t.Status == "doing" && t.Assignee == e.Cfg.Wrapi.Assignee
}

func (e *Engine) laneDone(ctx context.Context, r laneRun, x WrapiRun, t Task) laneRun {
	r.Status = "done"
	drv := r.driverOf(x)
	e.journal(ctx, r, drv)
	mins := float64(e.St.Now().Unix()-r.Started) / 60
	e.rate(drv, "reliability", 6, "auto: done")
	e.rate(drv, "speed", 10-20*math.Min(1, mins/60), fmt.Sprintf("auto: %.0f min", mins))
	_ = e.St.Put("wrapi/fastfail", 0)
	e.St.Log("wrapi done %s run=%s driver=%s after %.0f min", r.Task, r.Run, drv, mins)
	rateHint := fmt.Sprintf("%s wrapi rate %s quality|instructions|honesty -10..10 \"why\"", e.Cfg.Self, drv)
	if r.Task == RoleReview {
		body := fmt.Sprintf("WrAPI run %s (driver %s) did the daily review in %s: report.md (audit + 7-day plan) and "+
			"tasks.sz (proposed tasks as `sz bulk` lines). Nothing of it is applied yet. Check it against the real state "+
			"(sz, git, logs), apply the sound parts (edit tasks.sz down, then `sz bulk tasks.sz`; tag runnable ones %s, "+
			"research/chores also with a lane tag), drop the rest. Then: `%s`, `%s wrapi clean %s`. Keep it short (eco).",
			r.Run, drv, r.Dir, e.Cfg.Tag, rateHint, e.Cfg.Self, RoleReview)
		id, err := e.Tasks.Add(ctx, "task", "verify: WrAPI daily review "+e.St.Now().Format(time.DateOnly), "P1",
			[]string{e.Cfg.Tag, TagVerify, TagWrapiDone}, body)
		if err != nil {
			e.St.Log("wrapi review verify task FAILED: %v", err)
		} else {
			e.St.Log("wrapi review → %s (Claude verifies)", id)
		}
		return r
	}
	where := "out: " + r.Dir
	if !e.owned(t) {
		_ = e.Tasks.Log(ctx, r.Task, fmt.Sprintf("wrapi %s done on %s, but the task changed meanwhile (%s): left as is — %s", r.Run, drv, cmp.Or(t.Status, "gone"), where))
		return r
	}
	tags := []string{e.Cfg.Tag, TagVerify, TagWrapiDone}
	if r.Branch != "" {
		where = fmt.Sprintf("worktree: %s (branch %s, uncommitted: git -C %s diff)", r.Dir, r.Branch, r.Dir)
		tags = append(tags, TagVerifyDiff)
	}
	_ = e.Tasks.Log(ctx, r.Task, fmt.Sprintf("wrapi %s done on %s: %s — %s", r.Run, drv, clip(x.Text, 300), where))
	_ = e.Tasks.Set(ctx, r.Task, []string{"status=todo", "assignee=", "tags=" + strings.Join(e.laneRetag(t.Tags, tags...), ",")},
		"wrapi done → Claude verifies, then: "+rateHint)
	return r
}

// laneFail books a failed run, then retries it or hands the task to Claude.
func (e *Engine) laneFail(ctx context.Context, rows []laneRun, i int, x WrapiRun, t Task, tasks []Task) []laneRun {
	r := rows[i]
	drv := r.driverOf(x)
	e.count(drv, 0, 1)
	e.journal(ctx, r, drv)
	e.rate(drv, "reliability", -6, "auto: "+x.Status)
	next := r.Attempt + 1
	if e.St.Now().Unix()-r.Started < laneFastS {
		rows[i].Status, next = "fastfail", r.Attempt // the site, not the task: not an attempt
		e.laneFastFailure(ctx, r.Task)
	} else {
		rows[i].Status = "failed"
		_ = e.St.Put("wrapi/fastfail", 0)
	}
	why := clip(cmp.Or(x.Text, x.Status), 200)
	e.St.Log("wrapi %s %s run=%s driver=%s attempt=%d: %s", rows[i].Status, r.Task, r.Run, drv, r.Attempt, why)
	if r.Task != RoleReview && !e.owned(t) {
		_ = e.Tasks.Log(ctx, r.Task, fmt.Sprintf("wrapi %s failed on %s (%s); the task changed meanwhile (%s): no retry", r.Run, drv, why, cmp.Or(t.Status, "gone")))
		return rows
	}
	if next <= e.Cfg.Wrapi.Attempts && !e.St.Has("wrapi/stopped") {
		var used []string
		for _, c := range cycle(rows, r.Task) {
			used = append(used, c.Driver)
		}
		d := e.nextDriver(ctx, used)
		var err error
		if rows, err = e.laneStart(ctx, rows, t, tasks, next, d); err == nil {
			return rows
		}
	}
	if next <= e.Cfg.Wrapi.Attempts { // paused or the restart failed: back to the lane queue
		if r.Task == RoleReview {
			_ = e.St.Remove("review.last")
		} else {
			_ = e.Tasks.Set(ctx, r.Task, []string{"status=todo", "assignee="}, "wrapi lane: "+why+" → back to the queue")
		}
		return rows
	}
	rows[i].Status = "handed"
	if r.Task == RoleReview {
		_ = e.St.Touch("wrapi/review.claude")
		_ = e.St.Remove("review.last")
		e.St.Log("lane: wrapi failed %d× → claude (daily review)", r.Attempt)
		return rows
	}
	_ = e.Tasks.Set(ctx, r.Task, []string{"status=todo", "assignee=", "tags=" + strings.Join(e.laneRetag(t.Tags, e.Cfg.Tag), ",")},
		fmt.Sprintf("lane: wrapi failed %d× → claude (last: %s)", r.Attempt, why))
	e.St.Log("lane: wrapi failed %d× → claude (%s)", r.Attempt, r.Task)
	return rows
}

// laneFastFailure counts a run that died at once; enough in a row pause the lane.
func (e *Engine) laneFastFailure(ctx context.Context, id string) {
	n := e.St.Int("wrapi/fastfail", 0) + 1
	_ = e.St.Put("wrapi/fastfail", n)
	if n >= laneFastStop && !e.St.Has("wrapi/stopped") {
		_ = e.St.Touch("wrapi/stopped")
		e.St.Log("wrapi lane: %d fast failures → stopped", n)
		e.notify(ctx, "fail", "autopilot: WrAPI lane stopped, runs die at once", "last|"+id,
			"check|wrapi doctor; wrapi agent ps", "resume|"+e.Cfg.Self+" wrapi start")
	}
}

// laneRetag drops the lane tags and adds add (each once).
func (e *Engine) laneRetag(tags []string, add ...string) []string {
	var out []string
	for _, g := range append(slices.Clone(tags), add...) {
		if !slices.Contains(e.Cfg.Wrapi.Tags, g) && !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out
}

// nextDriver is the best ranked driver this task has not used: score >=
// min_score, no cooldown, not excluded; else the configured driver.
func (e *Engine) nextDriver(ctx context.Context, used []string) string {
	ds, err := e.Wrapi.Drivers(ctx)
	if err != nil {
		e.St.Log("wrapi drivers FAILED: %v", err)
	}
	for _, d := range ds {
		if d.Score >= e.Cfg.Wrapi.MinScore && d.Cooldown == 0 && d.Excluded == "" && !slices.Contains(used, d.Site) {
			return d.Site
		}
	}
	return e.Cfg.Wrapi.Driver
}

// taskBody cuts the body out of `sz show` (no header, no log) and finds its
// `repo: PATH` line, which is left out of the body: a path never goes to a site.
func taskBody(show string) (body, repo string) {
	lines := strings.Split(show, "\n")
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				lines = lines[i+1:]
				break
			}
		}
	}
	var out []string
	for _, l := range lines {
		if strings.HasPrefix(l, "## Log") {
			break
		}
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "repo:"); ok && repo == "" {
			repo = strings.TrimSpace(v)
			continue
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n")), repo
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// reviewFiles are the inputs of a lane review: the sandbox has no sz, no
// network and no home. Private items stay out, home paths become ~.
func (e *Engine) reviewFiles(tasks []Task) map[string]string {
	h := home()
	week := e.St.Now().AddDate(0, 0, -7).Format(time.DateOnly)
	type row struct {
		ID, Kind, Title, Status, Prio, Updated string
		Tags, Deps                             []string
	}
	var pub []row
	for _, t := range tasks {
		closed := t.Status == "done" || t.Status == "dropped" || t.Status == "answered"
		if private(t) || (closed && t.Updated < week) {
			continue
		}
		pub = append(pub, row{t.ID, t.Kind, t.Title, t.Status, t.Prio, t.Updated, t.Tags, t.Deps})
	}
	b, _ := json.MarshalIndent(pub, "", " ")
	log := strings.ReplaceAll(strings.Join(e.St.Tail(150), "\n"), h, "~")
	var lane strings.Builder
	rows := e.laneRuns()
	for _, r := range rows[max(0, len(rows)-50):] {
		fmt.Fprintf(&lane, "%s\t%s\t%s\t%d\t%s\t%s\n", r.Task, r.Run, r.Driver, r.Attempt,
			time.Unix(r.Started, 0).Format(time.DateTime), r.Status)
	}
	return map[string]string{"tasks.json": string(b), "autopilot.log": log, "lane-runs.tsv": lane.String(),
		"ratings.txt": RenderRatings(e.Ratings())}
}

// journal appends the error lines of a run log, with their context, to errors.jsonl.
func (e *Engine) journal(ctx context.Context, r laneRun, drv string) {
	lines, err := e.Wrapi.Log(ctx, r.Run, laneLogLines)
	if err != nil {
		e.St.Log("wrapi log %s FAILED: %v", r.Run, err)
		return
	}
	var idx []int
	for i, l := range lines {
		if laneErrRe.MatchString(l) {
			idx = append(idx, i)
		}
	}
	var out strings.Builder
	for k, i := range idx {
		prev, next := -1, len(lines)
		if k > 0 {
			prev = idx[k-1]
		}
		if k+1 < len(idx) {
			next = idx[k+1]
		}
		before, after := lines[prev+1:i], lines[i+1:next]
		ent := WrapiError{TS: logTime(lines[i], e.St.Now()), Run: r.Run, Task: r.Task, Driver: drv, Error: lines[i],
			Before: slices.Clone(before[max(0, len(before)-40):]), After: slices.Clone(after[:min(40, len(after))]), Attempt: r.Attempt}
		b, _ := json.Marshal(ent)
		out.Write(append(b, '\n'))
	}
	if out.Len() > 0 {
		if err := e.St.Append("wrapi/errors.jsonl", out.String()); err != nil {
			e.St.Log("wrapi errors.jsonl FAILED: %v", err)
		}
	}
}

// logTime reads the "MM-DD HH:MM:SS" stamp of a wrapi log line (RFC 3339), else now.
func logTime(line string, now time.Time) string {
	if len(line) >= 14 {
		if t, err := time.ParseInLocation("01-02 15:04:05", line[:14], now.Location()); err == nil {
			t = t.AddDate(now.Year(), 0, 0)
			if t.After(now.Add(24 * time.Hour)) { // December log read in January
				t = t.AddDate(-1, 0, 0)
			}
			return t.Format(time.RFC3339)
		}
	}
	return now.Format(time.RFC3339)
}

// Rating is one driver's line of `autopilot wrapi ratings`.
type Rating struct {
	Driver   string             `json:"driver"`
	Requests int                `json:"requests"`
	Errors   int                `json:"errors"`
	Per100   float64            `json:"errors_per_100"`
	Rho      float64            `json:"rho"`
	Metrics  map[string]float64 `json:"metrics"`
	N        map[string]int     `json:"n"`
	Overall  float64            `json:"overall"`
}

type driverCount struct{ req, err int }

func (e *Engine) counts() map[string]driverCount {
	out := map[string]driverCount{}
	b, _ := os.ReadFile(e.St.path("wrapi/counts.tsv"))
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Split(l, "\t"); len(f) == 3 {
			r, _ := strconv.Atoi(f[1])
			x, _ := strconv.Atoi(f[2])
			out[f[0]] = driverCount{r, x}
		}
	}
	return out
}

func (e *Engine) count(drv string, req, errs int) {
	c := e.counts()
	v := c[drv]
	c[drv] = driverCount{v.req + req, v.err + errs}
	var b strings.Builder
	for _, d := range slices.Sorted(maps.Keys(c)) {
		fmt.Fprintf(&b, "%s\t%d\t%d\n", d, c[d].req, c[d].err)
	}
	_ = e.St.Put("wrapi/counts.tsv", strings.TrimSuffix(b.String(), "\n"))
}

type metricVal struct {
	v float64
	n int
}

func (e *Engine) ratings() map[[2]string]metricVal {
	out := map[[2]string]metricVal{}
	b, _ := os.ReadFile(e.St.path("wrapi/ratings.tsv"))
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Split(l, "\t"); len(f) == 4 {
			v, _ := strconv.ParseFloat(f[2], 64)
			n, _ := strconv.Atoi(f[3])
			out[[2]string{f[0], f[1]}] = metricVal{v, n}
		}
	}
	return out
}

// rho is the driver's errors per request relative to the whole pool (1 without data).
func rho(c map[string]driverCount, drv string) float64 {
	var req, errs int
	for _, v := range c {
		req, errs = req+v.req, errs+v.err
	}
	d := c[drv]
	if d.req == 0 || req == 0 || errs == 0 {
		return 1
	}
	return (float64(d.err) / float64(d.req)) / (float64(errs) / float64(req))
}

// RateStep is one EMA update: n+1, α = clamp(1/(n+1), 0.02, 0.2), times w =
// 1/(1+max(0, ρ−1)) when the score is above the value, so a driver with more
// errors than the pool rises slower and falls as fast as any other.
func RateStep(value float64, n int, score, rho float64) (float64, int) {
	n++
	a := min(max(1/float64(n+1), 0.02), 0.2)
	if score > value {
		a *= 1 / (1 + max(0, rho-1))
	}
	return value + a*(score-value), n
}

// rate updates one metric; the caller holds wrapi/lock.
func (e *Engine) rate(drv, metric string, score float64, why string) {
	r := e.ratings()
	k := [2]string{drv, metric}
	v, n := RateStep(r[k].v, r[k].n, score, rho(e.counts(), drv))
	r[k] = metricVal{v, n}
	keys := slices.SortedFunc(maps.Keys(r), func(a, b [2]string) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%d\n", k[0], k[1], strconv.FormatFloat(r[k].v, 'f', 3, 64), r[k].n)
	}
	_ = e.St.Put("wrapi/ratings.tsv", strings.TrimSuffix(b.String(), "\n"))
	e.St.Log("wrapi rate %s %s %s → %.2f (%s)", drv, metric, num(score), v, why)
}

// Rate is `autopilot wrapi rate DRIVER METRIC SCORE [why]` (a verifying worker).
func (e *Engine) Rate(drv, metric string, score int, why string) (float64, error) {
	if !slices.Contains(Metrics, metric) {
		return 0, fmt.Errorf("metric %q: want one of %s", metric, strings.Join(Metrics, " "))
	}
	if score < -10 || score > 10 || drv == "" {
		return 0, errors.New("want a driver and a score in -10..10")
	}
	if err := e.St.Init(); err != nil {
		return 0, err
	}
	release, _, err := e.St.lock("wrapi/lock", true)
	if err != nil {
		return 0, err
	}
	defer release()
	e.rate(drv, metric, float64(score), cmp.Or(why, who()))
	return e.ratings()[[2]string{drv, metric}].v, nil
}

// Ratings are every driver with counts or ratings, best overall first.
func (e *Engine) Ratings() []Rating {
	c, r := e.counts(), e.ratings()
	seen := map[string]*Rating{}
	get := func(d string) *Rating {
		if seen[d] == nil {
			v := c[d]
			x := &Rating{Driver: d, Requests: v.req, Errors: v.err, Rho: rho(c, d), Metrics: map[string]float64{}, N: map[string]int{}}
			if v.req > 0 {
				x.Per100 = math.Round(float64(v.err)/float64(v.req)*10000) / 100
			}
			seen[d] = x
		}
		return seen[d]
	}
	for d := range c {
		get(d)
	}
	for k, v := range r {
		x := get(k[0])
		x.Metrics[k[1]], x.N[k[1]] = math.Round(v.v*100)/100, v.n
	}
	var out []Rating
	for _, x := range seen {
		var sum float64
		for _, v := range x.Metrics {
			sum += v
		}
		if len(x.Metrics) > 0 {
			x.Overall = math.Round(sum/float64(len(x.Metrics))*100) / 100
		}
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b Rating) int {
		return cmp.Or(cmp.Compare(b.Overall, a.Overall), cmp.Compare(a.Driver, b.Driver))
	})
	return out
}

// RenderRatings is the plain table of `autopilot wrapi ratings`.
func RenderRatings(rs []Rating) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-14s %5s %5s %6s %5s %7s", "driver", "req", "err", "err%", "rho", "overall")
	for _, m := range Metrics {
		fmt.Fprintf(&b, " %12s", m)
	}
	b.WriteString("\n")
	for _, r := range rs {
		fmt.Fprintf(&b, "%-14s %5d %5d %6.2f %5.2f %7.2f", r.Driver, r.Requests, r.Errors, r.Per100, r.Rho, r.Overall)
		for _, m := range Metrics {
			if n := r.N[m]; n > 0 {
				fmt.Fprintf(&b, " %12s", fmt.Sprintf("%.2f/%d", r.Metrics[m], n))
			} else {
				fmt.Fprintf(&b, " %12s", "-")
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// LaneErrors are the last n journal entries, of one driver when drv is set.
func (e *Engine) LaneErrors(n int, drv string) []WrapiError {
	b, _ := os.ReadFile(e.St.path("wrapi/errors.jsonl"))
	var out []WrapiError
	for _, l := range strings.Split(string(b), "\n") {
		var x WrapiError
		if json.Unmarshal([]byte(l), &x) == nil && x.Run != "" && (drv == "" || x.Driver == drv) {
			out = append(out, x)
		}
	}
	return out[max(0, len(out)-n):]
}

// LaneWorker is one active lane run.
type LaneWorker struct {
	ID      string `json:"id"`
	Run     string `json:"run"`
	Driver  string `json:"driver"`
	Attempt int    `json:"attempt"`
	Minutes int    `json:"minutes"`
	Title   string `json:"title,omitempty"`
}

// LaneView is the lane part of `status`.
type LaneView struct {
	Enabled bool         `json:"enabled"`
	Stopped bool         `json:"stopped"`
	Max     int          `json:"max"`
	Runs    []LaneWorker `json:"runs"`
	Queue   []Queued     `json:"queue"`
	Ratings []Rating     `json:"ratings,omitempty"`
}

func (e *Engine) laneView(tasks []Task) *LaneView {
	if !e.Cfg.Wrapi.Enabled {
		return nil
	}
	v := &LaneView{Enabled: e.laneOn(), Stopped: e.St.Has("wrapi/stopped"), Max: e.LaneMax(), Runs: []LaneWorker{}, Queue: []Queued{}}
	title := map[string]string{}
	for _, t := range tasks {
		title[t.ID] = t.Title
	}
	now := e.St.Now().Unix()
	rows := e.laneRuns()
	for _, r := range rows {
		if r.Status == "active" {
			v.Runs = append(v.Runs, LaneWorker{ID: r.Task, Run: r.Run, Driver: r.Driver, Attempt: r.Attempt,
				Minutes: int(now-r.Started) / 60, Title: cmp.Or(title[r.Task], r.Task)})
		}
	}
	for _, it := range e.Cfg.LaneQueue(tasks, e.St.scores()) {
		if !activeRun(rows, it.ID) {
			v.Queue = append(v.Queue, Queued{Item: it})
		}
	}
	v.Ratings = e.Ratings()
	return v
}

// LaneStatus is the view of `autopilot wrapi status`.
func (e *Engine) LaneStatus(ctx context.Context) (*LaneView, error) {
	tasks, err := e.Tasks.List(ctx)
	v := e.laneView(tasks)
	if v == nil {
		return nil, errors.New("wrapi lane disabled (wrapi_lane.enabled in the config)")
	}
	return v, err
}

// SetLane pauses or resumes the lane (resuming also clears its fast-failure count).
func (e *Engine) SetLane(on bool) error {
	if err := e.St.Init(); err != nil {
		return err
	}
	if on {
		e.St.Log("wrapi lane on by %s", who())
		return e.St.Remove("wrapi/stopped", "wrapi/fastfail")
	}
	e.St.Log("wrapi lane stopped by %s", who())
	return e.St.Touch("wrapi/stopped")
}

// SetLaneMax sets the lane cap.
func (e *Engine) SetLaneMax(n int) error {
	if n < 0 {
		return errors.New("max must be >= 0")
	}
	if err := e.St.Init(); err != nil {
		return err
	}
	e.St.Log("wrapi max %d by %s", n, who())
	return e.St.Put("wrapi/max", n)
}

// Clean removes the workspaces of a task's ended lane runs, after the review.
// Branches stay; dirs outside out_dir / worktree_dir are never touched.
func (e *Engine) Clean(ctx context.Context, id string) ([]string, error) {
	if e.Wrapi == nil {
		return nil, errors.New("wrapi lane disabled")
	}
	release, _, err := e.St.lock("wrapi/lock", true)
	if err != nil {
		return nil, err
	}
	defer release()
	rows := e.laneRuns()
	var gone []string
	var errs []error
	for i, r := range rows {
		if r.Task != id || r.Status == "active" || r.Dir == "" {
			continue
		}
		if !under(r.Dir, e.Cfg.Wrapi.OutDir) && !under(r.Dir, e.Cfg.Wrapi.Worktree) {
			errs = append(errs, fmt.Errorf("%s: not under out_dir or worktree_dir, left alone", r.Dir))
			continue
		}
		if err := e.Wrapi.Remove(ctx, Workspace{Dir: r.Dir, Repo: r.Repo, Branch: r.Branch}); err != nil {
			errs = append(errs, err)
			continue
		}
		gone = append(gone, r.Dir)
		rows[i].Dir = ""
	}
	if len(gone) > 0 {
		_ = os.Remove(filepath.Join(e.Cfg.Wrapi.OutDir, id)) // only when empty
		e.St.Log("wrapi clean %s: %d dirs by %s", id, len(gone), who())
	}
	return gone, errors.Join(append(errs, e.saveRuns(rows))...)
}

func under(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
}
