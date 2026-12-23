---
id: midturn-message-usage-is-counted-once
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

The interactive usage driver. A message typed while a turn is running is queued into that turn.
Older Claude Code versions wrote it as a user entry in the middle of the turn, which cut the turn
in two for a rule that starts at the last user entry.

## When

Give a prompt that runs a slow tool call, for example `sleep 8 && ls`. While it runs, type a short
follow-up ("also count the files") and press Enter. Let the turn finish, then `/exit`.

Shape, measured with `claude` 2.1.346 on Haiku 5.5: 2 `chat` spans. That version does not write the
queued message as a separate user entry, so the old failure shape does not reproduce there. The
spec stays, because the ledger must hold on versions that do.

## Expectation

Calls made before and after the queued message are each reported once.

## Then

- Record whether the transcript holds a user entry between the two halves of the turn. Say which
  shape the run tested.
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
