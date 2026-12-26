---
name: wrapi-tools
description: WRAPI from inside a session — free web AIs as models and as a crew, web search through many engines, the memory store, and the @memory hook. Use for bulk or mechanical work to hand off, a second opinion, web search and pages, or anything that should be remembered across sessions.
---

# WRAPI tools

WRAPI (`wrapi --help`) is the local service that turns web AIs into models and tools. The `wrapi` provider already lists its drivers as models (`--preset wrapi`, `--model wrapi/auto`). These are the tools around it.

| Need | Command line | MCP tool (after `wrapi agents add szmelc-code`) |
|---|---|---|
| hand a bulk or mechanical task to a web AI | `wrapi ask "…"` | `wrapi_ask`, `wrapi_batch` |
| search the web, many engines at once | `wrapi search "QUERY" [-engines a,b]` | `wrapi_web_search` |
| read a page as text | `wrapi search fetch URL` | `wrapi_web_fetch` |
| remember, for later sessions | `wrapi memory add -title T -tags a,b "…"` | `wrapi_memory_add` |
| what was written before | `wrapi memory search "QUERY"` | `wrapi_memory_search` |
| ask the store in SQL | `wrapi memory sql "select … from notes"` | `wrapi_memory_sql` |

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
