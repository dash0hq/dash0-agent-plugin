---
id: interrupted-turn-usage-is-counted-once
area: claude/session
runtime: claude
status: draft
input: interactive claude session with branch hooks from a --settings file, see "Interactive usage driver" in README.md
duration: ~1 min
settling: 10s
cleanup: keep
covers:
  - internal/pipeline/pipeline.go
  - internal/pipeline/usageledger.go
  - internal/transcript/transcript.go
---

## Given

The interactive usage driver. Esc stops a turn; the calls billed before it still count, and the
next prompt starts a new turn.

## When

Give a prompt that runs several slow tool calls in a row. Press Esc after the first one completes.
Give one more short prompt, then `/exit`.

Shape, measured with `claude` 2.1.346 on Haiku 5.5: 2 `chat` spans.

## Expectation

Calls billed before the interrupt are reported, once, either on the interrupted turn's span or on
the next one. None is lost and none appears on both.

## Then

- The transcript shows the interrupt marker. Without it, re-run.
- The token sums over the spans equal the audit's `total` exactly.
- Priced at list price, the spans agree with `totalCostUSD` too: no compaction happened, so there
  is no unrecorded call.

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
