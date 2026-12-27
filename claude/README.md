# Claude Code source — developer reference

This directory is the Claude Code plugin: its root is `${CLAUDE_PLUGIN_ROOT}`, and
nothing outside it ships. It holds the manifest (`.claude-plugin/plugin.json`)
and listing icon, the bootstrap wrapper (`claude-on-event.sh`), the hook
registration (`hooks.json`, declared as the manifest's `hooks` path), slash
commands, skills, and the diagnostic scripts the commands invoke (`tools/`).
Marketplaces install it as a `git-subdir` source with `path: "claude"`. This file
is the developer reference: how to build and run local changes.

Install it from the Dash0 marketplace:

```
/plugin marketplace add dash0hq/claude-marketplace
/plugin install dash0-agent-plugin@dash0
```

End-user install / configure / uninstall docs live in
[.claude-plugin/README.md](../.claude-plugin/README.md). Releasing is shared
across runtimes — see [DEVELOPMENT.md](../DEVELOPMENT.md#releasing).

## Local development

Load the working copy as a plugin, and build the binary to the exact path its
bootstrap resolves so nothing is downloaded from GitHub Releases:

```bash
# Test locally without marketplace
claude --plugin-dir /path/to/dash0-agent-plugin/claude

# Build the binary locally (instead of downloading from GitHub Releases)
VERSION=$(grep '^VERSION=' claude/claude-on-event.sh | cut -d'"' -f2)
go build -o ~/.claude/plugins/data/dash0-agent-plugin-inline/bin/on-event-${VERSION}-$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m | sed 's/x86_64/amd64/') ./cmd/claude-on-event/
```

For a `--plugin-dir` load, Claude computes
`CLAUDE_PLUGIN_DATA=~/.claude/plugins/data/<plugin-name>-inline` itself and
ignores any preset value, which is why the build target above is that exact path.
Per-session state lands in `<CLAUDE_PLUGIN_DATA>/<session_id>/` (`started`,
`trace_context.json`, `events.jsonl`, `reported_usage.json`).

## How token usage reaches a span

Each flush (`Stop`, `StopFailure`, `SubagentStop`, `SessionEnd`) reports the
transcript usage that no earlier span carries (`transcript.ReadCallUsage`).
`reported_usage.json` records, per API call (message id), the usage already
reported, so a call streamed as several entries is billed once at its last
entry's counts, and replayed history adds nothing. Turn boundaries play no part:
calls before an auto-compaction, before a message typed mid-turn, or in a turn
interrupted with Esc (which gets no `Stop`) land on the next flush. A fork
sub-agent's transcript opens with a copy of its parent's launching call; the
fork's span counts only the calls after its directive.

The transcript is parsed before the ledger lock is taken, and the lock covers
only the ledger's read-merge-write. A flush that cannot take the lock reports
nothing and leaves its calls to the next flush. A flush whose span fails to
export takes its record back, so the next flush carries those calls.

A new or resumed session's `SessionStart` seeds the ledger with every call
already in its transcript and its sub-agents' transcripts, so a resumed session
does not report its history again. A session that started under a plugin
version without the ledger switches one transcript at a time: a transcript's
first flush keeps the old rule (the open turn's calls, or nothing when no turn
is open), then uses the ledger. A ledger that does not decode is handled the
same way.

A `Stop` that finds no open turn is a continuation Claude Code ran without a
prompt, for example after a blocking `Stop` hook (`/goal`). When it has unreported
usage it gets a `chat` span in a trace of its own, starting at the previous `Stop`.

> Do **not** wire the hooks up through a project-level `.claude/settings.json` in
> this repo. If you also have the plugin installed — which most of us do, since we
> dogfood it — both registrations fire for every event and you get duplicate
> spans, with no obvious sign that is what is happening. `--plugin-dir` replaces
> the installed copy for that session instead of stacking on top of it.

## Known limitations

### Claude Code's own model calls are not captured

Token usage is read from the session transcript (`transcript.ReadUnreportedUsage`,
called from `internal/pipeline/pipeline.go`), which only walks `type == "assistant"` entries.
Claude Code also makes its own auxiliary model calls — session-title generation is the
one we have confirmed — and those are never written to the transcript as assistant
entries. They have no hook event either, so the pipeline cannot see them at all.

The result: their tokens and cost are missing from the `chat` span, and no span is
emitted for them. `/usage` in the same session does report them, because Claude Code
tracks cost in-process. A one-turn session can therefore show two models in `/usage`
but only one in Dash0:

```
claude-haiku-4-5:  536 input, 18 output, 0 cache read, 0 cache write ($0.0006)
   claude-opus-5:  2 input, 186 output, 22.6k cache read, 16.8k cache write ($0.1838)
```

The title call is doubly invisible: the pipeline reads its *output* — the transcript's
`ai-title` entry becomes `gen_ai.conversation.name` — while its usage stays unreported.

No per-session record of these calls exists on disk (`~/.claude/sessions/<pid>.json` is
process metadata; `~/.claude/stats-cache.json` is a global rollup with no session
dimension), so closing the gap needs a second telemetry source rather than a fix to the
transcript reader.

### Usage can land on the wrong span when two processes write one transcript

A session can be open in two Claude Code processes at the same time, for example in
the VS Code extension and in the desktop app. Both processes append to the same
transcript file, so their turns interleave. The transcript readers in
`internal/transcript` see one sequence of entries and do not know which process wrote
each entry.

Usage is reported per call against what earlier spans carry, so no call is lost or
counted twice. But a `Stop` reports every unreported call in the file, including the
other process's, so calls can land on the wrong process's `chat` span. Turn-scoped
readers (model, slash-command skill, turn completeness) still find a turn's start at
a typed prompt, and the other process's prompts confuse them.

Matching each `Stop` to its own prompt (issue #208) would remove this limitation.
