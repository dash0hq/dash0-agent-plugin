# AGENTS.md — qa/

## Driven by the engineering plugin

The QA skills in the `engineering` plugin own this directory: `qa-setup`, `qa-run`, `qa-author`,
`qa-learn`. [setup.md](setup.md) is the adapter they read, and it is the only file to change when
the project moves.

| Command | Does | Writes to |
| --- | --- | --- |
| `/qa-setup` | Preflight, or repair a stale check. User-invoked. | `setup.md` |
| `/qa-run <spec>`, `/qa-run --explore <area>` | Executes or explores. | the runs directory |
| `/qa-author` | Writes specs. User-invoked. | the specs directory |
| `/qa-learn` | Records what a run taught. | the learnings directory |

One writer per directory, so a hand edit in the wrong place gets overwritten or quietly ignored.

## Eight runtimes

Specs target Claude Code, Codex, GitHub Copilot CLI, Grok Build, OpenCode, Amp, Pi or the GitHub Copilot app,
and say which in their `runtime:` frontmatter. Each has its own driver, its own second channel, and its
own limits on what a run can prove. `## Runtimes` in [setup.md](setup.md) is the table; read it
before running or writing anything, and never carry a result from one runtime over to another. The
Copilot app (`runtime: copilot-app`) is driven by a runner, an agent session inside the app that
creates and prompts target sessions with the app's session tools. Read
[specs/copilot-app/README.md](specs/copilot-app/README.md) before writing one of its specs: no spec
there may need a person.

Four of them differ in kind rather than in detail, and each has a page to read before writing or
judging one of its specs.

**Copilot.** Its hooks carry no numbers and no tool events the plugin uses, so its second channel —
Copilot's own OpenTelemetry file — is also the plugin's input. Agreement there proves a faithful
copy, not a correct measurement. Read `## The one thing to know before reading any spec here` in
[specs/copilot](specs/copilot/README.md).

**Grok Build.** Its headless mode fires no `afterAgentResponse`, so the driver types into an interactive
terminal and reads turn completion out of the recording. And its second channel, Grok Build's own
transcript, carries no token count at all: usage exists only in the hook payload, which is the
plugin's input. So a grok-build run can prove that a token count is *scoped* correctly and never that it
is correct. Read `## The two things to know before reading any spec here` in
[specs/grok-build](specs/grok-build/README.md).

**OpenCode.** It has no hooks, so there is no recorder and no `hooks` column: the plugin reads
the V2 event stream, and the independent record is `opencode session export`. Read `### OpenCode` under
`## Configure` in [setup.md](setup.md).

**Amp.** It has no shell hooks at all: the plugin is a TypeScript bridge Amp loads in-process, so the
recorder is a second Amp plugin rather than a wrapper, installed project-scoped into
`.amp/plugins/qa-recorder/`. Its second channel is Amp's own `--stream-json`, which is genuinely
independent and carries per-call usage. `amp threads export` is **not** a second channel: the plugin
reads it itself. Amp writes to its own dataset (`ampDataset` in the config), not `default`, so
every verification tool must be pointed at it — `qa-attrs.py` needs `--dataset <ampDataset>`
explicitly, and its default reports a clean pass over zero spans. Amp exposes no subagent spawn tool.
The helper is **detached**: it polls for up to twenty seconds and a turn's spans can arrive after
`amp` has exited, so amp runs settle for 30 s, not 10 s. Read [specs/amp](specs/amp/README.md).

**Pi.** It has no hooks: the plugin is an extension Pi loads in-process. Unlike every other
arm, a run tests **this working tree**, not an install: the driver loads `pi/index.ts` with
`--no-extensions -e`, next to a helper it builds into the run. Its second channel is Pi's own
`--mode json` stream, which carries per-call usage, so token totals are an exact check. Pi
writes to its own dataset (`piDataset`), and `qa-attrs.py` needs `--dataset <piDataset>`.
Sub-agent runs need `QA_PI_SUBAGENTS=1`, see [specs/pi/subagents](specs/pi/subagents/README.md).
Read [specs/pi](specs/pi/README.md).

## Findings

Report spec failures that are unaddressed in `findings/`. Four are open today:
[grok-build-subagent-work-produces-no-span](findings/grok-build-subagent-work-produces-no-span.md),
[amp-server-side-tools-produce-no-span](findings/amp-server-side-tools-produce-no-span.md),
[amp-mcp-calls-run-inside-code-exec](findings/amp-mcp-calls-run-inside-code-exec.md) and
[pi-background-subagent-is-outside-the-parent-trace](findings/pi-background-subagent-is-outside-the-parent-trace.md).
The amp two are limits of Amp's plugin API, not bugs — they stay open and documented.
The pi one is a limit of pi-subagents: the child is reported in full, as a linked session.

Two amp findings were fixed on 2026-09-15 and are kept for their measurements:
[amp-answering-model-call-is-never-attributed](findings/amp-answering-model-call-is-never-attributed.md)
and [amp-skill-invocation-is-not-attributed](findings/amp-skill-invocation-is-not-attributed.md).
