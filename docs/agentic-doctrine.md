# doctrine and wrapi: how an agent works, and its free workers

## `agentic doctrine`

One canonical text ([doctrine.md](../internal/agentic/doctrine/doctrine.md)): atomic ops, rapid, hand-off to WrAPI,
recovery and the completion gate. Each harness gets its own rendering.

| Target (`--for`) | For | Content |
|---|---|---|
| `claude` | a `CLAUDE.md` loaded every session | the short rules |
| `agents` | `AGENTS.md`: Codex, `wrapi agent`, others | the short rules plus detail |
| `szmelc-code` | small local models | `agents` plus one-call-per-step rules |

```sh
agentic doctrine show --for claude
agentic doctrine install ./AGENTS.md            # target from the file name: CLAUDE* → claude, else agents
agentic doctrine install ./AGENTS.md --check    # writes nothing; exit 1 when missing or stale
```

`install` keeps the text between `<!-- agentic:doctrine:begin -->` and `<!-- agentic:doctrine:end -->`. It adds the
block at the end of the file, or refreshes it where it stands. Everything outside the markers stays as it is; edits
inside are replaced. Damaged or repeated markers are an error and nothing is written.

**Atomic** here is the unit of change, persistence and verification, not the number of tool calls: independent
operations still go in one batch. It is not the ATOMIC of the [identity pack](../README.md), which is a way of
analyzing (atoms with evidence).

To change the doctrine, edit `doctrine.md`. Lines between `<!-- for: TARGET… -->` and `<!-- end -->` belong to those
targets only. Then refresh the template: `agentic doctrine install harnesses/claude-code/CLAUDE.template.md` (a test
compares them).

## `agentic wrapi`

Runs the [WrAPI](https://github.com/Szmelc-INC/WrAPI) CLI (`$WRAPI_BIN`, else `wrapi` on PATH) with the same
arguments, input, output and exit code. One default differs: `agentic wrapi agent` has no step limit (`--steps 0`;
plain `wrapi agent` stops after 30 replies). Your own `--steps` wins. Flags of agentic itself (`--json`, `--root`) do
not apply; put wrapi's flags after `wrapi`.

```sh
agentic wrapi agent -C ./repo "fix the failing tests"          # here and now; --timeout 30m is wrapi's default
agentic wrapi agent start -C ./repo "document every package"   # in the background
agentic wrapi agent log ID --f
agentic wrapi agent resume ID
```

What is sent leaves the machine: no secrets, no private data. Review the result like a stranger's.
