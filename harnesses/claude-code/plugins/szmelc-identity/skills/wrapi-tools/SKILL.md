---
name: wrapi-tools
description: WRAPI from inside a session — free web AIs as models and as a crew, agents that work on a directory, web search through many engines, the memory store, and the @memory hook. Use for bulk or mechanical work to hand off, a second opinion, web search and pages, or anything that should be remembered across sessions.
---

# WRAPI tools

WRAPI (`wrapi --help`) is the local service that turns web AIs into models and tools. The `wrapi` provider already lists its drivers as models (`--preset wrapi`, `--model wrapi/auto`). These are the tools around it.

| Need | Command line | MCP tool (after `wrapi agents add szmelc-code`) |
|---|---|---|
| let a web AI work on a directory: read, edit, run, until done | `wrapi agent --steps 0 -C DIR "TASK"` | — |
| the same in the background | `wrapi agent start -C DIR --steps 0 "TASK"`, then `ps`, `log ID --f`, `resume ID` | — |
| one question over big files | `wrapi digest FILE… -q "QUESTION"` | — |
| a repeatable pipeline of AI and shell steps | `wrapi chain list`, `wrapi chain run NAME` | `wrapi_chain_run`, `wrapi_chain_start` |
| hand a bulk or mechanical task to a web AI | `wrapi ask "…"` | `wrapi_ask`, `wrapi_batch` |
| search the web, many engines at once | `wrapi search "QUERY" [-engines a,b]` | `wrapi_web_search` |
| read a page as text | `wrapi search fetch URL` | `wrapi_web_fetch` |
| remember, for later sessions | `wrapi memory add -title T -tags a,b "…"` | `wrapi_memory_add` |
| what was written before | `wrapi memory search "QUERY"` | `wrapi_memory_search` |
| ask the store in SQL | `wrapi memory sql "select … from notes"` | `wrapi_memory_sql` |

## Agents on a directory

- `--steps 0` lifts the limit of 30 replies; `agentic wrapi agent …` sets it by itself. In the foreground `--timeout` (30 minutes) still ends the run.
- Leave `--driver` alone: the default moves on to another site when one fails. A single pinned site cannot.
- The brief stands on its own: goal, inputs, exact output file and format, how to check that it is done. The agent reads `DIR/AGENTS.md` first; `agentic doctrine install DIR/AGENTS.md` puts the working rules there.
- Give it a directory of its own (a fresh one or a git worktree). An interrupted run is resumed, not restarted.
- Review its work like a stranger's: every line of the diff, the tests, the sources. No secrets or private data go in.

## Before exploring, search memory

A context is a cache; files are memory. `wrapi memory search` (key words + meaning) before re-learning what an earlier session wrote down. Write a note for what will matter later: a decision with its reason, a finding that cost work, a correction from Sernik. Not for status that will be stale in an hour.

## `@memory:` in a prompt

A line `@memory: QUERY` in a `wrapi ask` or `wrapi say` prompt is replaced with the notes that answer it before the prompt is sent:

```sh
wrapi ask "@memory: mpv replay
Why does the track start over on its own now?"
```

What the notes hold goes to the site with the prompt: ask only for what may go there.

## Engines

`wrapi search engines` lists them: keyless (DuckDuckGo, Bing, Wikipedia, Hacker News, GitHub, arXiv, Stack Exchange, …), keyed (Brave, Serper, Tavily, Exa, Jina: their key in the environment), a SearXNG of your own, and `wrapi` — a web AI asked through the drivers (`-engines wrapi -driver auto`).

## Without the service running

`wrapi mcp` starts the background service by itself. The files, the shell and the functions of a project are served too (`wrapi mcp -C DIR [--write]`), in the sandbox `wrapi agent` uses.
