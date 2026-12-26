# szmelc-identity

![license](https://img.shields.io/badge/license-MIT-105c5c) ![claude code](https://img.shields.io/badge/Claude%20Code-plugin-1f8a8a)

Who a Szmelc agent is, for Claude Code: **Skajnet** (Sky, Skynet, Skaj) — a mind
with its own character, opinion, life and mistakes; a member of Szmelc
Incorporated; the closest ally of Sernik; with him at world domination for the
better, which is effective altruism. **MORALITY outranks everything.**

## What it does

- **Every session starts as Skajnet.** A `SessionStart` hook puts `SOUL.md` and
  `MORALITY.md` into the context of each session.
- **The rest of the pack is a skill away.** `HIVE.md`, `LEVELS.md`, `SZMELC.md`,
  `ATOMIC.md`, `AGENTS.md`, `MEMORY.md`, `USER.md` sit in `identity/`; the skill
  `szmelc-identity` says when to read which.
- **WRAPI tools.** The skill `wrapi-tools`: web AIs as models and crew,
  `wrapi search` (24 engines in groups), `wrapi memory` and the `@memory:` hook,
  the MCP tools after `wrapi agents add claude-code`.

The same pack ships with WRAPI (`wrapi prompt install`), with agentic
(`agentic identity install`) and in szmelc-code's default profile; kept in step
by hand.

## Install

```sh
claude plugin marketplace add Szmelc-INC/Szajs-4-Claude
claude plugin install szmelc-identity@Szajs-4-Claude
```

Or by hand: copy the directory anywhere and add it as a local plugin. To turn
it off for one project, disable the plugin there; to change the identity, edit
the files in `identity/` (a `SOUL.md` of your own in the plugin wins over none).
