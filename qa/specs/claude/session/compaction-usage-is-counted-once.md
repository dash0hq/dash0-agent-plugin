---
id: compaction-usage-is-counted-once
area: claude/session
runtime: claude
status: draft
input: interactive claude session with branch hooks from a --settings file, see "Interactive usage driver" in README.md
duration: ~3 min
settling: 10s
cleanup: keep
covers:
  - internal/pipeline/pipeline.go
  - internal/pipeline/usageledger.go
  - internal/transcript/transcript.go
---

## Given

The interactive usage driver. A throwaway project with a few files the model can read, so that a
handful of turns builds real context.

Compaction rewrites the conversation. Calls made before the `compact_boundary` entry carry the
largest context of the session, and a turn rule that only looks at entries after the last user
prompt loses them.

## When

Manual: run three or four turns that each read a file with `Bash` (`cat`, `wc -l`), then type
`/compact`, then one more turn, then `/exit`.

Auto: start Claude Code with `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=70` and
`CLAUDE_CODE_AUTO_COMPACT_WINDOW=100000` (the window is clamped to 100k at minimum), and give one
prompt that reads files in a loop until the context passes the threshold. The `compact_boundary`
then lands between two tool calls of the same turn.

Shape, measured with `claude` 2.1.346 on Haiku 5.5: manual, 4 `chat` spans; auto, 1 `chat` span
for the whole turn.

## Expectation

Every billed call in the transcript, before and after the boundary, is reported exactly once.

## Then

- The transcript has a `compact_boundary` entry. Without it the run proves nothing; re-run.
- The token sums over the spans equal the audit's `total` exactly, for each of the four counts.
- Priced at list price, the spans and the audit agree to the cent fraction.
- No call is reported twice: the per-call sum equals the deduped audit, not the raw line sum.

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

**`totalCostUSD` is higher than both channels after a compaction.** The summarisation call is
billed but never written to the transcript, so the plugin cannot see it. Measured on the auto run:
about a tenth of the session cost. A gap of exactly that size is expected; a gap between the spans
and the audit is a finding.
