// Package autopilot runs a pool of unattended agent workers over a task
// queue, sized by the claude-budget plan.
//
// One scheduling pass is Engine.Tick (a systemd timer calls it every minute).
// Everything outside the decision logic sits behind the contracts in this
// file, so a new task source, budget provider or process manager plugs in
// without touching the engine:
//
//	TaskSource  where tasks live          (built in: the `sz` CLI)
//	Budget      how much may run now      (built in: `claude-budget plan`)
//	Units       starts and stops workers  (built in: systemd --user)
//	Notifier    tells a human             (built in: a notify command)
//	WrapiAgents the WrAPI lane's runs     (built in: the `wrapi` CLI; nil = lane off)
//
// State is plain files in one directory (see State), readable by any tool.
package autopilot

import (
	"context"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

// Task is one item of the task source.
type Task struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // task, q (question), …
	Title    string   `json:"title"`
	Status   string   `json:"status"` // inbox, todo, doing, blocked, done, dropped; answered (q)
	Prio     string   `json:"prio"`   // P0 (first) … P3
	Tags     []string `json:"tags"`
	Deps     []string `json:"deps"`
	Assignee string   `json:"assignee"`
	Updated  string   `json:"updated"`
	Vis      string   `json:"visibility"` // public, private
}

// TaskSource lists and updates tasks.
type TaskSource interface {
	// List returns every item in the source's own order (ties in the queue keep it).
	List(ctx context.Context) ([]Task, error)
	// Set applies key=value fields and appends msg to the task's log.
	Set(ctx context.Context, id string, fields []string, msg string) error
	// LastLog is the newest log line of a task ("" when unknown).
	LastLog(ctx context.Context, id string) string
	// Show is the full text of one item (header, body, log).
	Show(ctx context.Context, id string) (string, error)
	// Log appends msg to the log of id.
	Log(ctx context.Context, id, msg string) error
	// Add creates an item and returns its id.
	Add(ctx context.Context, kind, title, prio string, tags []string, body string) (string, error)
}

// Budget says how many agents may run now. fresh skips caches.
type Budget interface {
	Plan(ctx context.Context, fresh bool) (plan.Result, error)
}

// Job is one worker to start.
type Job struct {
	ID     string // task id, or a Role*
	Unit   string // unit name without .service
	Slug   string // session name for the launcher
	Model  string
	Effort string
	Prompt string
}

// Units manages worker processes.
type Units interface {
	Running(ctx context.Context) []string         // active worker units (full names)
	Active(ctx context.Context, unit string) bool // any unit, also foreign long jobs
	Spawn(ctx context.Context, j Job) error
	Stop(ctx context.Context, units ...string) error
	Kick(ctx context.Context) error    // run one tick soon, without waiting
	Disable(ctx context.Context) error // stop scheduling ticks
}

// WrapiRun is one run of the WrAPI agent (`wrapi agent ps --json`).
type WrapiRun struct {
	ID      string `json:"id"`
	Dir     string `json:"dir"`
	Driver  string `json:"driver"`
	Status  string `json:"status"` // queued, running, interrupted, done, stopped, failed
	Text    string `json:"text"`   // the run's last words (summary or error)
	Step    int    `json:"step"`
	Updated string `json:"updated"`
}

// WrapiDriver is one site of `wrapi drivers --rank --json`, best first.
type WrapiDriver struct {
	Site     string  `json:"site"`
	Score    float64 `json:"score"`
	Cooldown float64 `json:"cooldown_s"`
	Excluded string  `json:"excluded"`
}

// Workspace is the fresh directory of one lane run: a new empty dir, or a
// new worktree of Repo on Branch from origin/main. Files are written into it
// first (inputs of a role run).
type Workspace struct {
	Dir    string
	Repo   string
	Branch string
	Files  map[string]string
}

// WrapiStart is one lane run to start in the background.
type WrapiStart struct {
	Dir, Driver, Brief, Timeout, Patience string
	Steps                                 int
}

// WrapiAgents runs the WrAPI lane. The runs are sandboxed by WrAPI (only Dir is
// writable, no network); every task update is done by the engine.
type WrapiAgents interface {
	Prepare(ctx context.Context, w Workspace) error
	Start(ctx context.Context, s WrapiStart) (run string, err error)
	Runs(ctx context.Context) ([]WrapiRun, error)
	Log(ctx context.Context, run string, n int) ([]string, error)
	Drivers(ctx context.Context) ([]WrapiDriver, error)
	Remove(ctx context.Context, w Workspace) error // only after a review
}

// Notifier sends one message to a human. level: ok, run, warn, fail.
type Notifier interface {
	Notify(ctx context.Context, level, title string, fields ...string) error
}

// Role ids: workers that are not tied to one task.
const (
	RoleCurator = "curator" // fills an empty queue
	RoleRanker  = "ranker"  // scores the queue once per 5h window
	RoleTrickle = "trickle" // small items only, at the end of a 5h window
	RoleReview  = "review"  // once a day: audit recent work, plan the next 7 days, fill the queue
)

// IsRole reports whether id is a Role* and not a task id.
func IsRole(id string) bool {
	return id == RoleCurator || id == RoleRanker || id == RoleTrickle || id == RoleReview
}
