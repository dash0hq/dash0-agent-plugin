---
id: resumed-session-does-not-report-history-again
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

The interactive usage driver. `--resume` starts a new process on an existing transcript. The
history in that transcript was already reported by the first process.

## When

Start a session with `--session-id <id>`, run one turn with a tool call, `/exit`. Start again with
`--resume <id>`, run one more turn, `/exit`.

Shape, measured with `claude` 2.1.346 on Haiku 5.5: 2 `chat` spans, one per process.

## Expectation

`SessionStart` on resume seeds the ledger with the calls already in the transcript, so the second
process reports only its own calls.

## Then

- The second process's `chat` span carries only the calls made after the resume.
- The token sums over both processes' spans equal the audit's `total` exactly, not the total plus
  the first process's share.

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
