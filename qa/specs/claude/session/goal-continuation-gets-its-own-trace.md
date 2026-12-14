---
id: goal-continuation-gets-its-own-trace
area: claude/session
runtime: claude
status: draft
input: interactive claude session with branch hooks from a --settings file, see "Interactive usage driver" in README.md
duration: ~2 min
settling: 10s
cleanup: keep
covers:
  - internal/pipeline/pipeline.go
  - internal/pipeline/usageledger.go
  - internal/transcript/transcript.go
---

## Given

The interactive usage driver. `/goal` makes Claude Code continue on its own after a `Stop`, with no
`UserPromptSubmit` in between, so the continuation turn arrives with no trace context.

## When

Type `/goal` with a small, verifiable goal that takes the model two or three passes, for example:
create three numbered files, one per pass, then report done. Wait for the goal to finish, then
`/exit`.

Shape, measured with `claude` 2.1.346 on Haiku 5.5: 5 `chat` spans, two of them for continuations.

## Expectation

Each continuation `Stop` that brings new usage produces its own `chat` span in a fresh trace. The
span starts at the previous `Stop` and carries no skill name. A continuation `Stop` with nothing new
sends nothing.

## Then

- The number of traces is the number of prompted turns plus the continuations with new usage.
- Each continuation span's start time equals the previous `Stop`'s time, to the millisecond.
- No continuation span carries `dash0.gen_ai.tool.skill.name`.
- The token sums over the spans equal the audit's `total` exactly.

## Oracle

- Channel one, the wire: the `[dash0:trace]` lines in the run's debug log, filtered to this
  session's `gen_ai.conversation.id`. Sum the four token attributes over every `chat` and
  `invoke_agent` span.
- Channel two, the transcript: `claude/tools/claude-code-usage-audit.py <session-id> --json`,
  which dedupes by message id and covers sub-agent transcripts. Price it with
  `qa/tools/qa-cost.py`.
- Channel three, Claude Code's own figure: the last `cost-state` entry in the transcript carries
  `totalCostUSD`. It includes calls the transcript never records (see Tolerance), so it is a check
  on the other two, not a replacement.
- Dash0 itself, filtered on `gen_ai.conversation.id` and the run's `service.name`, when the
  configured dataset is readable.

## Tolerance

**Token counts vary between runs.** Only agreement between the channels is asserted. The measured
shapes are there to show that each assertion can fail.

**Turn shape is the model's choice.** A run where the model answers without the tool call, or
splits the work differently, is not a finding. Check that the shape the spec needs actually
happened (a `compact_boundary`, a second `Stop`, an interrupt marker), and re-run otherwise.

**An installed plugin exports the same session too.** It is a separate exporter with its own
service name. Read only the run's debug log and filter Dash0 on the run's `service.name`.
