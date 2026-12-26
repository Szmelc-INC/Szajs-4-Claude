# autopilot: unattended workers, sized by the budget

`agentic autopilot` (alias `ap`) keeps a small pool of headless agent sessions busy with a task queue. A systemd
timer runs one **tick** per minute. A tick reads the [budget plan](claude-budget.md), enforces the limits, and starts
workers for the best tasks. It aims to spend the whole weekly allowance without ever running into the 5h limit in
the middle of a task.

Nothing starts by itself: the timer ships disabled.

## Requirements

| Contract | Built-in implementation | Needs |
|---|---|---|
| `TaskSource` | a `sz`-compatible task CLI | `sz ls --all --json`, `sz set ID key=value… -m MSG`, `sz show ID` |
| `Budget` | `claude-budget plan --json` | [claude-budget](claude-budget.md) (this repo) |
| `Units` | `systemd-run --user`, one transient unit `ap-<id>` per worker | systemd |
| launcher | `centrala -s SLUG -m MODEL -e EFFORT PROMPT -- -p` | [centrala](centrala.md) (this repo) |
| `Notifier` | `dc-notify -s LEVEL -t TITLE -F "k\|v"` | optional, `"notify": ""` turns it off; failures are logged |

The interfaces are in [contracts.go](../internal/autopilot/contracts.go). A new task source or process manager
implements one of them; the engine stays the same.

## Set up

```sh
agentic autopilot config --init          # <config>/agentic/autopilot.json, every field has a default
agentic autopilot prompt worker          # read what a worker is told; copy it to adapt (see Prompts)
agentic autopilot tick --dry-run         # every decision, nothing done
systemctl --user enable --now agentic-autopilot.timer
```

Workers need two Claude Code hooks, or the hold limit has no effect and only the kill limit protects the window:

```json
{ "hooks": {
  "PreToolUse": [{ "matcher": "*", "hooks": [{ "type": "command", "timeout": 10,
    "command": "[ -z \"$SZ_AUTOPILOT\" ] || exec agentic autopilot hook pre" }] }],
  "Stop": [{ "hooks": [{ "type": "command", "timeout": 10,
    "command": "[ -z \"$SZ_AUTOPILOT\" ] || agentic autopilot hook stop; true" }] }] } }
```

Outside a worker (`$SZ_AUTOPILOT` unset) they do nothing. The hold hook keeps a cooperative worker inside the budget.
It is not a sandbox: what a worker may do is decided by the permission settings of the session it runs in.

## What a tick does

1. Another tick running or `stopped` set → nothing. `until` reached → turns the timer off.
2. Blocked tasks whose questions (`Q-…` deps) are all answered go back to `todo`.
   **WrAPI lane** next (see [below](#wrapi-lane)): it does not depend on the Claude budget, so nothing after this
   step (no plan, hold, kill, ranker gate, drain) stops it. No budget plan → the rest of the tick is skipped.
3. **Guard**, by used share of the windows (defaults):

   | | 5h | 7d | Effect |
   |---|---|---|---|
   | spawn stop | 88% | | no new regular workers; running ones finish (drain) |
   | hold | 97% | 98.5% | workers may only checkpoint (`git`, `sz`, …) and exit; resumes after the 5h reset |
   | kill | 99% | 99.3% | every worker is stopped |

4. **Ranker first**: once per 5h window one `ranker` worker scores the queue; the others wait for it, 30 min at most.
5. **Queue**: tasks tagged `autopilot` in `todo`/`inbox`, or `doing` and claimed by the autopilot (= resume), with all
   deps done, minus the WrAPI lane's tasks. Order: resumed → top tags → score `U·V·I / (C·R)` → priority. `U` is 1 + the open tasks depending on it
   (max 5); value, interface stability, cost and rework risk (1–5) come from the ranker, else from the priority.
6. Free slots = min(plan, `max`) − running. Each gets the next task. A task that ran 4 times without finishing is
   blocked for a human. **Projected cost**: used share + half of `limits.run_cost5` per running worker + the full
   `run_cost5` of the new run (by effort: low 2%, medium 7%, high 10%, xhigh 15%; rough, tune them) must stay within
   `land5` (95%), else a high run drops to `NORMAL`/medium and a task escalated to high or xhigh waits for the next
   window. Low and medium runs are limited by the spawn stop alone. With an empty queue a `curator` worker looks for new work, every 10 min at most.
7. **Trickle**: past the spawn stop, once every regular worker is gone, one worker at a time does one small item.
   This goes past the spawn stop on purpose; its own caps are: 88–95% (`spawn5`–`eco5`) `NORMAL`, medium effort,
   `models.normal` (in mode `ECO`: as below); 95–99.5% (`eco5`–`trickle_hold5`) `ECO`, low effort, `models.eco`.
   Usage from other sessions counts in the same window and can pass these limits with no worker running. `autopilot trickle off` skips this until the next reset.
8. **Pace regulator** (every `limits.regulate_every_s`, 30 min; 0 = off): measures the 5h burn rate since its last
   sample, projects u5 at the 5h reset (`proj = u5 + rate·t5`) and compares it with the landing target
   `min(land5, u5 + (1 − u7) / ratio / t7 · min(t5, t7))`: as much of the 5h window as the rest of the 7d window needs,
   at most `land5` (95%). Outside `band5` (±5 pp) it moves one step on the ladder `0×NORMAL → 1×NORMAL → 1×HIGH →
   2×HIGH → 3×HIGH → 4×HIGH` (writes `max` and `mode`), two steps down when the projection crosses the 5h hold with
   over an hour left. It never stops a running worker, does not climb while fewer workers run than allowed (starved
   queue or budget), restarts at `1×NORMAL` on its first run and in every new 5h window (recognised by its
   reset time, not by a drop in usage) and freezes after two direction reversals in one
   window. A budget reading that is not live keeps the level. A manual `max`/`mode` lasts until its next run.
9. **Daily review** (every `limits.review_every_s`, 24 h; 0 = off): one `review` worker, in its own slot, audits the
   last day (tasks, autopilot log, PRs, session logs), re-checks claimed outcomes, reopens or fixes what is missing,
   updates the 7-day goals and adds the next tasks to the queue. With `review` in `wrapi_lane.roles` (default) it runs
   on the WrAPI lane instead; on Claude only while the lane is off or stopped, or after the lane failed it 3 times.

Two workers in a row that fail within 5 minutes stop the autopilot and send a notification. `start` resumes it.

## Commands

| Command | What it does |
|---|---|
| `autopilot`, `autopilot status [--json]` | plan, limits, workers, queue, log tail |
| `tick [--dry-run]` | one pass |
| `stop`, `start`, `kick` | pause spawning, resume, run a tick now |
| `mode [AUTO\|ECO\|NORMAL\|HIGH\|MAX]` | base model and effort; `AUTO` follows the budget tier |
| `max [N]`, `until [DATE\|EPOCH\|clear]`, `trickle [on\|off]` | worker cap, auto-off time, trickle phase |
| `regulate [--dry-run]` | run the pace regulator now; prints `L→L (cap×MODE) rate proj target: why` |
| `kill ID` | stop one worker; the task stays in the queue |
| `rank`, `rank show [--all]` | run the ranker now, print the scored queue |
| `score ID V I C R [why]` | used by the ranker |
| `escalate ID EFFORT [why]` | used by a worker: the next run of this task uses another effort |
| `wait ID UNIT` | used by a worker: park the task until a long job (a systemd unit) has ended |
| `wrapi [status]`, `wrapi ratings`, `wrapi errors [-n N] [--driver D]` | the WrAPI lane: runs, queue, driver ratings, error journal |
| `wrapi rate DRIVER METRIC SCORE [why]` | used by a verifying worker: rate a driver (−10..10) |
| `wrapi clean ID`, `wrapi stop\|start`, `wrapi max [N]` | remove a reviewed task's lane dirs; pause/resume the lane; lane cap |
| `agentic tui --tab autopilot` | the same data live, with keys for the switches |
| `config [--init]`, `prompt NAME` | effective config, prompt templates |
| `hook pre\|EVENT` | Claude Code hooks; `hook pre` exits with 2 to refuse a tool call |

## Config and prompts

`<config>` is `$XDG_CONFIG_HOME` or `~/.config`. `autopilot config` prints every field. Environment variables win over
the file: `AP_MAX`, `AP_MODE`, `AP_MODEL[_NORMAL|_ECO]`, `AP_HOLD5`, `AP_KILL5`, `AP_HOLD7`, `AP_KILL7`, `AP_ECO5`,
`AP_THOLD5`, `AP_TKILL5` and `BP_RATIO`, `BP_SPAWN5`, `BP_PAUSE5`, `BP_B5`. A config that does not parse or has
inconsistent limits stops the tick with an error.

`limits.ratio` with `limits.ratio_until` sets `BP_RATIO` until a date, e.g. during a promotion that changes how much of
the 7d window one 5h window costs.

Prompts are Go templates. `<config>/agentic/autopilot/prompts/{worker,trickle,curator,ranker,review,wrapi,wrapi-review}.md`
replace the built-in ones; keep your own rules, names and paths there. Fields: `.ID .Mode .Model .Effort .Self .Tag .U5
.Queue`, for `wrapi` also `.Title .Body .Repo`. Never put private paths or secrets in the `wrapi*` ones: they go to a web site. A template
that does not render stops the spawn; it never falls back to the built-in text. Keep the list of forbidden acts when
you write your own.

## WrAPI lane

Research and chores don't need Claude. Queue tasks (tag `autopilot`) that also carry one of `wrapi_lane.tags`
(exact match; default `research`, `chore`, `chores`, `via-wrapi`) and the roles in `wrapi_lane.roles` (default the
daily `review`) run as [WrAPI](https://github.com/Szmelc-INC/WrAPI) agent runs on free web AIs. The tag `wrapi` is not a
lane tag (the config refuses it): it marks WrAPI development work, which stays with Claude. The lane is opt-in (default
`"enabled": false`); with it on, every other field below is the default. Private items (`visibility:
private`, tag `private`, 🔒 in the title) and tasks assigned to a person never go to the lane.

```json
"wrapi_lane": {"enabled": true, "tags": ["research", "chore", "chores", "via-wrapi"], "roles": ["review"],
  "cmd": "wrapi", "driver": "pool", "steps": 0, "timeout": "1h", "patience": "10m", "max": 4, "attempts": 3,
  "min_score": 60, "assignee": "wrapi",
  "out_dir": "~/.local/share/agentic/wrapi-lane/out", "worktree_dir": "~/.local/share/agentic/wrapi-lane/wt"}
```

WrAPI agents are less trusted than Claude, so the lane isolates them and never lets their work land unreviewed:

- **Fresh dir per run**: `<out_dir>/<ID>/<attempt>-<epoch>/`, new and empty. A task whose body has a `repo: PATH` line
  gets a new worktree `<worktree_dir>/<ID>-<attempt>` on branch `wrapi/<ID>-<attempt>` from `origin/main` instead.
- `wrapi agent start --json --steps 0 --timeout 1h --patience 10m --driver D -C DIR -` with the brief on stdin (a `--`
  in the argv would make `wrapi agent` run in the foreground with the flags as task text): never `--net`, `--ro`
  or `--runner`, so the run stays in WrAPI's bubblewrap sandbox (only DIR writable, no network, no home, `.git`
  read-only). The brief is the [`wrapi`](../internal/autopilot/prompts/wrapi.md) template: title and body of the
  task without its header, log and `repo:` line; results as files, a VERIFY.md for the task's check, `DONE: …` last.
- The lane never pushes, merges, tags, or sets a task done. Every sz change is made by the tick.
- Own cap (`max`, default 4; `autopilot wrapi max N`). The Claude 5h/7d hold and kill, the worker cap and the ranker
  gate don't apply; `autopilot stop` stops both lanes, `autopilot wrapi stop` only this one.

Each tick (under `wrapi/lock`): `wrapi agent ps --json` reconciles the active runs of `wrapi/runs.tsv`, then lane tasks
are claimed (`status=doing assignee=wrapi`) and started up to the cap.

| Run ended | What the tick does |
|---|---|
| `done` | log `wrapi RUN done on D: <text> — out: DIR` (or worktree + branch), then `status=todo assignee=`, lane tags removed, `verify` + `via-wrapi-done` added (+ `verify-diff` for a worktree). Auto-rating: reliability +6, speed `10 − 20·min(1, min/60)` |
| `failed`, `stopped`, `interrupted`, gone from `ps` | errors +1, reliability −6; attempt < `attempts` → start again on the best driver of `wrapi drivers --rank --json` this task has not used yet (score ≥ `min_score`, no cooldown, not excluded; else `driver`). The last attempt failed → `status=todo assignee=`, lane tags removed, log `lane: wrapi failed N× → claude` |
| ended within 2 min, or `start` failed | a fast failure: not counted as an attempt; 3 in a row stop the lane (`wrapi/stopped`) with a notification, `autopilot wrapi start` resumes it |

A `verify` task is an ordinary Claude task. Without `verify-diff` it runs as ECO at low effort: a quick plausibility
check of the files. With a diff, the worker reviews, builds and tests it, commits it on the `wrapi/…` branch and goes the
usual PR way, or discards it. Either way it rates the driver (`autopilot wrapi rate D quality|instructions|honesty S`)
and runs `autopilot wrapi clean ID`. Dirs are removed only then, never automatically; branches stay.

**Review on the lane**: the sandbox has no `sz`, `gh` or logs, so the tick writes the inputs into the run dir:
`tasks.json` (open items and those changed in 7 days, private ones left out), `autopilot.log` (tail, home as `~`),
`lane-runs.tsv`, `ratings.txt`. The agent writes `report.md` and `tasks.sz` (proposed tasks as `sz bulk` lines). On
`done` the tick adds one P1 task `verify: WrAPI daily review DATE` (tags `autopilot,verify,via-wrapi-done`): a Claude ECO
worker applies what holds up. Nothing a WrAPI agent writes reaches the board unreviewed.

**Ratings** (`autopilot wrapi ratings`): per driver and metric (`quality speed reliability instructions honesty`) an
EMA in −10..10. One step: `n += 1; α = clamp(1/(n+1), 0.02, 0.2)`; for a score above the value `α ·= 1/(1 + max(0,
ρ − 1))`, ρ = the driver's errors per request over the pool's (1 without data), so an error-prone driver rises slower
and falls as fast as any other; `value += α·(score − value)`. **Error journal** (`wrapi/errors.jsonl`,
`autopilot wrapi errors`): every line of an ended run's log matching
`error|timeout|timed out|refused|failed|not submitted|rate.?limit|captcha`, with the log lines before and after it up to
the neighbouring errors (40 at most each), for calibration.

This replaces the bash tracer `wrapi-army` (branch `army-orchestrator`, `army/SPEC.md`); the semantics are SPEC's, the
lane tags and the review role are newer decisions.

## State

`$XDG_STATE_HOME/agentic/autopilot` (`state_dir`), one small text file per fact, described in
[state.go](../internal/autopilot/state.go). `autopilot.log` has every decision.

## Tests

`go test ./internal/autopilot` runs every tick path against stand-ins for all external commands. The engine replaces a
bash prototype with the same state files; to compare both on the same scenarios (commands with full prompts, state and
log must match):

```sh
AUTOPILOT_LEGACY=/path/to/prototype AUTOPILOT_LEGACY_CONFIG=~/.config/agentic/autopilot.json \
  go test -run LegacyParity ./internal/autopilot
```

## Known gaps

- Only Claude Code workers (through `centrala`) and WrAPI agents (the lane), and only systemd.
- The TUI tab does not show the WrAPI lane yet (`autopilot status` and `autopilot wrapi` do).
- A lane run cannot reach the network for commands; research rests on what the web AI itself looks up.
- The budget is one Claude subscription; limits of other providers ([army](agentic-army.md)) are not used yet.
