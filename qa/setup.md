---
qa_root: qa
app_kind: plugin
config_file: qa/config.local.json
# The last day every check of every runtime ran. 2026-09-01 added and ran the
# cursor arm and the shared checks, but did not re-run the claude-only, codex-only
# or copilot-only ones, so it is not a full pass. 2026-08-28 did the same for the
# copilot arm. 2026-10-05 added and ran the opencode arm and the shared checks
# it depends on, and is not a full pass either.
# 2026-10-06 added and ran the copilot-app arm and the six shared checks it
# uses, the same way.
# 2026-09-15 added the amp arm, ran all fourteen of its checks against real
# sessions, fixed the two product defects they found, and re-ran them: thirteen
# green, and one still failing (server-side tool visibility), which is a
# documented Amp limitation rather than a bug to fix. No other arm was re-run
# that day, so it is not a full pass either. That matters more than usual: the
# skill fix touched shared internal/pipeline code.
# 2026-11-03 re-ran the whole amp arm — every blocking check plus all eleven
# specs — after the plugin directory was renamed to dash0-agent-plugin. Two
# checks were repaired that day (they assumed the old path and a system
# install); everything passed except the one spec documented as failing. No
# other arm was re-run, so it is not a full pass.
# 2026-11-13 added the pi arm and ran its checks and all six specs against real
# sessions on claude-code and openai-codex. Every one agreed. No other arm was
# re-run, so it is not a full pass.
last_full_pass: 2026-08-25
---

# QA setup for dash0-agent-plugin

A QA run drives a real coding-agent session against the plugin, lets it export to
a real Dash0 target, and then reads the spans back with `dash0 spans query`.
Alongside the plugin's own hooks it registers a recorder that captures every hook
payload and a snapshot of the transcript as it stood at that moment. That
recording is the pipeline's entire input, so the expectation can be computed
without the plugin's involvement, and each recorded pair is a replayable
unit-test fixture.

The target is a shared, non-disposable dataset that a QA run does not own. So
nothing in a run may be destructive, and every read must filter by
`gen_ai.conversation.id`: an unfiltered query returns other sessions, and a
count taken without that filter is meaningless. QA spans cannot be deleted
afterwards either; they stay in the dataset. Treat anything a query returns that
is not this run's own session as none of QA's business, and keep it out of every
spec, learning, finding, and report.

## Runtimes

All supported agents are covered here, **one spec tree per runtime**:
`qa/specs/claude/`, `qa/specs/codex/`, `qa/specs/copilot/`,
`qa/specs/cursor/`, `qa/specs/opencode-v2/`, `qa/specs/copilot-app/`,
`qa/specs/amp/` and `qa/specs/pi/`, each split by topic underneath. Each spec also names its
runtime in frontmatter, so the area and the field cannot drift apart. The split
is by runtime rather than by topic because a run is one driver, one credential
and one cost profile — `/qa-run codex` is a coherent thing to execute, while a
topic area spanning runtimes would need different drivers mid-run. A spec written for
one runtime says nothing about the others. They share the Go pipeline and
therefore share most invariants, but they differ in what a run can prove:

| | claude | codex | copilot | cursor | opencode | copilot-app | amp |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Driver | `qa/tools/qa-session.sh` | `qa/tools/qa-session-codex.sh` | `qa/tools/qa-session-copilot.sh` | `qa/tools/qa-session-cursor.sh`, through a pty | `qa/tools/qa-session-opencode-v2.sh`, against a private `opencode serve` | a runner: an agent session in the app, using `create_session` and `send_session_message`; `qa/tools/qa-app-run.py` prepares and collects | `qa/tools/qa-session-amp.sh` |
| What is under test | the plugin **as this machine has it installed** | the shipped install path, **provisioned into a throwaway home** | the shipped marketplace install, **provisioned into a throwaway home** | the machine's own registration, which must be the **shipped wrapper** | this checkout's `opencode-v2/` package and working-tree exporter, **loaded from a throwaway config** | the **machine's own** user-level extension and the bootstrap's binary cache, both checked to be the working tree's | the plugin **as this machine has it installed**, built from source; there is no shipped install path yet |
| Who configures it | the managed install; QA cannot | QA, from `qa/config.local.json` | QA, from `qa/config.local.json` | QA, from `qa/config.local.json`, through `CURSOR_PLUGIN_OPTION_*` | QA, from `qa/config.local.json`, as plugin options in a generated `opencode.json` | QA, through a project config `qa-app-run.py` writes into the session's worktree | the machine's `~/.amp/dash0-agent-plugin.local.md`, **except the dataset**, which QA redirects with `AMP_PLUGIN_OPTION_DATASET` |
| Second channel | the transcript, via `claude-code-usage-audit.py` | the rollout, via `qa/tools/qa-rollout.py` (usage only) | the native-OTel file, via `qa/tools/qa-otel.py` (usage **and** tool spans) | the transcript, via `qa/tools/qa-transcript-cursor.py` (turns only; **no usage**) | `opencode session export`, via `qa/tools/qa-compare-opencode-v2.py` (turns, tools **and** per-step usage) | `events.jsonl`, the app's own session log (structure only; **no usage**) | `--stream-json` stdout. **Not** `amp threads export`: the plugin reads that itself |
| Harness's own figures | `claude -p --output-format json`, including cost | `codex exec --json`; Codex reports no cost | `copilot --output-format json`; output tokens and AI credits, no input tokens | none. The TUI has no machine-readable output | `opencode run --format json`, kept but not compared | none | `--stream-json` events, and `amp threads usage <id>` |
| Sees what was sent | no | yes, through the plugin's debug log | yes, through the plugin's debug log | yes, through the plugin's debug log | yes, through the plugin's debug log | yes, through the plugin's debug log | yes, through the plugin's debug log |
| Session id | pinned with `--session-id` | discovered from the recording | pinned with `--session-id` | discovered from the recording | discovered from `opencode run --format json` | from `get_session`, passed to `collect --session-id` | the thread id, discovered from the run; amp has no `--session-id` |
| Touches the machine | yes: the binary cache, under `QA_SWAP_BINARY=1` | no | no | no. `DASH0_PLUGIN_DATA` moves the cache into the run | only OpenCode's session database: QA sessions show up in `opencode session list` | yes: the binary cache, the extension folder, and the worktree the app created | no, on the local arm. The orb arm installs into the orb |

The `pi` arm is **runnable**: driver `qa/tools/qa-session-pi.sh`, recorder
`qa/recorder/pi/`, comparer `qa/tools/qa-pi-compare.py`, the `pi-` checks below,
and [specs](specs/pi/). It differs from every other arm in one way that matters:
it tests **this working tree**, never an install. See `### Pi` below.

The `amp` arm is **runnable** for the local executor: driver, recorder,
comparison tool, [checks](#amp-toolchain-present) and [specs](specs/amp/).
The initial checks and specs were exercised against real sessions on
2026-09-15, including a five-turn conversation, MCP with two servers, and a
skill. For current coverage and its limits, see [specs/amp](specs/amp/README.md),
including subagents, which Amp has no tool for — see
[specs/amp/subagents](specs/amp/subagents/README.md).

Two findings are **fixed and verified**. Two remain open because of Amp's
plugin API limitations:

- [amp-answering-model-call-is-never-attributed](findings/amp-answering-model-call-is-never-attributed.md)
  — **fixed.** `threads export` returns the thread empty for seconds after a
  turn and then materializes it whole, so the old single 1.5 s re-read always
  missed. The helper now polls, and the bridge hands off so the poll is never
  latency. Five turns of five now match, with tokens reconciling exactly.
- [amp-skill-invocation-is-not-attributed](findings/amp-skill-invocation-is-not-attributed.md)
  — **fixed.** Amp's skill tool names its argument `name`; `ExtractSkillName`
  read only `skill`. It now falls back. **Shared code — see the caveat under
  `amp-skill-invocation-is-named`.**
- [amp-server-side-tools-produce-no-span](findings/amp-server-side-tools-produce-no-span.md)
  — **open, and staying open.** Server-executed tools fire no plugin events, so
  they reach no span. Nothing to fix in the bridge; it is documented in
  `amp/README.md` and `FEATURE_MATRIX.md` and pinned by a failing check.
- [amp-mcp-calls-run-inside-code-exec](findings/amp-mcp-calls-run-inside-code-exec.md)
  — **open, and staying open.** MCP wrappers fire no plugin events and reach no
  span. The stream names the wrappers while spans name the inner calls, so
  exact MCP tool counts cannot be verified independently.

The orb arm is `QA_AMP_EXECUTOR=orb` on the same driver — it adds `--executor`
to the `amp` call — and it is **not runnable from this repository**, because
nothing here installs the plugin into the orb. `amp-orb-install-path-exists` is
what proves an orb has one; it was verified through another project's setup
script, which is also the route `amp/README.md` recommends for orbs.

**The fix changed when spans arrive.** The helper is detached and polls for up
to twenty seconds, so a turn's spans can land after `amp` itself has exited.
Every amp check and spec settles for 30 s, not 10 s, whenever usage export is
on. A read taken too early reports `partial`, or no spans at all, for a
perfectly healthy run.

### Devin uses separate ingestion and read credentials

For a Devin canary, `authToken` in the untracked local config can be **ingestion-only**. Read spans through a separately authenticated connector for the approved target, using `dataset` and a filter on the canary's `gen_ai.conversation.id`. Do not run `token-reads-the-dataset` with an ingestion-only token or request broader permissions for it. This exception does not change the other runtimes' CLI-based readers.

Before starting Devin, run `config-is-untracked`, `config-is-complete`, and `ingest-token-reaches-the-ingress`, including its bogus-token control. Replace the CLI read check with a connector `getSpans` query for a new, unused conversation ID; an authenticated empty result passes. Pin the plugin endpoint and dataset through `DEVIN_PLUGIN_OPTION_OTLP_URL` and `DEVIN_PLUGIN_OPTION_DATASET`, and verify that they match the connector's environment. Never substitute another environment's connector.

The ingestion preflight expects HTTP 400 for malformed OTLP with the configured token and 401 with the bogus-token control. A CLI query returning 403 requiring `*:read` with an ingestion-only token does not test the connector's access.

Use a disposable project, the source-build installation in `devin/README.md`, and `devin --export` as the independent session record. Capture real hook payloads with a project-scoped recorder alongside the installed plugin. Disable imported agent configurations and cloud plugins for a local-only canary; keep `omit_io: true`. Compare completed turns and actual tool calls against Dash0, including parent IDs, prompt IDs, and redaction. A connector search has no precision control: if it appears to omit spans, inspect the complete trace before reporting a count mismatch. Live cloud, Desktop, Windows, and macOS qualification remain separate from a Linux CLI canary.

### Amp reads its own dataset key

Every other runtime's arm reads `dataset`. The `amp` arm reads **`ampDataset`**
instead, so QA sessions can be pointed at a dataset of their own rather than at
the shared `default` alongside real work. Every `<ampDataset>` below means that
value from `qa/config.local.json`.

**On this machine the two are both `default` today.** Measured 2026-10-12: the
QA token reads `default` and answers 403 for every other dataset name,
including one that does not exist, so it is scoped to that one dataset and the
separation the mechanism allows is not in effect here. Nothing about a run's
correctness depends on it — every read filters by `gen_ai.conversation.id`, so
a run never counts another session's spans — but a QA session's spans do land
next to real work, and they cannot be deleted afterwards. Point `ampDataset`
somewhere else as soon as a token that can read it exists.

That is possible without provisioning anything, because the harness prefix
outranks the config file. Measured 2026-09-15 against a local listener capturing
the `Dash0-Dataset` header, with the machine's own file saying `default`:

| Environment | `Dash0-Dataset` sent |
| --- | --- |
| nothing set | `default` |
| `AMP_PLUGIN_OPTION_DATASET=qa-probe-dataset` | `qa-probe-dataset` |
| `DASH0_DATASET=qa-probe-dataset` | `default` — the file still wins |

So the driver exports `AMP_PLUGIN_OPTION_DATASET` from `ampDataset` and reads
back with the same value. The machine's `~/.amp/dash0-agent-plugin.local.md` is
never edited, and a normal Amp session outside QA keeps going to `default`.
`DASH0_DATASET` is not a substitute and must not be used here: the third row is
why, and it fails as a healthy run with zero spans found.

The other four arms were deliberately **not** moved. `claude` structurally
cannot: its dataset comes from a managed `remote-settings.json` that QA cannot
change, which is the whole reason
`qa-reads-the-environment-the-plugin-writes-to` exists. Moving `codex`,
`copilot` and `cursor` is possible, since QA provisions those, but it is a
separate change with its own re-verification and is not done here.

Amp takes the machine's install for the same reason `claude` does, but not for
the same cause: the personal plugin directory *does* follow `XDG_CONFIG_HOME`
(measured 2026-09-15 — `XDG_CONFIG_HOME=/tmp/… amp plugins list` drops `dash0`
and keeps the workspace plugins), so a throwaway home is available and was
deliberately not taken. Testing the real install is the point here, since the
install is a hand-built directory copy rather than a marketplace artifact.

The orb arm is a flag on the same driver, `QA_AMP_EXECUTOR=orb`, but a local
install is not copied to an orb, so the orb needs its own install and this
repository has no `.amp/` setup script to do it. That is what makes the arm
unrunnable here rather than merely untested. See `amp-orb-install-path-exists`
below for what an orb has to have before the arm is worth running.

The asymmetry is not a preference, it is what each host allows. Claude Code's
options arrive from a managed `remote-settings.json` that beats every override,
so QA has to take the install as it finds it. Codex and Copilot have no managed
layer at all, so QA provisions one and gets a hermetic run in exchange. Cursor
sits between the two and allows exactly one of the pair: its stored login does
not travel — a copied `cli-config.json` does not authenticate, and
`CURSOR_CONFIG_DIR` moves the configuration without moving where hooks are read
from — so the registration must be the machine's. But Cursor passes the
launcher's environment to hook processes, which Copilot does not, so QA can point
that registration at the QA target for the duration of the run and nothing else
changes.

**Copilot inverts the shape of the evidence, and a report read without knowing
that is wrong in both directions.** On the other two runtimes the hook recording
is the pipeline's whole input, so it alone implies every span. Copilot's hooks
carry no numbers and no tool events the plugin consumes: the plugin reads
Copilot's own OpenTelemetry file at each turn boundary, and every token, model
and tool span comes from there. Its cost figure stays in the file, deliberately. So

- the `hooks` column expects a `chat` span and says `-` for the rest;
- the tool and token comparison runs against the OTel file, which is *also the
  plugin's input*, so agreement proves a faithful copy and not a correct
  measurement;
- a Copilot run has exactly one fully independent record, the hook lifecycle,
  and it can only speak for turns.

**Cursor inverts a different thing, and it is the second channel rather than the
first.** Its hook recording is the pipeline's whole input, exactly as on Claude
and Codex, so it implies every span and the `hooks` column is a real expectation
for all three span types. What it lacks is a second reading of a token count.
Cursor exposes usage in one place, the `afterAgentResponse` payload, and that
payload is the plugin's input; the agent transcript carries no number of any
kind. So

- the token column reads `-` in both non-Dash0 columns, and nothing is compared
  against it;
- the transcript corroborates the **turn count**, from its `<user_query>`
  entries, and that is the whole of what it corroborates;
- its tool count is printed and never compared. It is a superset in another
  vocabulary: measured 2026-09-01, 15 `tool_use` blocks against 11 hooks,
  because Cursor collapses `Glob` and `Grep` into one hook name and records
  internal plumbing that fires no hook at all.

A cursor spec can therefore assert that a token count is *scoped* correctly —
turn 2 is not turn 1 plus turn 2 — and never that it is correct.

**What each runtime therefore cannot answer.** A `claude` run cannot see the
bytes the plugin sent, so questions about the wire belong in `test/e2e/`. A
`codex` or `copilot` run cannot tell you whether that CLI's install on this
machine is configured correctly, because it does not use it — a `cursor` run is
the opposite and says nothing about any install but this machine's. A `copilot`
run cannot independently confirm a token count, and a `cursor` run cannot either,
for the reasons above. No runtime's result carries over to another: a fix
verified on `claude` is unverified on `codex` until a `codex` spec says
otherwise, and the same for `copilot` and `cursor`.

`test/contracts/cursor.sh` and `test/e2e/` still own what no session can reach on
this runtime: the installer's own behaviour, the uninstaller's, and the bytes on
the wire.

**The Copilot app's driver is an agent inside the app, and that changes what a
run is.** The app is a desktop GUI with no headless mode, so no script outside it
can launch a session or send a prompt. A **runner**, an agent session in the app
executing `/qa-run`, does both with the app's own session tools
(`create_session`, `send_session_message`), and runs `qa/tools/qa-app-run.py`
and `qa/tools/qa-fake-model.py` with its shell tool. A person starts the runner
and nothing else. Three consequences:

- **No spec may need a person.** No tool an agent has can press Stop or quit the
  app, so a stopped turn and a reopened session are not specs; the extension
  tests cover them.
- **The second channel is structure only.** `events.jsonl` is the app's own
  persisted log and is not the plugin's input — the extension reads the live
  stream — so tool calls, sub-agents, parents and models are a real cross-check.
  It carries no `assistant.usage` at all (measured 2026-10-06 on
  `qa/runs/copilot-app-first-turn-rerun2-20261006`: 63 events, none of them
  usage), so a token count exists only in the plugin's debug log, which is the
  plugin's own output. A `copilot-app` run can say where tokens were put and never
  whether they are right.
- **What is under test is this machine's install.** The extension the app loads
  is the user-level `~/.copilot/extensions/copilot-app`, and the binary is the one
  in the bootstrap's cache. QA checks both against the working tree before every
  run rather than provisioning a hermetic copy, because the app reads extensions
  from only those two places. `test/e2e/copilot_app_e2e_test.go` owns what a
  session cannot reach: the exact bytes, and failure shapes the app will not
  produce on demand.

### Pi

| | pi |
| --- | --- |
| Driver | `qa/tools/qa-session-pi.sh`, one `pi --mode json -p` invocation with every prompt, so all turns share one session |
| What is under test | this working tree's `pi/index.ts` and a helper built from it into the run directory, loaded with `--no-extensions -e`. Never an install |
| Who configures it | QA, through `PI_PLUGIN_OPTION_*`, which outranks every config file. The dataset is **`piDataset`** |
| Second channel | Pi's own `--mode json` stream, `stream.jsonl`. The plugin never reads it, and it carries per-call usage |
| Harness's own figures | the same stream, per assistant `message_end` |
| Sees what was sent | yes, through the plugin's debug log |
| Session id | the stream's `session` header, which is also `gen_ai.conversation.id` |
| Touches the machine | no. Pi's session file goes into the run directory, and the machine's extensions, skills and MCP servers do not load. An empty `.pi/dash0-agent-plugin.local.md` in the run's project shadows the developer's `~/.pi` file. Pi's login in `PI_CODING_AGENT_DIR` is read, not written |
| Sub-agents | `QA_PI_SUBAGENTS=1` loads pi-subagents from the caller's agent directory and gives Pi an agent directory inside the run, so no user agent or setting is read. Only `claude-code` works there, because it brings its own login |

Three sharp edges, each measured on 2026-11-13:

- `--no-extensions` also drops a provider that is itself an extension, such as
  `claude-code`, and Pi's built-in MCP support. The driver loads the
  `claude-code` extension from the caller's agent directory and, for MCP runs,
  `builtin:mcp` explicitly. Without the second, an MCP prompt reaches no MCP
  tool, and the counts still agree on whatever the model did instead.
- Built-in MCP also reads the user's own `mcp.json`. The `--tools` allowlist is
  the isolation: an entry that starts with `mcp__` keeps only the MCP tools it
  names.
- Dash0 normalizes `gen_ai.request.model` at ingest
  (`claude-haiku-4-5-20251001` is stored as `claude-haiku-4-5`) and keeps the
  sent value in `dash0.gen_ai.request.model.original`. The comparer reads the
  original.

## Layout

- specs:     qa/specs/<runtime>/<topic>/   (`claude/session`, `codex/subagents`, `copilot/turns`, `cursor/mcp`, `opencode-v2/turns`, ...)
- learnings: qa/learnings/
- findings:  qa/findings/        (open spec failures only; a fixed one is deleted)
- runs:      qa/runs/            (gitignored)
- fixtures:  qa/recorder/, qa/tools/
- config:    qa/config.local.json (gitignored), qa/config.local.json.example

## Configure

`qa/config.local.json` holds the API endpoint, the tokens, and the dataset. Copy
the example and fill it in. Ask the team for the values; they are the same ones
the `dash0` repository's QA setup uses. Never invent a token, a URL, or a tenant
name, and never lift one out of shell history or an earlier transcript.

```sh
cp qa/config.local.json.example qa/config.local.json
chmod 600 qa/config.local.json
```

| Key | Meaning | Sharp edge |
| --- | --- | --- |
| `apiUrl` | Where spans are read from | Must be the API host, not the ingress host. The two differ only in a hostname prefix, and pointing at the wrong one fails as a connection error rather than an auth error. |
| `appUrl` | UI base for a session link | Only used to build a human link. `internal/sessionurl/sessionurl.go` derives the same value from the ingress host, so a mismatch here means a report links somewhere the spans are not. |
| `ingestUrl` | Where the plugin is expected to write | For `claude`, nothing is sent here: it exists so a check can prove QA reads the environment the plugin writes to. For `codex`, `copilot` and `cursor`, this is where the install actually exports. |
| `authToken` | Reads spans back, and for `codex`, `copilot` and `cursor` also ingests them | A live token, and it must do **both**. The `claude` runtime only reads, so a read-scoped token is enough there. The other two provision the install and hand this same token to the plugin, and a token that cannot ingest 401s on every export — a run that looks perfectly healthy and reports zero spans. `ingest-token-reaches-the-ingress` proves it before a session is paid for. The two permissions really are separate, so reading is no guarantee of ingesting: measured 2026-08-26, an ingest-scoped token answers a query with `403 ... *:read permission is required`, and measured 2026-08-28, an access token copied out of the `dash0` CLI's own profile gets `401` from the ingress. Ask the team for the QA token rather than improvising one from a CLI profile. |
| `dataset` | The dataset to read, and for `codex`, `copilot` and `cursor` to write. **Not used by the `amp` arm** | Must be the installed plugin's `DATASET`, which is `default`, not `qa`. Reading a *different readable* dataset returns an empty result that looks exactly like the plugin having sent nothing. |
| `piDataset` | The dataset the `pi` arm writes to and reads back, via `PI_PLUGIN_OPTION_DATASET` | A dataset of its own, not `default`. The token must read and ingest it: measured 2026-11-13, a token scoped to `pi-qa` answers `403` for a read of `default` and `401` for an ingest into it. |
| `ampDataset` | The dataset the `amp` arm writes to and reads back, via `AMP_PLUGIN_OPTION_DATASET` | A dataset of your own, deliberately not `default`, so QA sessions stay out of the shared dataset. The override only works through the harness prefix; `DASH0_DATASET` loses to the machine's config file and silently leaves spans in `default`. |
| `org` | Organization slug | Informational. |

> [!IMPORTANT]
> **This machine's QA token is scoped to the amp dataset only.** That is what
> the `amp` arm needs and all it needs. The consequence is that the `claude`,
> `codex`, `copilot` and `cursor` arms cannot run here: they read and write
> `default`, and `token-reads-the-dataset` fails for them with a 403. Getting a
> `default`-capable token back is what unblocks them; nothing about their checks
> changed.

The `dash0` CLI's own active profile is deliberately not used. It carries its own
dataset, which on this machine resolves to one the token cannot read, and every
QA command therefore passes `--api-url`, `--auth-token`, and `--dataset`
explicitly.

> [!CAUTION]
> `authToken` is live, against a shared environment, and on the `codex`,
> `copilot` and `cursor` runtimes it can write as well as read. It never goes into a ticket, a
> message, a commit, or a screenshot. `qa-compare.py` strips it from any command
> it prints, and `run-dir-carries-no-real-credential` checks that no run directory
> picked it up.

> [!TIP]
> **Do not improvise the token out of the `dash0` CLI's profile.** It is tempting,
> because it is right there and it reads the dataset. It is a short-lived OAuth
> access token that expires within the hour, and it cannot ingest at all, so a
> `codex`, `copilot` or `cursor` run configured with it 401s on every export and
> reports zero spans. Both were measured on 2026-08-28. The symptom of the first is
> `qa-compare.py` and `qa-attrs.py` exiting 2 with `401 invalid or expired OAuth
> access token` in the middle of an otherwise green run; the symptom of the second
> is a healthy session with nothing in Dash0. Ask the team for the QA token.

### Claude Code

**The thing under test is not configured by QA.** The installed plugin runs with
its own configuration, which on a Dash0 machine comes from
`~/.claude/remote-settings.json` under
`pluginConfigs/dash0-agent-plugin@dash0/options` and arrives as
`CLAUDE_PLUGIN_OPTION_*`. `qa/tools/qa-session.sh` adds one thing to the session:
a second hook handler, registered in a scratch project's `.claude/settings.json`,
generated from `claude/hooks.json` so it cannot miss an event the plugin acts on.

**What is configured is the read side**, and only the read side. The comparison
reads back through `apiUrl`, `authToken`, and `dataset`; nothing in a `claude` run
tells the plugin anything.

Authoritative request shape: `claude/hooks.json` for the event list,
`DEVELOPMENT.md` for the span and attribute contract, `internal/otlp/otlp.go` for
the wire format. Worked example payloads now come from the runs themselves:
`qa/runs/<id>/record/events/*.json` are real payloads, paired with the exact
transcript bytes the pipeline would have read.

> [!CAUTION]
> **Never write a `dash0-agent-plugin.local.md` into a QA project.** The wrapper's
> `load_settings` reads a project-level config file for *every* registration in
> the session, and its `auth_token` becomes `CLAUDE_PLUGIN_OPTION_AUTH_TOKEN` for
> the installed plugin too. An earlier version of this harness did exactly that:
> the installed plugin kept its real endpoint, received a QA token, and got a 401
> on every export. Six probe sessions produced zero spans in Dash0 and the run
> read as "the plugin sends nothing". `no-project-config-overrides-the-install`
> is the check for it.

**What cannot be reconfigured, and what that costs.** The options
`~/.claude/remote-settings.json` supplies beat every `DASH0_*` value, and neither
`env -u` nor `--settings` overrides them — both were tried. So a run cannot
choose the dataset, cannot turn on `omit_io`, and cannot turn on the plugin's
debug payload log. There is therefore **no transport-level channel**: a question
about the exact bytes on the wire cannot be answered without reconfiguring the
install, and reconfiguring it is what the caution above forbids. Answer those
questions in `test/e2e/` instead, which owns the wire format against a mock.

#### Testing an unreleased change

By default a run tests the installed release, because that is what the machine
actually runs. `QA_SWAP_BINARY=1` builds the working tree over the installed
binary cache for the duration of the run and restores it on exit, including on
failure. It is opt-in because that cache is shared with the developer's own live
sessions.

### Codex

**QA provisions the thing under test, into a throwaway home.** There is no
managed Codex configuration to defer to, and mutating the developer's `~/.codex`
would register the QA recorder for their own live sessions. So
`qa/tools/qa-session-codex.sh` creates a `mktemp -d` home, runs the shipped
`install-codex.sh` into it with `HOME` and `XDG_STATE_HOME` pointed there, and
deletes it afterwards. Nothing outside that directory is written, so unlike the
`claude` runtime there is nothing to restore and no shared cache to disturb.

What that buys, and what it costs, is in `## Runtimes` above. The short version:
the run tests the shipped install path against a real Dash0 target, and says
nothing about the install on this machine.

Registration order is load-bearing. Codex enforces hook trust, and the trust key
is `<resolved config path>:<event>:<group index>:<handler index>`, so:

1. `qa/tools/qa-codex-hooks` writes the recorder's block first, into an empty
   `config.toml`, claiming group index 0. It walks `codex.HookEvents` and calls
   `codex.TrustHash`, so the recorder covers exactly the events the plugin acts
   on and is trusted by exactly the rule the product reproduces.
2. `install-codex.sh` appends the plugin's block, which counts the existing group
   and correctly takes index 1.

Reverse those and both blocks claim index 0, one of them is untrusted, and Codex
skips it **in silence** — no prompt, no log line, no error. The observed symptom
is a healthy session with an empty recording, which is why
`codex-recorder-is-trusted-and-the-plugin-keeps-its-index` is blocking and why it
is worth its runtime. Two further traps in the same area: the trust key embeds
the *resolved* config path, so a config.toml that is copied rather than
regenerated is untrusted at its new path; and `codex.StripManagedBlock` removes
anything between the plugin's markers before counting groups, so the recorder's
block must not wear those markers.

> [!CAUTION]
> **Never write a `.codex/dash0-agent-plugin.local.md` into a QA project.** The
> bootstrap prefers a project-level config over the global one, so it would
> silently retarget the very install the run just provisioned. This is the same
> trap the `claude` runtime has, reached by a different door.

**Auth.** `OPENAI_API_KEY` is used when set, through `codex login --with-api-key`
into the throwaway home. That is the clean path: an API key is not refreshed, so
nothing about the machine's own login can be affected.

> [!WARNING]
> `QA_CODEX_REUSE_LOGIN=1` symlinks `~/.codex/auth.json` instead. It is symlinked
> rather than copied so no live credential is duplicated onto disk, but Codex
> **refreshes** that file, and a refresh that lands as an atomic rename replaces
> the symlink and leaves the machine's real login holding a rotated-away refresh
> token. The blast radius is the developer's `codex login`, not the plugin. It is
> opt-in for that reason; prefer a key.

**Knobs.** `QA_MODEL`, `QA_CODEX_BINARY=working-tree` (build the working tree
instead of installing the release — safe by default here, since the binary goes
into the throwaway home), `QA_CODEX_SANDBOX`, `QA_KEEP_SCRATCH=1` (keep the
throwaway home, which holds the ingest token, for debugging),
`QA_CODEX_BYPASS_TRUST=1` (see below), and two that unlock behaviour a plain
`codex exec` cannot reach:

- `QA_CODEX_RESUME="<second prompt>"` drives a second turn into the same session
  through `codex exec resume --last`. One exec session is one turn, so without it
  "this turn's usage" and "the session's usage" are the same number and a
  per-turn bug is invisible.
- `QA_CODEX_MULTI_AGENT=1` adds `--enable multi_agent_mode`. Sub-agents are off
  by default in 0.149.1, so without it a prompt asking the model to delegate is
  simply answered directly.

`QA_CODEX_BYPASS_TRUST=1` passes `--dangerously-bypass-hook-trust`. It exists to
isolate one failure: if a run records nothing and recording appears with this
flag, the reproduced hashes in `internal/source/codex/trust.go` are stale against
the installed Codex. A run that needed it proves nothing about trust, the
manifest records `trust_bypassed`, and the report must say so.

Authoritative shapes: `codex/hooks.json` and `codex.HookEvents` in
`internal/source/codex/trust.go` for the event list — the two are separate lists
and `test/consistency` fails when they diverge — `internal/source/codex/codex.go`
for how a payload is normalized, `internal/source/codex/rollout.go` for where
usage comes from, and `DEVELOPMENT.md` for the attribute contract.

### GitHub Copilot CLI

**QA provisions the thing under test, into a throwaway home**, for the same
reasons as Codex: there is no managed Copilot configuration to defer to, and
registering the QA recorder in the developer's `~/.copilot` would attach it to
their own live sessions. `qa/tools/qa-session-copilot.sh` creates a `mktemp -d`
home, points `HOME` and `COPILOT_HOME` at it, and installs the plugin the way a
user does:

```
copilot plugin marketplace add <repo root>
copilot plugin install dash0-agent-plugin@dash0
```

That is the repository's real `.github/plugin/marketplace.json` and the real
`copilot/` package, so the manifest, the camelCase `hooks.json`,
`${PLUGIN_ROOT}` resolution and the bootstrap are all the shipped ones. By
default the bootstrap then downloads the release binary;
`QA_COPILOT_BINARY=working-tree` pre-places a locally built one where it looks.
Nothing outside the throwaway home is written, so there is nothing to restore.

**Registration needs no ordering care.** Copilot has no hook-trust mechanism, so
unlike Codex there is no index to get right and no silent skip to guard against:
the recorder goes into `$COPILOT_HOME/hooks/qa-recorder.json` at user scope and
the plugin's hooks are simply additive.

The recorder's lifecycle events are generated from `copilot/hooks.json`, so it
cannot miss an event the plugin acts on. It also registers `postToolUse`,
`postToolUseFailure`, `subagentStart` and `subagentStop`, which the plugin
deliberately ignores — that makes them a second opinion QA gets for free, and
`qa-compare.py` prints them as such rather than as an expectation. `preToolUse`
is never registered: it is Copilot's only fail-closed event, so a hook that
stumbles there blocks the session's tools.

**Native OTel is where every number comes from, and the driver is the launcher.**
The plugin cannot enable it — Copilot passes no launch environment to hook
processes — so in production the `dash0-configure` skill installs a shell
function that exports `COPILOT_OTEL_ENABLED`,
`COPILOT_OTEL_FILE_EXPORTER_PATH` and
`OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT` before running the real
`copilot`. The driver exports the same three. The path is **not** communicated
to the plugin: `internal/source/copilot.OtelDir()` resolves a fixed path under
`$HOME`, and the two sides can only agree on a baked-in convention. The driver
therefore writes into that convention path under the throwaway `HOME` rather
than setting `DASH0_COPILOT_OTEL_DIR`, so a run exercises the agreement instead
of papering over it.

Two deliberate differences from the launch function:

- **The file is kept**, not deleted at exit. It is the run's second channel, and
  a run directory that threw its evidence away cannot be re-read.
- **Both turns of a resumed run share one file.** The launch function gives each
  launch its own, which is the easy case; a fixed
  `COPILOT_OTEL_FILE_EXPORTER_PATH` is the documented alternative to that
  function and gives one file for both. The shared file is the harder case, and
  it is what caught the cursor defect below, so it is what the driver does.

> [!CAUTION]
> **Never write a `.copilot/dash0-agent-plugin.local.md` into a QA project.** The
> bootstrap prefers a project-level config over the global one for *every*
> registration in the session, so it would silently retarget the install the run
> just provisioned. This is the same trap the other two runtimes have, reached by
> a third door. The driver writes its config into the throwaway `HOME` only, and
> `copilot-driver-writes-no-project-config` is the check for it.

**Auth.** `COPILOT_GITHUB_TOKEN`, `GH_TOKEN` or `GITHUB_TOKEN`, in Copilot's own
order of precedence; the driver falls back to `gh auth token`. The throwaway home
carries no stored login, so without one of these the session fails at auth. A
`gh auth token` from a `gh auth login` works — verified 2026-08-28 against
Copilot CLI 1.0.80 with a token scoped `gist, read:org, repo`.

**Knobs.** `QA_MODEL`, `QA_COPILOT_BINARY=working-tree`, `QA_KEEP_SCRATCH=1`
(keeps the throwaway home, which holds two live tokens),
`QA_COPILOT_SKILL=1` (installs the `qa-echo` fixture into
`$COPILOT_HOME/skills/`), and two that unlock behaviour a single plain run
cannot reach:

- `QA_COPILOT_RESUME="<second prompt>"` drives a second turn into the same
  session through `copilot --resume=<id>`. One prompt-mode invocation is one
  turn, so without it "this turn's usage" and "the session's usage" are the same
  number and a per-turn bug is invisible. This is exactly how the cursor defect
  was found.
- `QA_COPILOT_NO_OTEL=1` runs with native OTel off. That is the plugin's
  documented degradation — a chat span per turn, no usage, no tool spans — and a
  spec asserting it needs this. Nothing else should use it: with no file, the
  second channel reports nothing and the run rests on the hook record alone.

Authoritative shapes: `copilot/hooks.json` for the event list,
`internal/source/copilot/copilot.go` for how a payload is normalized,
`internal/source/copilot/otelfile.go` for how a turn is recovered from the OTel
file, `copilot/README.md` for the sub-agent and tool-span design, and
`DEVELOPMENT.md` for the attribute contract.

### Cursor

**QA does not provision the thing under test, and it does not take it as it finds
it either.** Cursor allows exactly one of the two moves the other runtimes make.

*Why not a throwaway home.* Cursor's stored login does not travel. A copied
`cli-config.json` does not authenticate — measured 2026-09-01, a throwaway home
with that file still failed with `Authentication required` — and
`CURSOR_CONFIG_DIR`, which does move `hooks.json`'s directory according to the
CLI's own path resolution, turned out not to move where hooks are actually read
from: a session started fine against a redirected config directory and fired not
one hook from it. So the registration is the machine's `~/.cursor/hooks.json`,
under the real `HOME`, exactly as on the `claude` runtime.

*Why QA can still configure it.* Cursor passes the launcher's environment to hook
processes, which Copilot does not, and `internal/harness` ranks
`CURSOR_PLUGIN_OPTION_*` above the configuration file. So the driver exports the
QA endpoint, token, dataset, team name and debug log for the duration of the
session, and the developer's own `~/.cursor/dash0-agent-plugin.local.md` loses on
every key that matters. That is not a nicety: on the machine this was built on the
install exports to production while `qa/config.local.json` reads development, so
without the override the run is a healthy session with no spans to find.

*What it leaves alone.* `DASH0_PLUGIN_DATA` points into the run directory, so both
the bootstrap's binary cache and the plugin's session state live there and the
shared cache under `~/.local/state` is never written — the developer's live
sessions keep the binary they had. The recorder goes into
`$PROJECT/.cursor/hooks.json`, at project scope, so `~/.cursor/hooks.json` is not
edited either.

> [!CAUTION]
> **The registered wrapper must be the one the checkout ships, and the driver
> refuses otherwise.** A wrapper from before 0.1.25 read the configuration file
> itself and re-exported every value, including
> `export CURSOR_PLUGIN_OPTION_AUTH_TOKEN="$val"` — the same high-precedence form
> the driver uses. So it overwrites the QA token with the developer's own and every
> export 401s while the session runs perfectly. Measured 2026-09-01 against the
> v0.1.19 wrapper: 6 hooks recorded, both spans built and logged, zero spans in
> Dash0, and the report read as total telemetry loss. Configuration moved into Go
> after 0.1.24, so the shipped wrapper exports nothing.
>
> The driver compares the registered file against `cursor/cursor-on-event.sh` byte
> for byte rather than checking the `VERSION=` string, so a hand-edited wrapper at
> the right version is caught too. The remedy is a re-install.
> `QA_CURSOR_ALLOW_STALE=1` overrides it for the one case where testing the old
> install *is* the question; the manifest records `wrapper_matches_shipped: false`
> and `qa-compare.py` warns above the counts.

> [!CAUTION]
> **Never write a `.cursor/dash0-agent-plugin.local.md` into a QA project.** The
> same trap the other three runtimes have, reached by a fourth door: the config
> lookup prefers the working directory's copy over the one in `$HOME`, so a
> project-level file would outrank the QA environment for `enabled` and for
> anything the driver does not override. `cursor-driver-writes-no-project-config`
> is the check for it.

**QA cannot register its own wrapper instead**, and this is why the caution above
is a refusal rather than a workaround. Cursor honours the user-scope and the
project-scope hook file **together** — measured 2026-09-01, a project file's hooks
fired and the machine's kept firing — so a second registration of the plugin would
emit every span twice.

**Two ways the user's own configuration still wins, and the driver stops on
both.** `auth_token_keychain_service` in `~/.cursor/dash0-agent-plugin.local.md`
outranks `CURSOR_PLUGIN_OPTION_AUTH_TOKEN` by design, so the session would export
with that token instead of the QA one. And `enabled: false` returns before the
plugin reads anything, so the session emits nothing at all. Neither is a product
defect and neither is fixable from inside a run, so the driver refuses rather than
reporting a telemetry loss it caused itself.

**The driver types into a terminal.** `cursor-agent -p` fires neither
`beforeSubmitPrompt` nor `afterAgentResponse`, and `afterAgentResponse` is the
only event carrying usage and the only one that becomes a `chat` span. See
`### Cursor` under `## Stimulate` for the mechanics, and
[learnings/cursor-print-mode-fires-no-turn-hooks.md](learnings/cursor-print-mode-fires-no-turn-hooks.md)
for the measurement.

**Auth.** The machine's own `cursor-agent login`. Nothing is passed in and nothing
is written, so unlike `QA_CODEX_REUSE_LOGIN` a run cannot rotate or invalidate it.

**Knobs.** `QA_MODEL`, `QA_CURSOR_BINARY=working-tree` (build the working tree
over the run's own cache instead of letting the bootstrap download the release —
worth defaulting to, since a developer machine's install lags the checkout),
`QA_CURSOR_RESUME="<second prompt>"` (a second turn typed into the session that is
already open — no resume flag and no relaunch, which is a real advantage over the
other two multi-turn runtimes), `QA_CURSOR_MCP=1` (register the `qa/mcp-fixture/`
stub at project scope), and `QA_CURSOR_ALLOW_STALE=1` (see above).

Authoritative shapes: `cursor/hooks.json` for the event list,
`internal/source/cursor/cursor.go` for how a payload is normalized and which
events are dropped, `cursor/README.md` for the design, and `DEVELOPMENT.md` for
the attribute contract.

### OpenCode

**There is no hook and no recorder.** The plugin subscribes to the OpenCode V2
server's event stream and pipes it to the Go exporter, so there is no per-event
payload to capture the way the other runtimes do. The independent record is
OpenCode's own session store, read after the run with `opencode session export`.
So the `hooks` column the other runtimes print does not exist here, and a span
that is missing because its event never reached the plugin looks the same as one
the pipeline dropped. `plugin-debug.log` still splits "never built" from "built
and lost".

**QA provisions the configuration, not an install.** `qa/tools/qa-session-opencode-v2.sh`
writes an `opencode.json` into a `mktemp -d` directory and points
`XDG_CONFIG_HOME` at it. That file loads this checkout's `opencode-v2/` package with
the working-tree exporter as its `executable` option. There is no OpenCode release
asset yet, so the working tree is always what is under test. The developer's own
`~/.config/opencode/opencode.json`, their installed plugin and their background
service are not used. The provider login and the session database in
`~/.local/share/opencode` are the machine's, which is what lets a run authenticate
without a key.

> [!CAUTION]
> **Every plugin option must be set explicitly.** Options beat the user file
> `~/.opencode-v2/dash0-agent-plugin.local.md` key by key, and any key left out is read
> from it. On a developer machine that file holds a real endpoint and token, so a
> missing `otlp_url` sends QA spans to the developer's target. The driver sets all
> of them and `team_name: dash0-qa`, which is how
> `opencode-driver-isolates-the-config` proves no key leaked. Two things the
> file can still do: `enabled: false` turns the run off, and a project-level
> `.opencode-v2/dash0-agent-plugin.local.md` would replace the user file. The driver's
> scratch project has neither.

**The driver uses a long-lived `opencode serve`**, on a free port with a one-time
password, and runs each turn with `opencode run --server`. A resumed turn and the
session export need the server the turns ran on. `opencode run --standalone`
is covered by `TestE2EOpenCodeV2SurvivesShutdownSignal` in `test/e2e/` instead:
its server signals its process group with SIGTERM before the plugin delivers
`session.execution.succeeded`, which is why `cmd/opencode-v2-on-event` ignores those
signals and ends on stdin EOF. Measured 2026-10-05, a live standalone run exported
both spans with tokens equal to the export.

> [!WARNING]
> **The first run after the OpenCode config changes can hang** before the server
> opens its database, with nothing logged after `cli starting`. Seen four times on
> 2026-10-05 with OpenCode 2.0.15; the same command run again finished in seconds.
> The cause is not known. `QA_TURN_TIMEOUT` (default 300 seconds) turns the hang
> into a failed run instead of a stuck one; re-run it.

**Prerequisite.** `opencode-v2/node_modules` must exist: `(cd opencode-v2 && npm ci)`.

**Knobs.** `QA_MODEL` (default `opencode/muse-spark-1.3-contributor-free`, a
free model; any `provider/model` this machine is logged in to works),
`QA_OPENCODE_V2_RESUME="<second prompt>"` (a second turn in the same session, through
`opencode run -s`), `QA_OMIT_IO=false` (export prompts and tool IO; the default is
the product's own, `true`), and `QA_KEEP_SCRATCH=1` (keep the scratch config,
which holds the ingest token).

Authoritative shapes: `opencode-v2/index.js` for which V2 events cross into the
exporter and which fields survive, `internal/source/opencodev2/opencodev2.go` for how
they become spans, `opencode-v2/README.md` for the design, and `DEVELOPMENT.md` for
the attribute contract.

### GitHub Copilot app

**QA uses this machine's install and points one session at the QA target.** The
app loads an extension from exactly two places, the user-level
`~/.copilot/extensions/` and a repository's committed `.github/extensions/`, and
it starts the extension inside the app's own process tree, so there is no
throwaway home to provision. Instead `qa/tools/qa-app-run.py prepare` makes the
machine's install the thing under test and confines the QA configuration to the
session:

- It fails unless `~/.copilot/extensions/copilot-app` is byte-identical to
  `copilot-app/`. Installing is the person's job, once, and is reversible by
  moving the folder back. Only `swap-in`, below, writes into `~/.copilot`.
- It fails if the session's directory also has a `.github/extensions/`. Two
  copies of the extension join one session and every span arrives twice.
- It builds `cmd/copilot-app-on-event` into the bootstrap's cache with
  `-buildvcs=false`, so the binary is a function of the code alone and
  `copilot-app-binary-is-the-working-tree` can compare bytes. The bootstrap uses a
  cached binary instead of downloading, which is also how a run tests code no
  release has shipped yet.
- It refuses a directory whose repository does not gitignore
  `.copilot/dash0-agent-plugin.local.md`, because that file holds the QA token.
  The QA project's `.gitignore` covers `.copilot/`. This repository's does not, so
  a session on `dash0-agent-plugin` is never a QA session.
- It writes `.copilot/dash0-agent-plugin.local.md` **into the session's working
  directory**, from `qa/config.local.json`, mode `0600`, with `debug_file`
  pointing into the run directory and `omit_io` from `--omit-io`.

> [!CAUTION]
> **The app runs every session in a git worktree it creates** — on this machine
> under `~/Developer/dash0/copilot-worktrees/<repo>/<name>` — so the session's working
> directory is not the project you opened. An untracked config never reaches that
> worktree, and the session silently falls back to the user's own
> `~/.copilot/dash0-agent-plugin.local.md`: their target, their dataset and their
> `omit_io`. So `prepare` takes the **session's** directory and runs after the app
> has created it and before the first prompt. The binary reads the config on every
> call, so nothing earlier is needed. `collect` fails when the run's debug log is
> empty, which is how a session that read the wrong config shows up.

This is the opposite of the `copilot` CLI's rule, and deliberately: there the
driver provisions a home and a project config would retarget it, while here the
project config is the only lever QA has that does not touch the user's own
configuration.

**Auth.** The app's own GitHub login. Nothing to configure, and nothing QA can
check before a session.

**What stays on the machine after a run.** The binary in the cache, which the
user's own sessions then use. The bootstrap runs any executable file of the
right name without checking it, so that binary stays in use until it is deleted;
the bootstrap then downloads the release, which for the app means 0.1.29 or
later. Before that release, deleting it leaves the app extension silent. The
config in the session's worktree, which holds the QA token: delete the worktree
from the app when the run is collected. The app's model picker: it offers the
last model a session used to the next one, so after a fake-model run, pick a real
model again.

**The fake model makes the model a property of the run.** The app accepts a
custom, OpenAI-compatible model provider, and `qa/tools/qa-fake-model.py` is one,
on `127.0.0.1`. A session that selects its model, `qa-fake`, sends its model calls
there and nowhere else. The rest of the machine and the network are unaffected,
which is the point: a failure scenario must never cut the connection the driver
itself runs on. Set it up once, by hand, in the app's model settings: an
OpenAI-compatible provider using chat completions, base URL
`http://127.0.0.1:8765/v1`, no API key, model `qa-fake`. Measured 2026-10-06: the
app streams (`stream: true`) and sends its 80 tools on every call, and the
session's `assistant.message` carries `model: "qa-fake"`.

**A fake-model target gets its model from a `create_session` kickoff, and its
first turn its config from a swap.** The app keeps each session's model in its
own database and ignores `.github/copilot/settings.local.json` (measured
2026-10-06 on `ca-failed-first-r2`: the file was written before the first prompt
and the session ran on the default model). The model can only be set at creation,
by `kickoff: {prompt, model, mode: "interactive"}`, and a kickoff sends its prompt
at once, before `prepare` can write the worktree's config. So the run goes:

1. `qa-app-run.py swap-in <run-id> [--omit-io]` moves the user's
   `~/.copilot/dash0-agent-plugin.local.md` to `….qa-saved` (or leaves
   `….qa-none` when there was none), writes the run's config in its place, and
   prints the `<provider-id>/qa-fake` id read from the app's database. It refuses
   while an earlier swap is still waiting.
2. `create_session` with the kickoff on that model.
3. `prepare <run-id> <worktree>` writes the worktree's own config and puts the
   user's back.

Between 1 and 3 every session on the machine reports to the QA target. Keep that
window to the seconds it takes, and run fake-model specs one at a time.
`qa-app-run.py restore` puts the user's config back by hand, after a run that never
reached `prepare`; `copilot-app-user-config-is-restored` checks it.

The server's modes give a run what the real model will not do on demand: `error`
(a chosen status and message every time), `fail-once` (then healthy), `context`
(a context-length error), `hang` (a stream that never finishes) and `ok` (a fixed
reply with a fixed `prompt_tokens` and `completion_tokens`). Its log,
`fake-model.jsonl` in the run directory, has one line per model call with the
usage it reported. **That log is the one record of tokens outside the plugin**, so
a spec using `ok` mode can assert a token count exactly: a turn's input tokens are
the number of its calls times `--prompt-tokens`.

Authoritative shapes: `copilot-app/extension.mjs` for what is forwarded and when,
`internal/source/copilotapp/copilotapp.go` for how a turn is built,
`copilot-app/README.md` for the app behaviour that shaped the design, and the
SDK's own `session-events.d.ts` inside `/Applications/GitHub Copilot.app` for the
event schema.

## Stimulate

### Claude Code

```sh
qa/tools/qa-session.sh "<prompt>" [run-id]
qa/tools/qa-compare.py qa/runs/<run-id>
qa/tools/qa-attrs.py qa/runs/<run-id>     # attribute surface, not counts
```

Knobs: `QA_MODEL` (`haiku` for probes), `QA_ALLOWED_TOOLS`, `QA_SWAP_BINARY`.
`qa-compare.py --dataset` overrides the dataset from the config for one run.

The independent record is `qa/runs/<id>/record/`:

| Artifact | Holds |
| --- | --- |
| `index.jsonl` | One line per hook invocation: event name, session, cwd, and the digests below, in wall-clock order |
| `events/<ns>-<Event>.json` | The stdin payload, byte for byte |
| `transcripts/<sha256>.jsonl` | The transcript at that invocation, content-addressed so an unchanged file costs one copy |

Nothing in the plugin writes any of it. `qa-compare.py` turns it into an
expectation using the hook-to-span mapping from `internal/pipeline/pipeline.go`:
`PostToolUse` and `PostToolUseFailure` each imply one `execute_tool`, `Stop` and
`StopFailure` one `chat`, `SubagentStop` one `invoke_agent`. Two further
independent figures come from `claude-code-usage-audit.py` over the final
transcript, and from `claude-result.json`.

A hook whose `transcript_path` does not exist yet is recorded as
`transcript_absent`, not as an error. Claude Code names the transcript before it
writes it, so `SessionStart`, `InstructionsLoaded`, and `UserPromptSubmit`
legitimately point at nothing, and `internal/transcript` sees the same absence.

> [!WARNING]
> The recorder and the plugin run as separate processes for the same event, so
> their transcript reads are not guaranteed to be the same bytes. A snapshot is
> the transcript within milliseconds of the plugin's own read, not provably the
> identical read. For a token count that has to be exact, use the final
> transcript, which both saw completely.

### Codex

```sh
qa/tools/qa-session-codex.sh "<prompt>" [run-id]
qa/tools/qa-compare.py qa/runs/<run-id>    # reads runtime from manifest.json
qa/tools/qa-attrs.py qa/runs/<run-id>      # runtime-agnostic; see the note below
qa/tools/qa-rollout.py qa/runs/<run-id>/rollout.jsonl   # the usage channel alone
```

The recorder is the same binary and needs no Codex-specific handling. Codex
reuses Claude Code's event names and payload field names — `hook_event_name`,
`session_id`, `cwd`, `transcript_path`, `agent_transcript_path` — so
`record/index.jsonl` and `record/events/` have the same shape, and
`record/transcripts/` holds Codex rollouts instead of Claude transcripts. The
hook-to-span mapping is shared too, so `qa-compare.py` computes the expectation
the same way.

Four artifacts are specific to this runtime:

| Artifact | Holds | Read it as |
| --- | --- | --- |
| `rollout.jsonl` | the final rollout, which no per-hook snapshot is | an independent record |
| `codex-events.jsonl` | Codex's own `--json` event stream | the harness's own figures |
| `plugin-debug.log` | every span the plugin emitted, as it emitted it | the product's output |
| `install.log` | what `install-codex.sh` did | provenance for the run |

Codex has no `--session-id` flag, so the session id cannot be pinned in advance.
The driver takes it from the recording, because the id the plugin was handed is
the id `gen_ai.conversation.id` carries. A run whose recording is empty therefore
has no session id at all, and the driver stops there rather than writing a
manifest nothing can verify.

> [!WARNING]
> A rollout can be `.zst`. Neither the plugin nor `qa-rollout.py` reads zstd, so
> usage is *unavailable* from such a run rather than zero; the plugin marks the
> span `dash0.codex.rollout.compressed` so the gap is visible in telemetry.
> Codex 0.149.1 writes plain `.jsonl`, so this has not been seen in the field.

`qa-attrs.py` needs no runtime switch. It reads `session_id`, `started_at` and
`ended_at` from the manifest and asks Dash0, all of which a Codex manifest
carries, and the attribute contract in `DEVELOPMENT.md` is one document covering
every runtime. The Codex-only keys are in it: `dash0.gen_ai.billing_mode`,
`plan_type`, the `rate_limit.*` family, the `credits.*` family, and
`dash0.codex.rollout.compressed`. Two of those families are assembled from a
prefix at runtime rather than written as literals, so `plugin_writes` will not
match them and they land in the informational "added at ingest" list. That is the
tool's documented floor, not a Codex problem — but on a `codex` run it is louder,
so read that list before quoting it. **None of this has been run against a Codex
session**, only read; the first `codex` probe is what confirms it.

### GitHub Copilot CLI

```sh
qa/tools/qa-session-copilot.sh "<prompt>" [run-id]
qa/tools/qa-compare.py qa/runs/<run-id>    # reads runtime from manifest.json
qa/tools/qa-attrs.py qa/runs/<run-id>      # runtime-agnostic
qa/tools/qa-otel.py qa/runs/<run-id>       # the native-OTel channel alone
```

The recorder is the same binary, with two small concessions to Copilot made in
`qa/recorder/main.go`. Copilot's camelCase payloads carry **no event-name field**
— the host passes it as an argv, exactly as the plugin's own bootstrap receives
it — and they name the session `sessionId` rather than `session_id`. The recorder
takes the argv when the payload is silent and reads either spelling, so
`record/index.jsonl` keeps one shape across all three runtimes and every consumer
can still filter on `session_id`. A Copilot payload's `transcriptPath` points at
Copilot's own `events.jsonl` rather than a Claude transcript; the plugin drops it
and the recorder snapshots it anyway, which costs one content-addressed copy and
gives the run the same per-hook "what the session looked like then" record.

Five artifacts are specific to this runtime:

| Artifact | Holds | Read it as |
| --- | --- | --- |
| `otel.jsonl` | Copilot's native-OTel file for the run | the second channel **and** the plugin's input |
| `otel-<n>.jsonl` | any further file the session produced | same, when a launch rotated the file |
| `copilot-events.jsonl` | Copilot's own `--output-format json` stream | the harness's own figures |
| `plugin-debug.log` | every span the plugin emitted, as it emitted it | the product's output |
| `install.log` | what the marketplace install did | provenance for the run |

Copilot **does** accept `--session-id` for a new session, so the driver pins one
rather than discovering it. Three records of that id then exist — the pinned
value, the recorder's, and Copilot's own `result` event — and the driver warns
when they disagree while `qa-compare.py` treats a disagreement as a finding.

Two shapes in the recording are normal on this runtime and read as failures if
you do not expect them:

- **`call_<toolCallId>` sessions.** A sub-agent fires its own hook lifecycle
  under a synthetic session id that carries nothing linking back to the parent
  conversation. The plugin drops those wholesale rather than mint a token-less
  conversation per sub-agent. `qa-compare.py` counts them separately and says so;
  they are not a reused run id.
- **A tool table where Dash0 has more than `postToolUse` fired.** Sub-agent tool
  calls fire no hook at all. They reach Dash0 through the OTel file, under the
  sub-agent's own `invoke_agent` span, which sits under the `task` span that
  spawned it.

`qa-attrs.py` needs no runtime switch here either, and after the first probe
there is no Copilot-only key left to know about: a sub-agent's identity rides on
the standard `gen_ai.agent.name` and `gen_ai.agent.id` of its own `invoke_agent`
span, exactly as on the other two runtimes.

The probe found a second such key, `github.copilot.cost`, and that one was
resolved the other way: the export was removed rather than documented. It is
Copilot's own accounting in **AI credits**, and it would have sat one attribute
away from `dash0.gen_ai.usage.cost`, which Dash0 derives from tokens at ingest
and reports in money. The credits figure is still in the native-OTel file, and
`qa-otel.py` and `qa-compare.py` both print it as a channel-two figure — so
seeing "cost 2.0 AI credits" in a report is correct, and seeing
`github.copilot.cost` on a *span* is a regression.

### Cursor

```sh
qa/tools/qa-session-cursor.sh "<prompt>" [run-id]
qa/tools/qa-compare.py qa/runs/<run-id>          # reads runtime from manifest.json
qa/tools/qa-attrs.py qa/runs/<run-id>            # runtime-agnostic
qa/tools/qa-transcript-cursor.py qa/runs/<run-id>   # the transcript channel alone
```

The recorder is the same binary and needs no Cursor-specific handling at all.
Cursor uses Claude Code's payload field names — `hook_event_name`, `session_id`,
`cwd`, `transcript_path` — so `record/index.jsonl` and `record/events/` have the
same shape, and `record/transcripts/` holds Cursor agent transcripts. The
hook-to-span mapping is Cursor's own lowerCamel spelling of the shared one:

| recorded event | normalized to | implies |
| --- | --- | --- |
| `afterAgentResponse` | `Stop` | one `chat` |
| `postToolUse` | `PostToolUse` | one `execute_tool` |
| `postToolUseFailure` | `PostToolUseFailure` | one `execute_tool`, ERROR |
| `subagentStop` | `SubagentStop` | one `invoke_agent` |

`sessionStart`, `sessionEnd` and `preToolUse` imply no span, and
`internal/source/cursor` drops `subagentStart` and the specialized
`before*`/`after*` helpers outright.

**The driver is a pty driver, and that is the whole reason this runtime works.**
`qa/tools/qa-cursor-drive.py` runs `cursor-agent --force --trust` under
`pty.fork()`, types each prompt, and ends with Ctrl-D. Four measurements are baked
into it, each of which cost a run:

- `--trust` is required, or the first paint is a trust dialog and nothing happens.
- The prompt text and its newline are two writes with a pause between them. One
  write is treated as a paste and left in the composer.
- **Turn completion is read from the recorder's index**, not from the screen. The
  TUI repaints constantly and every screen-scraping form of this was flaky; one
  `afterAgentResponse` row per completed turn is exact, and it cannot claim a turn
  finished before the evidence for it exists.
- **Ctrl-D is the only exit that fires `sessionEnd`.** `/quit` and two Ctrl-Cs
  both leave the process running until it is killed, and a killed session delivers
  no `sessionEnd`, so the pipeline never closes it.

**A failed drive is evidence, and it is never a result.** The driver exits `2`
when no `sessionStart` arrived, and `1` when a turn produced no
`afterAgentResponse` or the session ended without `sessionEnd`. The run directory
is written either way — `tty.log` and `record/` are how such a run gets diagnosed
— and then `qa-session-cursor.sh` exits with that code, because the session is
not the stimulus the spec asked for. `qa-compare.py` repeats it as a finding, and
also compares Dash0's `chat` count against the manifest's requested `turns`. That
last comparison is the only one that catches a partial run: a two-turn session
that died after the first turn has one chat span, one `afterAgentResponse` and one
prompt in the transcript, so all three columns agree with each other.

Four artifacts are specific to this runtime:

| Artifact | Holds | Read it as |
| --- | --- | --- |
| `transcript.jsonl` | Cursor's own agent transcript for the session | an independent record of turns; **not** of tools or tokens |
| `tty.log` | the terminal, with escape sequences stripped | what a person would have seen |
| `plugin-debug.log` | every span the plugin emitted, as it emitted it | the product's output |
| `plugin-data/` | the run's own binary cache and session state | provenance, and proof the shared cache was untouched |

Cursor has no `--session-id` flag, so the session id is discovered from the
recording. **A delegating run records more than one id, and that is normal.** The
main session is the one that fired `sessionStart`; a Cursor sub-agent runs under
its own freshly minted UUID, fires only `preToolUse` and `postToolUse`, and
carries no field linking it to the parent. The driver lists those in the manifest
as `subagent_sessions` and `qa-compare.py` reads that list, because Cursor's
sub-agent id — unlike Copilot's `call_` prefix — is indistinguishable from a real
session and every delegating run otherwise reported "the run id was reused".

Discovery reads only the rows this run appended. `record/index.jsonl` is never
deleted — a spec may have asked for that evidence — so the driver takes the row
count just before it launches `cursor-agent` and passes it as `--index-baseline`.
Everything downstream is scoped past it: the driver waits for *this* run's
`sessionStart` and counts *this* run's `afterAgentResponse`, and the manifest's
`hooks_recorded` is this run's figure. Without it, a rerun under a fixed run id —
which every setup check and every spec here uses — would satisfy the driver from
leftover rows, type into a terminal that is not up, and exit 0 on a session it
never drove.

`qa-attrs.py` needs no runtime switch here either. The first run found five raw
payload fields reaching every span — `conversation_id`, `generation_id`,
`cursor_version`, `workspace_roots`, and `failure_type` on the failure path only —
all now denied in `attrSkipKeys`. There is no Cursor-only documented key: an MCP
call's server rides on the standard `dash0.gen_ai.tool.mcp_server`, with the
literal placeholder `cursor` as its value.

### OpenCode

```sh
qa/tools/qa-session-opencode-v2.sh "<prompt>" [run-id]
qa/tools/qa-compare.py qa/runs/<run-id>    # hands off to qa-compare-opencode-v2.py
qa/tools/qa-attrs.py qa/runs/<run-id>
```

| Artifact | Holds | Read it as |
| --- | --- | --- |
| `session-export.json` | `opencode session export`: every message, tool part and per-step token count | the independent record |
| `opencode-events.jsonl` | OpenCode's own `run --format json` stream | the harness's own figures |
| `plugin-debug.log` | every span the plugin emitted, as it emitted it | the product's output |
| `serve.log` | the private server's log, password line removed | where a plugin load error shows up |

`qa-compare-opencode-v2.py` computes the expectation from the export. A turn starts
at each `user` message. Each turn implies one `chat` span; each `tool` part in its
assistant messages implies one `execute_tool`; its input tokens are the sum of
`input + cache.read + cache.write` over its steps and its output tokens the sum of
`output + reasoning`. Turns are matched as a multiset of token pairs, because the
query returns no start times. Tool calls are matched by call ID; an MCP call is
`<server>_<tool>` in the export and `<tool>` plus `dash0.gen_ai.tool.mcp_server` on
the span. It also fails a `chat` span in Dash0 with no `gen_ai.input.messages` or
`gen_ai.output.messages`: the conversation view separates turns on those, and
their absence once merged every tool of a session into one block. Whether they
were redacted is judged on `plugin-debug.log`, because Dash0 masks them at
ingest: under `omit_io` every sent chat span's messages must be exactly the
redacted structure. The debug log's span counts are held to the export too.

Sub-agents are child sessions with their own exports
(`session-export-<id>.json`). Each child turn implies one `invoke_agent` span, and
its tool parts count towards `execute_tool`; their spans carry the parent's
conversation id, so they come back from the same query.

A run whose `opencode run` or export failed, or whose export has a different
number of turns than the driver ran, exits 2: it measured nothing.

### GitHub Copilot app

The runner's procedure is in [specs/copilot-app/README.md](specs/copilot-app/README.md):
optionally start the fake model, `create_session` (worktree), `get_session` for
the worktree, `qa-app-run.py prepare` in it, `send_session_message`, wait for
idle and settling, then `qa-app-run.py collect --session-id` and `qa-attrs.py`.
A fake-model run instead starts with `swap-in` and a kickoff, as under
`### GitHub Copilot app` in Configure. Always pass `--session-id`: targets share
this repository's git directory, so without it `collect` can pick another one.

`collect` copies the session's `events.jsonl`, writes `manifest.json`, and saves
Dash0's spans as `dash0-spans.json`. There is no `qa-compare.py` support: the app
has no hook recording to derive an expectation from, so each spec computes its
expectation from `events.jsonl` and, for a fake-model run, `fake-model.jsonl`.

What each session tool was measured to do, 2026-10-06:

| Tool | Does | Measured |
| --- | --- | --- |
| `create_session` with `workspace_type: "worktree"` | creates the target and its worktree at once, before any message | `get_session` returns the worktree path; `prepare` ran in it before the first prompt on every run |
| `send_session_message`, `delivery_mode: "immediate"` | into a busy session: joins the running turn | arrives as `user.message` with `delivery: "steering"` |
| `send_session_message`, `delivery_mode: "enqueue"` | into a busy session: waits for its own run | arrives with `delivery: "queued"` |
| none | stop a turn, quit or restart the app, set a session's model | `set_session_model` exists only as the app's internal UI call |

**A session made by hand cannot be prepared.** The app gives it a worktree only
at its first message, and a new worktree holds only committed files, so the
untracked config never reaches it in time and the session uses the person's own
configuration. Always let the runner create the target.

**The model of a fake-model run comes from the kickoff.** See
`### GitHub Copilot app` under Configure. A spec using it checks
`fake-model.jsonl` for a call before asserting anything, because a kickoff that
did not take leaves the session on a real model.

Four artifacts are specific to this runtime:

| Artifact | Holds | Read it as |
| --- | --- | --- |
| `events.jsonl` | the app's persisted session log | the independent record of structure, never of tokens |
| `plugin-debug.log` | every span the plugin emitted, as it emitted it | the product's output, and the only place a token count or a span's input can be read |
| `dash0-spans.json` | what Dash0 holds for the session | channel one |
| `session-cwd` | the worktree `prepare` configured | provenance, and how `collect` finds the session |

`events.jsonl` persists more than the live stream needs and less than it has.
Measured 2026-10-06: `abort` (with `reason`) and `session.error` (with
`errorType` and `statusCode`) are written to it, so a failed or stopped turn has
an independent record. `session.idle` and `assistant.usage` are not, so neither
the turn boundary the extension uses nor any token count can be read from it.
`hook.start` and `hook.end` entries are the app logging every hook it runs; the
extension's own `onSessionEnd` is one of them, and the rest are not the
plugin's.

## Observe

1. **Dash0** — `dash0 spans query` with the endpoint, token, and dataset from
   `qa/config.local.json`, filtered to `gen_ai.conversation.id`. This is the product's output
   as a consumer sees it, at full precision. `--precision disabled` is mandatory:
   adaptive sampling drops spans, and a dropped span reads as a span the plugin
   never sent. JSON output is capped at 100 records, so `qa-compare.py` warns when
   a result hits its limit rather than reporting a floor as a total.
2. **The harness's own figures** — for `claude`, `claude-result.json`: good at
   cost, which no span carries, and bad at sub-agents, because it reports the
   main session's usage only, so a session with a sub-agent shows numbers far
   below both Dash0 and the transcript. That gap is expected and is not a
   finding. For `codex`, `codex-events.jsonl`: no cost at all, and its event
   shape is Codex's to change, so `qa-compare.py` looks for usage and reports it
   as absent when it finds none, never as zero. For `copilot`,
   `copilot-events.jsonl`: per-message **output** tokens, an AI-credit figure and
   the session result, and no input tokens anywhere — those cells read `-`, and a
   zero there would read as a real disagreement with Dash0.

   For `cursor`, there is no such channel at all: the interactive TUI has no
   machine-readable output, and print mode — which has one — fires no
   `afterAgentResponse` and so produces no turn to report figures about. Every
   cell in that column reads `-`.

**Three runtimes have one channel `claude` cannot have.**
`plugin-debug.log` is every span the plugin emitted, logged before the wire. It
is the product's own output, not an independent record, so it never supplies an
expectation. What it does is split one failure in two: a span in the log but not
in Dash0 was built and lost in transport or ingest, and a span in neither was
never built. On `claude` those two are indistinguishable from outside.

**The `copilot` runtime's second channel is weaker than it looks, and this is the
one thing to hold on to when reading its report.** `otel.jsonl` is Copilot's own
record, but it is also the plugin's input: tokens, model and every tool span are
read out of it. Its cost figure is not — that stays in the file. So agreement between the `dash0` and `otel` columns
proves the plugin copied its input faithfully, and says nothing about whether
Copilot measured the session correctly. The hook recording remains fully
independent on this runtime, and it can only speak for the session lifecycle —
one `chat` span per `agentStop`. Do not quote a Copilot token comparison as
though it had the standing of the Claude transcript.

`qa-otel.py` prints one further figure that no other channel has: Copilot's own
per-turn roll-up on the top-level `invoke_agent` span, next to the sum of that
turn's `chat` spans. On a plain turn the two agree. **On a delegating turn they
do not, and that is expected** — the roll-up excludes the sub-agent's own chat
spans, while the plugin's flat attribution includes them. `qa-compare.py` says so
where it prints the gap; it is Copilot's arithmetic, not the plugin's.

**Channel one also checks parenting.** `qa-compare.py` verifies that every span's
`parentSpanId` belongs to a span of the same session. Nothing else in the harness
could see a broken trace: a span parented onto an id nobody emitted still counts,
still carries every documented attribute, and still reconciles. Two Codex defects
shipped that way and were found by eye. The check is skipped on a truncated
result, where a missing span would make its children look orphaned. It proves
only that a parent *exists*, not that it is the right one.

Both numeric channels compare *numbers*. Neither can see an attribute nobody
expected: a surplus key changes no span count, so `qa-compare.py` exits `0`
whether or not it is there. `qa/tools/qa-attrs.py` reads the same Dash0 spans
against the attribute tables in `DEVELOPMENT.md`, which is a hand-maintained
contract the pipeline never reads. It is a second question asked of channel one,
not a third channel. Note that it reads what Dash0 *stored*: ingest adds
attributes the plugin never sent, and the tool separates those by grepping the
plugin source, which is deductive and used only to excuse a key, never to
accuse one.

Both tools separate a verdict from a non-reading, and the exit code is how they
say which:

| Exit | `qa-compare.py` | `qa-attrs.py` |
| --- | --- | --- |
| `0` | Every count reconciles | Every observed key is in the contract |
| `1` | A count disagrees | A key is outside the contract |
| `2` | The check could not run: no config, no record, a failed query, or a truncated result | Same, plus a moved `DEVELOPMENT.md` heading |

Never read `2` as either verdict. It means the run was not measured, so the
answer is re-run, not pass and not fail.

The recording is not a third observation channel. It is the input, and treating
it as an observation is the one mistake that would make a run circular.

Known divergences to check before reporting anything:

- **A model in `claude-result.json` but not in Dash0** is the auxiliary-model gap
  in `claude/README.md`: Claude Code's own title-generation call has no hook and
  no assistant transcript entry, so no span exists for it.
- **`gen_ai.request.model` is shorter than the model in the span name.** Release
  0.1.24 emits `chat claude-haiku-4-5-20251001` as the span name and
  `claude-haiku-4-5` as the attribute, on the same span. Compare model *sets*
  loosely until this is resolved; `qa-compare.py` prints both and does not treat
  the difference as a delta.
- **`codex`: the rollout's turn boundary changed name, and `qa-rollout.py` still
  counts the old one.** `internal/source/codex/rollout.go` scoped usage to a turn
  by resetting at an `event_msg` of type `user_message`. codex-cli 0.149.1 writes
  none — `task_started`, `item_completed` and `task_complete` instead — so a
  resumed session never reset and every turn after the first reported the whole
  session. Measured 2026-08-25 on a two-turn resume: turn 2's `chat` span carried
  58594 input tokens for a turn of 29445, having counted turn 1's 29149 twice.
  Fixed the same day by resetting on either name; the re-run reports 29173 and
  29477, each turn its own.

  `qa-rollout.py` deliberately still counts only `user_message`, because it is
  the independent reader and must not be taught the product's rule. So it prints
  `turn boundaries: 0` on a 0.149.1 rollout, and its `turn` figure equals its
  `file` figure. On a single-turn probe that is the same number and the
  comparison is sound. **For a multi-turn `codex` run, `qa-rollout.py`'s `turn`
  column is not a per-turn expectation** — compute the boundaries from
  `task_started` by hand, as the spec for this must.

- **`copilot`: a non-zero shell exit is not a failed tool span.** Measured
  2026-08-28 on `qa/runs/probe-tool-failure`: `exit 3` produced a `postToolUse`
  payload with `"resultType": "success"` and a native `execute_tool` span with no
  error status, so the Dash0 span carries none either. The plugin is faithful
  here; Copilot simply treats a command that ran as a tool that worked. A spec
  about `exception.message` on this runtime needs a tool that fails at the tool
  level, not a command that fails at the shell level.

- **`cursor`: the transcript's `turn_ended` marker is not a turn count.** Measured
  2026-09-01 on `qa/runs/setup-probe-cursor-turns`: a two-turn session wrote six
  message entries and exactly **one** `turn_ended`. It ends the agent loop, not a
  turn. Counting it reported that healthy run as `chat: Dash0 has 2, the
  transcript implies 1`. `qa-transcript-cursor.py` counts the `<user_query>`
  entries instead and reports the markers separately as `loop_ends`.

- **`cursor`: the transcript's tool count is a superset in another vocabulary.**
  Measured 2026-09-01 on `qa/runs/probe-cursor-mcp`: 15 `tool_use` blocks against
  11 `postToolUse` hooks and 11 spans, with every one of the four accounted for.
  Cursor names `Glob` and `Grep` separately in the transcript and reports both as
  `Grep` to a hook, and it records internal plumbing that fires no hook at all —
  `GetDynamicTools` and `CallDynamicTool` carried the MCP call, which reached the
  hooks once as `MCP:echo_text`. `qa-compare.py` prints that table and never
  compares it. **Do not "fix" the gap by filtering the internal names**; that
  teaches the harness the product's rule.

- **`cursor`: a delegating run records a second session and produces no span for
  it.** Measured 2026-09-01 on `qa/runs/probe-cursor-subagent`. This one is a real
  product gap rather than a reading error, and `qa-compare.py` reports it as a
  finding: the sub-agent's tool calls reach a pipeline with no trace context and
  are dropped silently, `subagentStop` never fires, and the `Task` call gets no
  `postToolUse`. The parent's turn is complete and reconciles perfectly, so
  nothing count-based catches it. See
  [findings/cursor-subagent-work-produces-no-span.md](findings/cursor-subagent-work-produces-no-span.md).

- **`cursor`: a shell command that exits non-zero IS a failed tool**, unlike on
  Copilot. Measured 2026-09-01 on `qa/runs/probe-cursor-tool-failure`: `exit 3`
  fired `postToolUseFailure` with `error_message` set, and the span carried status
  code 2 and `exception.message`. So the failure path is reachable here with a
  one-line prompt, and this is the runtime that covers it. Do not carry the
  Copilot learning across.

- **`copilot`: only the tool span carries the skill name.** Measured 2026-08-28
  on `qa/runs/probe-skill`: the `execute_tool skill` span carries
  `dash0.gen_ai.tool.skill.name` and `.source = model`, and the turn's chat span
  carries neither. That matches `DEVELOPMENT.md`, which scopes the chat-span
  route to Claude and Codex — there is no Copilot equivalent of a slash command
  that starts a turn — but a spec carried over from either of those runtimes will
  look for it in the wrong place.

- **`copilot-app`: Dash0 returns message content as `<REDACTED>`.** The API
  keeps the shape of `gen_ai.input.messages` and `gen_ai.output.messages` and
  replaces every part's `content`, whatever the plugin sent, so a query proves the
  key and its roles exist and nothing about the text.
  An `omit_io` spec, or one about a steered turn's input, reads content from
  `plugin-debug.log` and uses Dash0 only for presence and absence of keys.

- **`copilot-app`: a turn with no model round is named `chat ` with no model.**
  Measured 2026-10-06 on `qa/runs/setup-probe-copilot-app`: a turn whose events
  carry no `assistant.usage` produces a span named `chat ` and no
  `gen_ai.request.model`. A turn stopped or failed before the first model reply
  looks like this. It is the product's current shape, not a broken query.

- **`copilot-app`: the first turn of a worktree session has an extra tool.** The
  app adds `rename_branch` on its own. Assert that every tool call in
  `events.jsonl` is in Dash0, never a tool count.

## Settling

Ingest lag only. **Allow 25 seconds, not 8.** Measured 2026-08-28 on
`qa/runs/probe-two-turns-fixed`: 8 seconds after the session ended, Dash0 held
turn 1's two spans and neither of turn 2's, which reads exactly like a plugin
that stopped emitting halfway through; the same query 20 seconds later returned
all four. `qa-compare.py` widens the query window by 60 seconds before the run's
start and 120 seconds after its end, so re-running the comparison is always
enough — the window is not the problem, the wait is. A comparison that reports
too few spans immediately after a session should be re-run before it is believed.

**The Copilot app's runs saw far more: up to about five minutes.** Measured
2026-10-06 on `ca-failed-first-r3`: Dash0 held no span for more than two minutes,
and the debug log had sent it at once. For a copilot-app run, read the debug log
first. When Dash0 is short of it, re-query for up to five minutes before calling
a span missing.

**One thing a Copilot run changes outside its own directory.** On `sessionStart`
the plugin sweeps two places under its data directory: native-OTel files left by
unclean exits, and the session directories of runs that were killed — a session
that ends deletes its own, one that is killed delivers no `sessionEnd`, so
nothing else would. A QA run therefore finds fewer leftovers than it created if
it kills a session and starts another; that is the sweep, not a lost record. The
sub-agent markers under `started/` are never swept, deliberately: losing one ends
a session's telemetry in silence, and they are empty files.

There is no settling inside a session. Every hook exports synchronously before
its process exits. That holds for all three runtimes: `codex exec` and
`copilot -p` are both synchronous and the plugin's hooks POST before their
process exits, so the debug log is complete the moment the command returns, and
only Dash0 lags.

## Checks

Last full pass 2026-08-25 for `claude` and `codex`, against plugin 0.1.25,
`claude` 2.1.238 and codex-cli 0.149.1. The `copilot` checks were added and first
run 2026-08-28 against plugin 0.1.25 and Copilot CLI 1.0.80. The `cursor` checks
were added and first run 2026-09-01 against the working tree at 0.1.26 and
cursor-agent 2026.08.31-4057e58.

All three new-runtime passes behaved the same way: every check ran green except
`qa-attrs.py` on the new runtime's probe, which found real defects each time. On
`copilot` there were three, all fixed the same day and all re-run clean:
`stopReason` copied raw onto every chat span; `github.copilot.cost` exported at
all, now removed; and `dash0.gen_ai.tool.task.name`, a custom key invented to
carry a sub-agent's identity, which is now the standard `gen_ai.agent.*` pair on
a re-emitted `invoke_agent` span. A fourth came from the two-turn probe
rather than from a check; it is described in
`copilot-resumed-turn-is-scoped-to-itself`.

On `cursor` there were **five**, the worst of any runtime, and all of the same
kind: `eventAttributes` copies every payload field nobody denied, and Cursor puts
four of its own on every payload. `conversation_id`, `generation_id`,
`cursor_version` and `workspace_roots` reached every `chat` and `execute_tool`
span; `workspace_roots` is the one that mattered, since it is a JSON array of
absolute paths on a raw key `omit_io` does not cover. `failure_type` was the
fifth and only the failure probe could reach it. All five are denied now and both
probes re-run with `qa-attrs.py` exiting `0`, at 37 observed keys instead of 41.

The `cursor` pass also turned up two harness defects and one product gap that no
check would have caught. The harness ones are fixed: the transcript reader counted
`turn_ended` markers as turns, and `qa-compare.py` reported a sub-agent's session
as a reused run id. The product gap is open —
[findings/cursor-subagent-work-produces-no-span.md](findings/cursor-subagent-work-produces-no-span.md).

The `opencode` checks were added and first run 2026-10-05 against the working
tree at 0.1.28 and OpenCode 2.0.15. Every one ran green, including `qa-attrs.py`
on the first probe, at 38 observed keys.

Checks with no prefix apply to every runtime. A `codex-`, `copilot-`, `cursor-`,
`opencode-`, `amp-` or `pi-` prefix means the check belongs to that runtime alone; skip it when a run targets
another one, and skip the `claude`-only ones the same way. The runtime-specific
blocking checks are `probe-session-agrees-with-what-it-was-fed` for `claude`,
`codex-probe-session-agrees-with-what-it-was-fed` for `codex`,
`copilot-probe-session-agrees-with-what-it-was-fed` for `copilot`,
`cursor-probe-session-agrees-with-what-it-was-fed` for `cursor`,
`opencode-probe-session-agrees-with-what-it-was-fed` for `opencode`, and
`copilot-app-bootstrap-exports-to-the-target` for `copilot-app`. `amp` has no
equivalent yet; see the `amp-` checks at the end.

One shared check does not transfer to `amp` as written. `toolchain-present`
names `claude`, which an `amp` run does not need, so the `amp` arm carries its
own `amp-toolchain-present` and skips that one.

A `copilot-app` run needs only six of the shared checks: `qa-runs-is-untracked`,
`config-is-complete`, `config-is-untracked`, `token-reads-the-dataset`,
`ingest-token-reaches-the-ingress` and `run-dir-carries-no-real-credential`. The
rest are about Claude Code's managed install, which the app never reads. Its own
checks were added and first run 2026-10-06 against the working tree at 0.1.28 and
the GitHub Copilot app installed that day.

### toolchain-present

- **proves.** The run needs `go`, `python3`, `claude`, `dash0`, and `uuidgen`, and
  a missing one surfaces halfway through a paid session rather than before it.
- **after.** none
- **blocking.** true
- **pass.** No output.
- **fail.** `MISSING: <tool>`. `claude` comes from
  `npm install -g @anthropic-ai/claude-code`, `dash0` from `brew install dash0`.
- **verified.** 2026-08-21, signals: pass+fail

```sh
for t in go python3 claude dash0 uuidgen; do command -v "$t" >/dev/null || echo "MISSING: $t"; done
```

### qa-runs-is-untracked

- **proves.** A run directory holds prompts, responses, full transcripts, and
  every hook payload. Committing one puts session content in git history
  permanently.
- **after.** none
- **blocking.** true
- **pass.** `ignored`, and every tool path prints `tracked`.
- **fail.** `NOT ignored` for `qa/runs` means the `qa/runs/` line is gone from
  `.gitignore`; restore it before running anything. `IGNORED` for a tool path is
  the opposite problem: `.gitignore` has a bare `bin/` rule that matches any
  directory named `bin` at any depth, which is why these live in `qa/tools/` and
  must not move to `qa/bin/`.
- **verified.** 2026-08-25, signals: pass+fail. The three Codex tool paths were
  added that day and the pass half re-ran. The fail half was provoked on
  2026-08-21 against the original three, and it is the same `.gitignore` rule.

```sh
# The trailing slash matters. The .gitignore rule is `qa/runs/`, which only
# matches a directory, and `git check-ignore qa/runs` returns 1 when the
# directory does not exist yet — a fresh clone or worktree fails this check for
# no reason and the fix looks like an editing job on .gitignore.
git check-ignore -q qa/runs/ && echo ignored || echo "NOT ignored"
for p in qa/tools/qa-session.sh qa/tools/qa-compare.py qa/tools/qa-attrs.py \
         qa/tools/qa-session-codex.sh qa/tools/qa-rollout.py \
         qa/tools/qa-codex-hooks/main.go \
         qa/tools/qa-session-copilot.sh qa/tools/qa-otel.py \
         qa/tools/qa-session-cursor.sh qa/tools/qa-cursor-drive.py \
         qa/tools/qa-transcript-cursor.py \
         qa/tools/qa-session-opencode-v2.sh qa/tools/qa-compare-opencode-v2.py \
         qa/tools/qa-app-run.py qa/tools/qa-amp-dataset-header.py \
         qa/tools/qa-session-amp.sh qa/tools/qa-amp-compare.py \
         qa/recorder/amp/index.ts \
         qa/tools/qa-session-pi.sh qa/tools/qa-pi-compare.py \
         qa/recorder/pi/index.ts; do
  git check-ignore -q "$p" && echo "IGNORED: $p" || echo "tracked: $p"
done
```

### config-is-complete

- **proves.** The config exists, parses, and has no placeholder left. Every other
  check that touches Dash0 fails confusingly without it, and a leftover
  `auth_REPLACE_ME` fails as a 401 that reads like an expired credential.
- **after.** none
- **blocking.** true
- **pass.** `config ok`.
- **fail.** The message names what is wrong. `does not exist` — copy
  `qa/config.local.json.example` and fill it in with the values the team keeps
  for QA. `missing: <keys>` — add them. `placeholder` — the token was never
  filled in. Only a person can supply these, so stop and ask.
- **verified.** 2026-08-21, signals: pass+fail

```sh
python3 -c "
import json, sys
try:
    c = json.load(open('qa/config.local.json'))
except FileNotFoundError:
    sys.exit('qa/config.local.json does not exist')
except json.JSONDecodeError as e:
    sys.exit(f'qa/config.local.json is not valid JSON: {e}')
missing = [k for k in ('apiUrl','appUrl','ingestUrl','authToken','dataset') if not c.get(k)]
if missing: sys.exit('missing: ' + ', '.join(missing))
if any('REPLACE_ME' in str(v) for v in c.values()): sys.exit('placeholder left in the config')
print('config ok')
"
```

### amp-config-has-dataset

- **proves.** Amp has its separate dataset configured. Other runtimes use
  `dataset` and do not need `ampDataset`.
- **after.** config-is-complete
- **blocking.** true
- **pass.** `amp dataset ok`.
- **fail.** `missing: ampDataset` means add the Amp QA dataset to
  `qa/config.local.json` before running an Amp spec.
- **verified.** 2026-10-20, signals: pass+fail with synthetic configs.

```sh
python3 -c "
import json, sys
c = json.load(open('qa/config.local.json'))
if not c.get('ampDataset'): sys.exit('missing: ampDataset')
print('amp dataset ok')
"
```

### config-is-untracked

- **proves.** The live token is not in git. This runs before anything else reads
  the file, because if it fails the credential is already in history and the fix
  is not a code change.
- **after.** none
- **blocking.** true
- **pass.** `untracked` and `gitignored`.
- **fail.** `TRACKED` means the token is in the repository. Stop immediately, tell
  the user, and do not run anything else — the token has to be rotated, which
  only a person can do. `NOT gitignored` means the `qa/config.local.json` line is
  missing from `.gitignore`; add it before the next commit.
- **verified.** 2026-08-21, signals: pass+fail

```sh
git ls-files --error-unmatch qa/config.local.json >/dev/null 2>&1 && echo TRACKED || echo untracked
git check-ignore -q qa/config.local.json && echo gitignored || echo "NOT gitignored"
```

### qa-reads-the-environment-the-plugin-writes-to

- **proves.** The read side and the write side are the same place. The plugin's
  target comes from the managed install and QA cannot change it, so the config
  has to agree with it rather than the other way round. Disagreement produces a
  perfectly healthy run with zero spans found, which reads as total telemetry
  loss.
- **after.** config-is-complete
- **blocking.** true
- **pass.** `MATCH`.
- **fail.** `MISMATCH` names which half differs. Change `qa/config.local.json` to
  match the install — never the install to match the config, because the install
  is what is under test. `(not configured)` for the plugin side means the local
  install has no OTLP target at all, so no session will export anything; that is
  a `/plugin` configuration problem, not a QA one.
- **verified.** 2026-08-21, signals: pass+fail

```sh
python3 -c "
import json, os
cfg = json.load(open('qa/config.local.json'))
remote = os.path.expanduser('~/.claude/remote-settings.json')
opts = {}
if os.path.exists(remote):
    opts = ((json.load(open(remote)).get('pluginConfigs') or {})
            .get('dash0-agent-plugin@dash0') or {}).get('options') or {}
url, dataset = opts.get('OTLP_URL',''), opts.get('DATASET','') or 'default'
print(f'plugin writes to: {url or \"(not configured)\"} / {dataset}')
print(f'QA reads from   : {cfg[\"ingestUrl\"]} / {cfg[\"dataset\"]}')
same = url == cfg['ingestUrl'], dataset == cfg['dataset']
print('MATCH' if all(same) else
      f'MISMATCH (endpoint {\"ok\" if same[0] else \"differs\"}, dataset {\"ok\" if same[1] else \"differs\"})')
"
```

### token-reads-the-dataset

- **proves.** The configured token actually reads the configured dataset. A wrong
  token and a wrong dataset both fail here, and they fail differently, which is
  what makes this worth running before a paid session.
- **after.** config-is-complete, qa-reads-the-environment-the-plugin-writes-to
- **blocking.** true
- **pass.** A CSV header and at least one row.
- **fail.** `401 The provided auth token is not known` — the token is wrong or
  rotated; ask the team for a fresh one. `403 access to dataset '<name>' is not
  permitted` — either the token has no access or the dataset does not exist, and
  the API cannot tell those apart, so check the spelling against the plugin's
  `DATASET` first. A header with no rows means nobody has run a session in the
  window; widen `--from` before concluding anything.

  This check cannot prove the token is unrestricted, only that it reads this one
  dataset. That is all this project ever needs, since it reads exactly one.
- **verified.** 2026-08-21, signals: pass+fail

```sh
python3 - <<'PY' | sh
import json
c = json.load(open('qa/config.local.json'))
print(f"dash0 spans query --api-url {c['apiUrl']} --auth-token {c['authToken']} "
      f"--dataset {c['dataset']} --precision disabled --from now-3h --limit 5 "
      f"--filter 'service.name is claude' --column timestamp --column 'span name' -o csv")
PY
```

### no-project-config-overrides-the-install

- **proves.** No config file in the session's reach can hand the installed plugin
  a QA auth token. This is the failure that cost the most time to find: the
  export goes to the right endpoint with the wrong credential, Dash0 returns 401,
  and the run reports zero spans as though the plugin were broken.
- **after.** none
- **blocking.** true
- **pass.** `clean` and `driver clean`.
- **fail.** A path from the first command means this repository has a
  project-level config file, and a session run from here would hand its token to
  the installed plugin. Move it to `~/.claude/` — a *user-level* file is the
  right place for a developer's own configuration and is invisible to a QA
  project. `driver WRITES A CONFIG FILE` means the regression is back in
  `qa-session.sh`; remove that write.

  The check deliberately looks at the driver rather than at existing run
  directories. A config file in an old run's project cannot affect a new session,
  because a session only reads `.claude/` relative to its own working directory,
  so scanning `qa/runs/` produces failures that mean nothing.
- **verified.** 2026-08-21, signals: pass+fail

```sh
ls .claude/dash0-agent-plugin.local.md 2>/dev/null || echo clean
# Comment lines are skipped: the driver names the file in a comment explaining
# why it must not write it, and matching that would fail the check forever.
grep -qE '^[[:space:]]*[^#[:space:]].*dash0-agent-plugin\.local\.md' qa/tools/qa-session.sh \
  && echo "driver WRITES A CONFIG FILE" || echo "driver clean"
```

### probe-session-agrees-with-what-it-was-fed

- **proves.** The whole method on a session small enough to reason about: the
  recorder saw every hook, the installed plugin exported, Dash0 stored it, and the
  span counts, tool names, and token counts agree with the hooks and the
  transcript. Each of those has failed silently in a way that looks like a product
  bug from one channel alone.
- **after.** token-reads-the-dataset, no-project-config-overrides-the-install
- **blocking.** true
- **pass.** `All three records agree.` and exit `0`.
- **fail.** Exit `1` prints each difference. Read the `hooks` column first: a span
  Dash0 lacks that the hooks imply is the plugin's or the transport's fault, and a
  span Dash0 has that the hooks do not imply came from somewhere else — check the
  conversation id. Exit `2` means a channel was unavailable, not that a count was
  zero; the message says which. `0 spans` with a healthy recording is usually
  ingest lag, so re-run the comparison before filing anything.
- **verified.** 2026-08-21, signals: pass+fail

```sh
QA_MODEL=haiku qa/tools/qa-session.sh 'Run the bash command: echo qa-probe. Then read the file settings.json in .claude. Then reply with exactly the word done.' setup-probe
sleep 8
qa/tools/qa-compare.py qa/runs/setup-probe
```

### sub-agent-transcript-is-captured

- **proves.** A sub-agent's usage lives only in its own transcript, and its event
  carries `agent_transcript_path`. A recorder that misses it produces fixtures
  that cannot explain an `invoke_agent` span, and the audit script names this as
  the usual reason usage appears in a transcript but not in telemetry.
- **after.** probe-session-agrees-with-what-it-was-fed
- **blocking.** false. Without it, findings about sub-agent spans have no
  independent input record, so they ship as single-channel.
- **pass.** At least one `SubagentStop`, at least one captured
  `agent_transcript_sha256`, and `invoke_agent` agreeing across all three columns.
- **fail.** `SubagentStop` recorded with no `agent_transcript_sha256` means the
  payload field changed name; re-read `internal/source/` and repair the recorder.
  No `SubagentStop` at all means the model did not delegate — reword the prompt
  rather than concluding anything.
- **verified.** 2026-08-21, signals: pass-only. Provoking the failure needs a
  payload without `agent_transcript_path`, which cannot be arranged from outside
  the host.

```sh
QA_MODEL=haiku QA_ALLOWED_TOOLS="Task Agent Bash" qa/tools/qa-session.sh \
  'Use the Task tool (subagent_type general-purpose) to ask a sub-agent to run the bash command: echo qa-sub. When it returns, reply with exactly the word done.' setup-probe-sub
sleep 8
python3 -c "
import json
rows = [json.loads(l) for l in open('qa/runs/setup-probe-sub/record/index.jsonl')]
print('SubagentStop:', sum(1 for r in rows if r['hook_event_name'] == 'SubagentStop'))
print('sub-agent transcripts:', sum(1 for r in rows if r.get('agent_transcript_sha256')))
"
qa/tools/qa-compare.py qa/runs/setup-probe-sub
```

### installed-binary-is-restored

- **proves.** `QA_SWAP_BINARY=1` left the machine as it found it. The swap
  overwrites the binary cache that the developer's own live sessions use, so a run
  that dies without restoring silently changes every later session's telemetry.
- **after.** none
- **blocking.** true
- **pass.** `RESTORED`.
- **fail.** `NOT RESTORED` — copy `qa/runs/<id>/installed-binary.bak` back over
  the cache path yourself. If no backup exists, delete the cached binary and the
  bootstrap re-downloads the release on the next session.
- **verified.** 2026-08-21, signals: pass-only. Provoking the failure means
  killing a run between the swap and the trap, which would leave the machine in
  the state this check exists to prevent.

```sh
BIN="$HOME/.claude/plugins/data/dash0-agent-plugin-dash0/bin/on-event-0.1.24-$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
before=$(shasum -a 256 "$BIN" | cut -d' ' -f1)
QA_SWAP_BINARY=1 QA_MODEL=haiku qa/tools/qa-session.sh 'Reply with exactly the word done.' setup-probe-swap
[ "$before" = "$(shasum -a 256 "$BIN" | cut -d' ' -f1)" ] && echo RESTORED || echo "NOT RESTORED"
```

### run-dir-carries-no-real-credential

- **proves.** A run directory can be attached to a bug report. It holds every hook
  payload and a full transcript, and there are two live tokens on this machine
  that could end up in one: `.env`'s ingest token, and `qa/config.local.json`'s
  `authToken`, which `qa-compare.py` passes on a command line and the `codex`,
  `copilot` and `cursor` drivers hand to a real install.
- **after.** config-is-complete
- **blocking.** true
- **pass.** `control ok` for each token, then `clean` for every scan. The control
  halves matter: a grep that matches nothing anywhere proves nothing about the run
  directories.
- **fail.** Any path printed is a leaked credential. Delete that run directory and
  find out how the value got there before running again. `control missing` means
  the check tested nothing, so fix the check rather than trusting it.
- **verified.** 2026-08-25, signals: pass+fail. Re-run after the first `codex`
  probe with all three secrets configured: `control ok` for both config tokens,
  19 files scanned, `clean`. The fail half was provoked on 2026-08-21 and the
  scan is the same one.

```sh
python3 - <<'PY'
import glob, json, os, sys

secrets = {}
if os.path.exists('.env'):
    for line in open('.env'):
        if line.startswith('DASH0_AUTH_TOKEN='):
            secrets['.env DASH0_AUTH_TOKEN'] = line.split('=', 1)[1].strip()
if os.path.exists('qa/config.local.json'):
    secrets['config authToken'] = json.load(open('qa/config.local.json'))['authToken']

if not secrets:
    sys.exit('control missing: no token found to scan for')

files = [p for p in glob.glob('qa/runs/**/*', recursive=True) if os.path.isfile(p)]
leaked = False
for name, value in secrets.items():
    if not value:
        print(f'control missing: {name} is empty')
        continue
    print(f'control ok: {name}')
    for path in files:
        try:
            with open(path, 'rb') as handle:
                if value.encode() in handle.read():
                    print(f'  LEAK: {value[:6]}... from {name} appears in {path}')
                    leaked = True
        except OSError:
            pass
print('clean' if not leaked else 'LEAKED')
PY
```

### codex-toolchain-present

- **proves.** A `codex` run needs `codex`, `go`, `python3`, and `git` on top of
  what the shared checks cover. A missing one surfaces after the throwaway home
  is built and, with auth in place, after the session has already been paid for.
- **after.** none
- **blocking.** true
- **pass.** No output.
- **fail.** `MISSING: <tool>`. `codex` comes from `brew install codex` or
  `npm install -g @openai/codex`. `git` is needed because the driver creates a
  real repository for the session to work in, which is what `internal/vcs` reads.
- **verified.** 2026-08-25, signals: pass+fail

```sh
for t in codex go python3 git; do command -v "$t" >/dev/null || echo "MISSING: $t"; done
```

### ingest-token-reaches-the-ingress

- **proves.** The token actually reaches the ingress, which the `codex` and
  `copilot` runtimes need and the `claude` runtime does not. It carries no runtime
  prefix for that reason: both provisioning runtimes hand the config's one
  `authToken` to a real install, and a token the ingress rejects 401s while the session itself
  runs perfectly: the report then says zero spans, which reads as total telemetry
  loss rather than as a QA misconfiguration. `token-reads-the-dataset` proves the
  other direction and cannot see this one — the two permissions are separate, and
  a token can genuinely have one without the other. Measured 2026-08-26: an
  ingest-scoped token answers a query with `403 ... *:read permission is
  required`, so the asymmetry is real in both directions.
- **after.** config-is-complete
- **blocking.** true
- **pass.** `401` for the control, then `400` for the configured token: the
  ingress authenticated it and rejected the deliberately malformed body instead.
- **fail.** `401` for the configured token means the ingress does not accept it.
  Ask the team for one that both reads and ingests; only a person can supply it,
  so stop and ask. Anything other than `401` for the control means the probe
  proved nothing — a wrong endpoint, or something in front of it answering — so
  fix the check rather than trusting it.
- **verified.** 2026-08-26, signals: pass+fail, and re-run 2026-08-28 with both
  signals again. The malformed body is what keeps this free of side effects: it
  exercises authentication without ingesting a span into a shared dataset.
  Confirmed end to end as well, by running a Codex session whose provisioned
  install was given this token and reading its 2 spans back.

  Confirmed for `copilot` the same way on 2026-08-28, on `qa/runs/probe-single-token`:
  a provisioned Copilot install was handed the config's `authToken`, its session
  exported, and its 2 spans were read back.

```sh
python3 -c "
import json
c = json.load(open('qa/config.local.json'))
probe = (\"curl -s -o /dev/null -w '%{http_code}\n' -X POST \" + c['ingestUrl'] +
         \"/v1/traces -H 'Content-Type: application/json' --data '{ not json'\"
         \" -H 'Authorization: Bearer \")
print(\"printf '  control (bogus token): '\")
print(probe + \"auth_definitely_not_a_real_token_00000'\")
print(\"printf '  configured authToken : '\")
print(probe + c['authToken'] + \"'\")
" | sh
```

### codex-recorder-is-trusted-and-the-plugin-keeps-its-index

- **proves.** Codex runs a hook only when `config.toml` carries a matching
  `trusted_hash`, and **skips an untrusted one in silence** — no prompt, no log
  line, no non-zero exit. Two ways to get there, both of which this catches: the
  recorder's reproduced hash is wrong, or the recorder's block took a group index
  the plugin's block also claims. Either way the session runs, the report says
  zero recorded hooks, and nothing on the machine says why.

  It costs nothing to run. The throwaway home has no credential, so Codex fails
  at auth after `SessionStart` and `UserPromptSubmit` have already fired — which
  is all this needs. No model call, no tokens, no ingest.
- **after.** codex-toolchain-present
- **blocking.** true
- **pass.** `:session_start:0:0 :session_start:1:0` on the first line, then
  `SessionStart` among the recorded events and `RECORDED` on the last.
- **fail.** `NOTHING RECORDED` means Codex rejected the recorder's trust entry.
  Check the first line before anything else: two indices that are not `0` and `1`
  mean the blocks were written in the wrong order, and `qa-session-codex.sh` must
  register the recorder before it runs `install-codex.sh`. Two correct indices
  with nothing recorded means the hash itself is stale — compare
  `internal/source/codex/trust.go` against the installed `codex --version`, and
  expect `test/e2e`'s no-bypass canary to be failing too.
- **verified.** 2026-08-25, signals: pass+fail. The fail half was provoked by
  corrupting every `trusted_hash` in the generated config, against codex-cli
  0.149.1: nothing was recorded, and Codex reported no error of any kind.

```sh
S=$(mktemp -d); mkdir -p "$S/.codex" "$S/state" "$S/record" "$S/project"
go build -o "$S/recorder" ./qa/recorder && go build -o "$S/qa-codex-hooks" ./qa/tools/qa-codex-hooks
printf '#!/usr/bin/env bash\nexport QA_RECORD_DIR="%s/record"\nexec "%s/recorder"\n' "$S" "$S" >"$S/hook.sh"
chmod +x "$S/hook.sh"
"$S/qa-codex-hooks" --command "$S/hook.sh" --config "$S/.codex/config.toml" >"$S/block.toml"
mv "$S/block.toml" "$S/.codex/config.toml"
V=$(grep '^VERSION=' codex/codex-on-event.sh | cut -d'"' -f2)
O=$(uname -s | tr '[:upper:]' '[:lower:]'); A=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
mkdir -p "$S/state/dash0-agent-plugin/codex/bin"
go build -o "$S/state/dash0-agent-plugin/codex/bin/codex-on-event-$V-$O-$A" ./cmd/codex-on-event
install -m 755 codex/codex-on-event.sh "$S/state/dash0-agent-plugin/codex/codex-on-event.sh"
# No endpoint and no token: the plugin installs and stays inactive, which is what
# keeps this check free. DASH0_TEAM_NAME must be set or the installer blocks on a
# /dev/tty prompt for it.
env HOME="$S" XDG_STATE_HOME="$S/state" DASH0_VERSION="$V" DASH0_TEAM_NAME=dash0-qa \
  DASH0_OTLP_URL= DASH0_AUTH_TOKEN= DASH0_DATASET=default \
  bash install-codex.sh >/dev/null 2>&1
grep -o ':session_start:[01]:0' "$S/.codex/config.toml" | sort | tr '\n' ' '; echo
git -C "$S/project" init -q
timeout 90 env HOME="$S" CODEX_HOME="$S/.codex" XDG_STATE_HOME="$S/state" \
  codex exec --cd "$S/project" --sandbox read-only -c 'approval_policy="never"' \
  'reply done' </dev/null >/dev/null 2>&1
grep -o '"hook_event_name":"[A-Za-z]*"' "$S/record/index.jsonl" 2>/dev/null | sort -u | tr '\n' ' '
[ -s "$S/record/index.jsonl" ] && echo "RECORDED" || echo "NOTHING RECORDED"
rm -rf "$S"
```

### codex-driver-writes-no-project-config

- **proves.** The bootstrap prefers `.codex/dash0-agent-plugin.local.md` in the
  working directory over the global one, so a project-level config in the session's
  workspace would retarget the install the run just provisioned. The run would
  export somewhere else, or nowhere, and read as a plugin that sends nothing.

  It reads the driver rather than an existing run directory on purpose. A config
  file in an old run's project cannot affect a new session, so scanning
  `qa/runs/` produces failures that mean nothing. The driver writing one is the
  only way this can happen.
- **after.** none
- **blocking.** true
- **pass.** `driver clean`.
- **fail.** `driver WRITES A PROJECT CONFIG` means the driver names that file
  under `$PROJECT`; remove the write. The driver does legitimately edit the
  *global* config in the throwaway home, to turn on the debug log, and that line
  names `$SCRATCH` rather than `$PROJECT` — which is exactly the distinction this
  check makes, so do not "fix" it by widening the pattern.
- **verified.** 2026-08-25, signals: pass+fail. The fail half was provoked on a
  copy of the driver with a `$PROJECT`-scoped write appended.

```sh
grep -nE '^[[:space:]]*[^#[:space:]].*dash0-agent-plugin\.local\.md' qa/tools/qa-session-codex.sh |
  grep -q 'PROJECT' && echo "driver WRITES A PROJECT CONFIG" || echo "driver clean"
```

### codex-probe-session-agrees-with-what-it-was-fed

- **proves.** The whole method on a Codex session small enough to reason about:
  the recorder saw every hook, the provisioned install exported, Dash0 stored it,
  and the span counts, tool names, and token counts agree with the hooks and the
  rollout. This runtime needs no equivalent of
  `qa-reads-the-environment-the-plugin-writes-to`, because the driver writes and
  reads the same `ingestUrl` and `dataset` by construction — which means a
  mismatch cannot be the explanation when this fails, and something real is.
- **after.** ingest-token-reaches-the-ingress,
  codex-recorder-is-trusted-and-the-plugin-keeps-its-index, token-reads-the-dataset
- **blocking.** true
- **pass.** `All three records agree.` and exit `0`.
- **fail.** Exit `1` prints each difference; read the `hooks` column first, as in
  the `claude` probe. Exit `2` means a channel was unavailable. Two failures are
  specific to this runtime: `no rollout.jsonl in the run` means the driver found
  no rollout, so the usage channel is missing rather than zero; and a span count
  of zero **with** a non-zero `spans_logged` in the manifest means the plugin
  built the spans and they were lost after it — a transport or ingest problem,
  not a pipeline one. That split is the whole reason the debug log is on.
- **verified.** 2026-08-25, signals: pass-only. The whole path ran green against
  release 0.1.25 and codex-cli 0.149.1: 5 hooks recorded, 1 `chat` and 1
  `execute_tool` in Dash0, and input, output and cache-read token counts equal
  across all three channels to the token. Provoking a failure would mean breaking
  the export on purpose, which this check exists to notice rather than to cause.

  `qa-attrs.py` exited `1` on that first run, on a real finding rather than a
  setup problem: Codex spans carried `turn_id`, a raw undeclared attribute, because
  the attribute copy is a deny list and nothing denied it. Fixed the same day in
  `attrSkipKeys`, and the re-run against the working-tree binary exits `0` with 45
  observed keys instead of 46. Both tools exiting `0` is the pass signal now.
- **shape.** Measured on the probe above: 5 hook invocations, 4 distinct rollout
  snapshots, 2 spans, 2 `token_count` events, and **0 turn boundaries**. Read the
  divergence note in `## Observe` before drawing anything from that last number.

```sh
qa/tools/qa-session-codex.sh \
  'Run the shell command: echo qa-probe. Then reply with exactly the word done.' \
  setup-probe-codex
sleep 8
qa/tools/qa-compare.py qa/runs/setup-probe-codex
qa/tools/qa-attrs.py qa/runs/setup-probe-codex
```

### copilot-toolchain-present

- **proves.** A `copilot` run needs `copilot`, `go`, `python3`, `git` and
  `uuidgen` on top of what the shared checks cover. A missing one surfaces after
  the throwaway home is built and, with auth in place, after the session has
  already been paid for.
- **after.** none
- **blocking.** true
- **pass.** No output, then a version line.
- **fail.** `MISSING: <tool>`. `copilot` comes from
  `npm install -g @github/copilot`. `git` is needed because the driver creates a
  real repository for the session to work in, which is what `internal/vcs` reads;
  `uuidgen` supplies the pinned session id.
- **verified.** 2026-08-28, signals: pass+fail

```sh
for t in copilot go python3 git uuidgen; do command -v "$t" >/dev/null || echo "MISSING: $t"; done
copilot --version | head -1
```

### copilot-auth-is-available

- **proves.** A GitHub token that Copilot accepts is reachable. The throwaway
  home carries no stored login — that is the point of it — so a run without one
  of these fails at auth, after the install and before the model. The failure is
  cheap but it is also silent in the run's own output: the session exits and the
  recording holds a `sessionStart` and nothing else.
- **after.** copilot-toolchain-present
- **blocking.** true
- **pass.** `token available`.
- **fail.** `NO TOKEN` — export `COPILOT_GITHUB_TOKEN` (or `GH_TOKEN`, or
  `GITHUB_TOKEN`), or run `gh auth login`. Only a person can supply a credential,
  so stop and ask.

  This proves a token *exists*, not that GitHub will accept it for Copilot: the
  entitlement is on the account, not the token, and the API cannot be asked for
  free. `copilot-probe-session-agrees-with-what-it-was-fed` is where a rejected
  token shows up.
- **verified.** 2026-08-28, signals: pass+fail. The pass half used a `gh auth
  token` scoped `gist, read:org, repo`, which drove a real session end to end.

```sh
# The braces matter. Without them `a || b && c || d` groups as `(a || b) && c`
# only by accident of left-to-right evaluation, and a shell reading it the other
# way reports NO TOKEN on a machine that has one.
{ [ -n "${COPILOT_GITHUB_TOKEN:-${GH_TOKEN:-${GITHUB_TOKEN:-}}}" ] ||
  [ -n "$(gh auth token 2>/dev/null)" ]; } &&
  echo "token available" || echo "NO TOKEN"
```

### copilot-driver-writes-no-project-config

- **proves.** The bootstrap prefers `.copilot/dash0-agent-plugin.local.md` in the
  working directory over the global one, so a project-level config in the
  session's workspace would retarget the install the run just provisioned. The
  run would export somewhere else, or nowhere, and read as a plugin that sends
  nothing.

  It reads the driver rather than an existing run directory on purpose. A config
  file in an old run's project cannot affect a new session, so scanning
  `qa/runs/` produces failures that mean nothing. The driver writing one is the
  only way this can happen.
- **after.** none
- **blocking.** true
- **pass.** `driver clean`.
- **fail.** `driver WRITES A PROJECT CONFIG` means the driver names that file
  under `$PROJECT`; remove the write. The driver does legitimately write the
  *global* config in the throwaway home, and that line names `$COPILOT_HOME_DIR`
  rather than `$PROJECT` — which is exactly the distinction this check makes, so
  do not "fix" it by widening the pattern.
- **verified.** 2026-08-28, signals: pass+fail. The fail half was provoked on a
  copy of the driver with a `$PROJECT`-scoped write appended.

```sh
grep -nE '^[[:space:]]*[^#[:space:]].*dash0-agent-plugin\.local\.md' qa/tools/qa-session-copilot.sh |
  grep -q 'PROJECT' && echo "driver WRITES A PROJECT CONFIG" || echo "driver clean"
```

### copilot-recorder-covers-every-plugin-event

- **proves.** The recorder is registered for every event the plugin acts on. The
  list is generated from `copilot/hooks.json` at run time, so this asserts the
  generation rather than a copy: if the plugin grows an event and the driver's
  extra list happens to shadow it, the recording would silently stop covering the
  pipeline's input while still looking full.

  It costs nothing — no Copilot process, no token, no model call. It runs the
  driver's own generator against the shipped hooks file.
- **after.** none
- **blocking.** true
- **pass.** `covers every plugin event`, then the event list.
- **fail.** `MISSING: <event>` means an event in `copilot/hooks.json` is absent
  from the generated registration; the generator in `qa-session-copilot.sh` is
  what to repair. `preToolUse REGISTERED` is the opposite failure and a serious
  one: that is Copilot's only fail-closed event, so a recorder there can block the
  session's tools.
- **verified.** 2026-08-28, signals: pass+fail. The fail half was provoked by
  adding `preToolUse` to the extra list and by removing `agentStop` from a copy
  of `copilot/hooks.json`.

```sh
python3 - <<'PY'
import json, re, subprocess
# Anchored on the hooks file the generator consumes, not on the heredoc marker:
# the driver has several `<<'PY'` blocks and the first one is the config reader.
generator = re.search(r"copilot/hooks\.json\".*?<<'PY'\n(.*?)\nPY\n",
                      open('qa/tools/qa-session-copilot.sh').read(), re.S).group(1)
out = subprocess.run(['python3', '-c', generator, 'copilot/hooks.json', '/tmp/qa-recorder-probe'],
                     capture_output=True, text=True, check=True).stdout
registered = json.loads(out)['hooks']
missing = [e for e in json.load(open('copilot/hooks.json'))['hooks'] if e not in registered]
print('MISSING: ' + ', '.join(missing) if missing else 'covers every plugin event')
if 'preToolUse' in registered:
    print('preToolUse REGISTERED — that event is fail-closed and must never carry a QA hook')
print(', '.join(registered))
PY
```

### copilot-probe-session-agrees-with-what-it-was-fed

- **proves.** The whole method on a Copilot session small enough to reason about:
  the recorder saw every hook, the marketplace install exported, Dash0 stored it,
  and the span counts, tool names and token counts agree with the hooks and the
  native-OTel file. This runtime needs no equivalent of
  `qa-reads-the-environment-the-plugin-writes-to`, because the driver writes and
  reads the same `ingestUrl` and `dataset` by construction — which means a
  mismatch cannot be the explanation when this fails, and something real is.
- **after.** copilot-auth-is-available, copilot-driver-writes-no-project-config,
  ingest-token-reaches-the-ingress, token-reads-the-dataset
- **blocking.** true
- **pass.** `All three records agree.` and exit `0` from `qa-compare.py`, then
  exit `0` from `qa-attrs.py`.
- **fail.** Exit `1` prints each difference. Read the `hooks` column first, but
  remember it only claims a `chat` span on this runtime — a tool or token
  difference is against the OTel file, which is also the plugin's input, so it
  means the plugin failed to copy rather than that Copilot measured wrongly. Exit
  `2` means a channel was unavailable. Two failures are specific to this runtime:
  `no otel*.jsonl in the run` means native OTel wrote nothing, so usage and tools
  are unavailable rather than zero; and a span count of zero **with** a non-zero
  `spans_logged` in the manifest means the plugin built the spans and they were
  lost after it, which is a transport or ingest problem rather than a pipeline
  one.

  **Wait 25 seconds, not 8.** See `## Settling`: a shorter wait returned turn 1's
  spans and not turn 2's, which reads exactly like a product bug.
- **verified.** 2026-08-28, signals: pass-only. The whole path ran green against
  Copilot CLI 1.0.80: 5 hooks recorded, 1 `chat` and 1 `execute_tool` in Dash0,
  and input, output, cache-read and reasoning token counts equal across Dash0 and
  the OTel file to the token. Provoking a failure would mean breaking the export
  on purpose, which this check exists to notice rather than to cause.

  `qa-attrs.py` exited `1` on the first run, on three real findings rather than a
  setup problem. `stopReason` reached every chat span as a raw payload field,
  because the attribute copy is a deny list and nothing denied it.
  `dash0.gen_ai.tool.task.name` was a real export the contract did not list, and
  documenting it turned out to be the wrong fix: it is a custom key, so a backend
  feature would never read it. It is gone, and a sub-agent now gets its own
  `invoke_agent` span carrying the standard `gen_ai.agent.name` and
  `gen_ai.agent.id` instead. `github.copilot.cost` was also a real export, and
  it went the other way: it is Copilot's accounting in AI credits and would have
  collided with the money figure Dash0 derives at ingest, so the export was
  removed and the key denied. All three were fixed the same day, and the re-run
  exits `0` with 39 observed keys instead of 41, against 60 documented. Both tools exiting `0` is the
  pass signal now.
- **shape.** Measured on the probe below: 5 hook invocations
  (`sessionStart`, `userPromptSubmitted`, `postToolUse`, `agentStop`,
  `sessionEnd`), 1 native-OTel file holding 1 `invoke_agent`, 2 `chat` and 1
  `execute_tool` span, and 2 spans in Dash0. The two `chat` spans are model
  round-trips, not turns: the plugin sums them into the turn's one `chat` span.

```sh
QA_COPILOT_BINARY=working-tree qa/tools/qa-session-copilot.sh \
  'Run the shell command: echo qa-probe. Then reply with exactly the word done.' \
  setup-probe-copilot
sleep 25
qa/tools/qa-compare.py qa/runs/setup-probe-copilot
qa/tools/qa-attrs.py qa/runs/setup-probe-copilot
```

### copilot-resumed-turn-is-scoped-to-itself

- **proves.** The per-turn boundary, which is the one thing a single-turn probe
  cannot see: with one turn, "this turn's usage" and "the session's usage" are the
  same number and a double-count is invisible. Copilot's hooks carry no usage at
  all, so the whole mechanism is the cursor in
  `internal/source/copilot/otelfile.go` — the id of the last native span already
  consumed.

  This is not a hypothetical. Run first on 2026-08-28, it failed: turn 2's `chat`
  span carried 59068 input tokens for a turn of 29655, having counted turn 1's
  29413 a second time, and turn 1's `execute_tool` span was emitted again under
  turn 2's trace. The cursor lived in the per-session directory that
  `pipeline.Process` deletes on `SessionEnd`, and a Copilot session id outlives
  its session, so a resumed launch found no cursor and re-read the file from the
  start. Fixed the same day by keying the cursor by conversation and keeping it
  beside the OTel files, where the existing stale-file sweep also cleans it up;
  the re-run reports 29417 and 29711, each turn its own.

  Only reachable when both launches share one native-OTel file. The launch
  function the `dash0-configure` skill installs gives each launch its own and
  deletes it at exit, which made the stale cursor harmless; a fixed
  `COPILOT_OTEL_FILE_EXPORTER_PATH`, the documented alternative to that function,
  does not. The driver shares one file deliberately for this reason.
- **after.** copilot-probe-session-agrees-with-what-it-was-fed
- **blocking.** false. Without it, a Copilot run says nothing about per-turn
  scoping, and a spec that needs it ships single-channel.
- **pass.** Exit `0`, `2` `chat` and `2` `execute_tool` spans in Dash0, and each
  turn's input tokens close to the other's rather than double.
- **fail.** Two different shapes, and they are not the same problem.

  Token counts roughly 1.5× the OTel file's and one tool span too many is the
  regression above: check that the cursor file
  `~/.local/state/dash0-agent-plugin/copilot/otel/cursor-<session>.json` exists
  in the throwaway home after turn 1, using `QA_KEEP_SCRATCH=1`.

  Turn 2 missing **entirely** — 2 spans where there should be 4, exactly turn 1's
  numbers, `"spans_logged": 2` against `"turns": 2` — is not a plugin defect at
  all. The plugin never ran: Copilot CLI 1.0.81 serves a local-directory
  marketplace by reference, and a live-loaded plugin's hooks fire on a fresh
  session and not on `copilot --resume`. Measured 2026-08-31 by instrumenting the
  binary's entry point, which logged four invocations for turn 1 and none for
  turn 2, while the recorder — registered in the home's own config rather than as
  a plugin — recorded all ten hooks. A marketplace sourced from a GitHub repo is
  copied into `installed-plugins` and does fire on resume, which is what a user
  gets, so this never reached the product. `qa-session-copilot.sh` materializes a
  live install for that reason; if this shape returns, check that step 3b still
  runs, by looking for `materialized it so a resumed turn runs its hooks` in the
  driver's output.
- **verified.** 2026-08-28, signals: pass+fail. The fail half was the real defect,
  not a provoked one. Re-run 2026-08-31 against Copilot CLI 1.0.81 and the
  materializing driver: 2 `chat` and 2 `execute_tool` spans, 30087 and 30372
  input tokens per turn against a session total of 60459.

```sh
QA_COPILOT_BINARY=working-tree \
QA_COPILOT_RESUME='Now run the shell command: echo qa-second. Then reply with exactly the word done.' \
  qa/tools/qa-session-copilot.sh \
  'Run the shell command: echo qa-first. Then reply with exactly the word done.' \
  setup-probe-copilot-turns
sleep 25
qa/tools/qa-compare.py qa/runs/setup-probe-copilot-turns
qa/tools/qa-otel.py qa/runs/setup-probe-copilot-turns
```

### cursor-toolchain-present

- **proves.** A `cursor` run needs `cursor-agent`, `go`, `python3` and `git` on top
  of what the shared checks cover. A missing one surfaces after the scratch project
  is built and, with auth in place, after the session has already been paid for.
  `uuidgen` is deliberately absent from the list: this runtime discovers the session
  id from the recording rather than pinning one.
- **after.** none
- **blocking.** true
- **pass.** No output, then a version line.
- **fail.** `MISSING: <tool>`. `cursor-agent` comes from
  `curl https://cursor.com/install -fsS | bash`. `git` is needed because the driver
  creates a real repository for the session to work in, which is what
  `internal/vcs` reads.
- **verified.** 2026-09-01, signals: pass+fail

```sh
for t in cursor-agent go python3 git; do command -v "$t" >/dev/null || echo "MISSING: $t"; done
cursor-agent --version | head -1
```

### cursor-registration-is-the-shipped-wrapper

- **proves.** The hook the machine runs is the bootstrap this checkout ships. It is
  not a tidiness check: a wrapper from before 0.1.25 read the configuration file
  itself and re-exported `CURSOR_PLUGIN_OPTION_AUTH_TOKEN` from it, which is the
  same high-precedence form the driver uses — so the QA token is replaced by the
  developer's own and every export 401s while the session runs perfectly. Measured
  2026-09-01 against the v0.1.19 wrapper: 6 hooks recorded, both spans built and
  written to `plugin-debug.log`, zero spans in Dash0, and the report read as total
  telemetry loss.

  It costs nothing to run: no session, no token, no model call. It compares two
  files.
- **after.** cursor-toolchain-present
- **blocking.** true
- **pass.** `registration ok` and a version line.
- **fail.** `NO HOOKS FILE` or `NO DASH0 HOOK` — install the plugin with
  `install-cursor.sh` first. `TWO REGISTRATIONS` means `~/.cursor/hooks.json` names
  more than one `cursor-on-event.sh` path, and every span would be emitted twice;
  clean the file up. `STALE WRAPPER` means the registered file differs from
  `cursor/cursor-on-event.sh`; re-install, or copy the shipped wrapper over the
  registered path if the registration itself is fine. The driver refuses in this
  case, and `QA_CURSOR_ALLOW_STALE=1` is the deliberate override.
- **verified.** 2026-09-01, signals: pass+fail. The fail half was the real
  situation on the machine this was built on, not a provoked one; the pass half ran
  after the shipped wrapper was copied over the registered path.

```sh
python3 - <<'PY'
import filecmp, json, os, sys
path = os.path.expanduser("~/.cursor/hooks.json")
if not os.path.exists(path):
    sys.exit(f"NO HOOKS FILE: {path}")
hooks = json.load(open(path)).get("hooks") or {}
ours = sorted({e.get("command", "") for v in hooks.values() for e in v
               if "cursor-on-event.sh" in e.get("command", "")})
if not ours:
    sys.exit(f"NO DASH0 HOOK in {path}")
if len(ours) > 1:
    sys.exit(f"TWO REGISTRATIONS: {', '.join(ours)}")
script = ours[0].replace("$HOME", os.path.expanduser("~"))
if not filecmp.cmp(script, "cursor/cursor-on-event.sh", shallow=False):
    sys.exit(f"STALE WRAPPER: {script} differs from cursor/cursor-on-event.sh")
print("registration ok:", script)
print([l.strip() for l in open(script) if l.startswith("VERSION=")][0])
PY
```

### cursor-user-config-does-not-outrank-the-qa-override

- **proves.** Two keys in the developer's own
  `~/.cursor/dash0-agent-plugin.local.md` beat the QA environment, and both produce
  a healthy session whose spans go somewhere else or nowhere.
  `auth_token_keychain_service` outranks `CURSOR_PLUGIN_OPTION_AUTH_TOKEN` by
  documented design, so the session would export with that token instead of the QA
  one. `enabled: false` makes the binary return before it reads anything.

  Neither is a product defect and neither is fixable from inside a run, which is
  why the driver stops on both rather than reporting a telemetry loss it caused
  itself. This check is the same test, run before a session is paid for.
- **after.** none
- **blocking.** true
- **pass.** `user config ok`, or `no user config` when the file does not exist —
  which is also fine, since the driver supplies everything through the
  environment.
- **fail.** The message names the key. Comment it out for the run; do not delete
  it, it is the developer's own configuration.
- **verified.** 2026-09-01, signals: pass+fail. The fail half was provoked on a
  copy of the file with each key added in turn.

```sh
python3 - <<'PY'
import os, sys
path = os.path.expanduser("~/.cursor/dash0-agent-plugin.local.md")
if not os.path.exists(path):
    print("no user config"); sys.exit(0)
text = open(path).read()
if "auth_token_keychain_service" in text:
    sys.exit(f"{path}: auth_token_keychain_service outranks the QA token")
for line in text.splitlines():
    if line.replace(" ", "").startswith("enabled:") and "false" in line:
        sys.exit(f"{path}: enabled: false disables the plugin entirely")
print("user config ok")
PY
```

### cursor-driver-writes-no-project-config

- **proves.** The config lookup prefers `.cursor/dash0-agent-plugin.local.md` in
  the working directory over the one in `$HOME`, so a project-level file in the
  session's workspace would outrank the QA environment for `enabled` and for
  anything the driver does not override. This is the same trap the other three
  runtimes have, reached by a fourth door.

  It reads the driver rather than an existing run directory on purpose. A config
  file in an old run's project cannot affect a new session, so scanning `qa/runs/`
  produces failures that mean nothing.
- **after.** none
- **blocking.** true
- **pass.** `driver clean`.
- **fail.** `driver WRITES A PROJECT CONFIG` means the driver names that file under
  `$PROJECT`; remove the write. Unlike the codex and copilot drivers, this one
  writes no config file at all — it passes everything through
  `CURSOR_PLUGIN_OPTION_*` — so any match here is a regression.
- **verified.** 2026-09-01, signals: pass+fail. The fail half was provoked on a
  copy of the driver with a `$PROJECT`-scoped write appended.

```sh
grep -nE '^[[:space:]]*[^#[:space:]].*dash0-agent-plugin\.local\.md' qa/tools/qa-session-cursor.sh |
  grep -q 'PROJECT' && echo "driver WRITES A PROJECT CONFIG" || echo "driver clean"
```

### cursor-driver-ignores-an-earlier-runs-rows

- **proves.** The driver reads readiness and turn completion out of
  `record/index.jsonl`, and that file is never deleted, so a rerun under a fixed
  run id — which every check and every spec here uses — starts with a full
  recording already in place. Scoped wrong, the driver counts a previous run's
  `sessionStart`, skips waiting, types into a terminal that is not up, and exits
  `0` on a session it never drove. The report then reads clean.

  It costs nothing: no Cursor process, no token, no model call. It runs the
  driver's own `count` against a two-part fixture.
- **after.** none
- **blocking.** true
- **pass.** `baseline holds`.
- **fail.** `BASELINE IGNORED` means `count` counted a row from before the
  baseline; `rows()` in `qa-cursor-drive.py` is what to repair. `BASELINE BLIND`
  means it also missed the row appended after the baseline, which breaks every
  healthy run rather than just a rerun.
- **verified.** 2026-09-01, signals: pass+fail. The fail half was provoked on a
  copy of the driver with the `skip` argument dropped.

```sh
python3 - <<'PY'
import importlib.util, json, tempfile, os
spec = importlib.util.spec_from_file_location('drive', 'qa/tools/qa-cursor-drive.py')
drive = importlib.util.module_from_spec(spec); spec.loader.exec_module(drive)
with tempfile.TemporaryDirectory() as tmp:
    index = os.path.join(tmp, 'index.jsonl')
    with open(index, 'w') as fh:
        for event in ('sessionStart', 'afterAgentResponse', 'sessionEnd'):
            fh.write(json.dumps({'session_id': 'earlier', 'hook_event_name': event}) + '\n')
    stale = drive.count(index, 'sessionStart', 3)
    with open(index, 'a') as fh:
        fh.write(json.dumps({'session_id': 'this-run', 'hook_event_name': 'sessionStart'}) + '\n')
    live = drive.count(index, 'sessionStart', 3)
print('BASELINE IGNORED' if stale else 'BASELINE BLIND' if live != 1 else 'baseline holds')
PY
```

### cursor-recorder-covers-every-plugin-event

- **proves.** The recorder is registered for every event the plugin acts on. The
  list is generated from `cursor/hooks.json` at run time, so this asserts the
  generation rather than a copy: if the plugin grows an event, the recording must
  grow with it or it would silently stop covering the pipeline's input while still
  looking full.

  It costs nothing — no Cursor process, no token, no model call. It runs the
  driver's own generator against the shipped hooks file.
- **after.** none
- **blocking.** true
- **pass.** `covers every plugin event`, then the event list.
- **fail.** `MISSING: <event>` means an event in `cursor/hooks.json` is absent from
  the generated registration; the generator in `qa-session-cursor.sh` is what to
  repair.

  Note what this check deliberately does **not** flag. `preToolUse` is registered,
  and on Cursor that is correct: the plugin registers it too, and the recorder
  writes nothing to stdout and exits 0. The Copilot equivalent forbids it, because
  there it is the one fail-closed event. Do not carry that rule across.
- **verified.** 2026-09-01, signals: pass+fail. The fail half was provoked by
  removing `afterAgentResponse` from a copy of `cursor/hooks.json`.

```sh
python3 - <<'PY'
import json, re, subprocess
generator = re.search(r"cursor/hooks\.json\".*?<<'PY'\n(.*?)\nPY\n",
                      open('qa/tools/qa-session-cursor.sh').read(), re.S).group(1)
out = subprocess.run(['python3', '-c', generator, 'cursor/hooks.json', '/tmp/qa-recorder-probe'],
                     capture_output=True, text=True, check=True).stdout
registered = json.loads(out)['hooks']
missing = [e for e in json.load(open('cursor/hooks.json'))['hooks'] if e not in registered]
print('MISSING: ' + ', '.join(missing) if missing else 'covers every plugin event')
print(', '.join(registered))
PY
```

### cursor-probe-session-agrees-with-what-it-was-fed

- **proves.** The whole method on a Cursor session small enough to reason about:
  the recorder saw every hook, the machine's registration exported to the QA
  target, Dash0 stored it, and the span counts, tool names and token counts agree
  with the hooks. This runtime needs no equivalent of
  `qa-reads-the-environment-the-plugin-writes-to`, because the driver's
  `CURSOR_PLUGIN_OPTION_*` overrides make the write side and the read side the same
  place by construction — which means a mismatch cannot be the explanation when
  this fails, and something real is.
- **after.** cursor-registration-is-the-shipped-wrapper,
  cursor-user-config-does-not-outrank-the-qa-override,
  ingest-token-reaches-the-ingress, token-reads-the-dataset
- **blocking.** true
- **pass.** `All three records agree.` and exit `0` from `qa-compare.py`, then exit
  `0` from `qa-attrs.py`.
- **fail.** Exit `1` prints each difference. The `hooks` column is a real
  expectation on this runtime — for `chat`, `execute_tool` and `invoke_agent` alike
  — so a span Dash0 lacks that the hooks imply is the plugin's or the transport's
  fault. The token column reads `-`: the transcript carries no number, and that is
  not a channel failure. Exit `2` means a channel was unavailable.

  Two failures are specific to this runtime. `no transcript.jsonl in the run` means
  the driver found no transcript, so the turn count has no second reading rather
  than being zero. And a span count of zero **with** a non-zero `spans_logged` in
  the manifest means the plugin built the spans and they were lost after it — which
  on this runtime is almost always the stale wrapper handing over the wrong token,
  so re-run `cursor-registration-is-the-shipped-wrapper` before anything else.

  **Wait 25 seconds, not 8.** See `## Settling`.
- **verified.** 2026-09-01, signals: pass-only for the green path. The whole path
  ran against cursor-agent 2026.08.31-4057e58: 6 hooks recorded, 1 `chat` and 1
  `execute_tool` in Dash0, parented, and the four token counts equal to the
  `afterAgentResponse` payload's to the token.

  `qa-attrs.py` exited `1` on the first run, on five real findings rather than a
  setup problem — see the preamble to `## Checks`. All five are fixed and the
  re-run exits `0` with 37 observed keys instead of 41. Both tools exiting `0` is
  the pass signal now.
- **shape.** Measured on the probe below: 6 hook invocations — `sessionStart`,
  `beforeSubmitPrompt`, `preToolUse`, `postToolUse`, `afterAgentResponse`,
  `sessionEnd` — 3 distinct transcript snapshots, 2 spans in Dash0, and
  `"spans_logged": 2`.

```sh
QA_CURSOR_BINARY=working-tree qa/tools/qa-session-cursor.sh \
  'Run the shell command: echo qa-probe. Then reply with exactly the word done.' \
  setup-probe-cursor
sleep 25
qa/tools/qa-compare.py qa/runs/setup-probe-cursor
qa/tools/qa-attrs.py qa/runs/setup-probe-cursor
```

### cursor-resumed-turn-is-scoped-to-itself

- **proves.** The per-turn boundary, which is the one thing a single-turn probe
  cannot see: with one turn, "this turn's usage" and "the session's usage" are the
  same number and a double-count is invisible. Both other multi-turn runtimes
  shipped a defect exactly there.

  Cursor's mechanism makes that failure mode unreachable — usage arrives per turn
  in the `afterAgentResponse` payload, already scoped by the host, so there is no
  cursor to keep and no file to re-read. What this check proves is that the plugin
  does not *un*-scope it, by summing or by failing to clear the trace context
  between turns.

  It is also the cheapest multi-turn run of any runtime. The TUI stays open, so
  `QA_CURSOR_RESUME` is a second prompt typed into the running session: no resume
  flag, no relaunch, and none of the questions that a Copilot resume brought with
  it.
- **after.** cursor-probe-session-agrees-with-what-it-was-fed
- **blocking.** false. Without it, a cursor run says nothing about per-turn
  scoping, and a spec that needs it ships single-channel.
- **pass.** Exit `0`, 2 `chat` and 2 `execute_tool` spans in Dash0 in **two**
  traces, and each turn's input tokens close to the other's rather than double.
- **fail.** Token counts roughly double the per-turn payloads, or three
  `execute_tool` spans for two tool calls, is the failure the other runtimes had.
  Two turns landing in **one** trace is a different failure: the trace context was
  not cleared at `Stop`.

  A turn that ran no tool is a failed run of this check rather than a passing one;
  re-run rather than asserting over 2 spans.
- **verified.** 2026-09-01, signals: pass-only. Measured on
  `qa/runs/setup-probe-cursor-turns`: 10 hooks, 4 spans, turn 1 at 32283 input and
  turn 2 at 32650 against a session total of 64933 — each turn its own, and neither
  span carrying the total. Provoking the failure would mean breaking the scoping on
  purpose, which this check exists to notice rather than to cause.

```sh
QA_CURSOR_BINARY=working-tree \
QA_CURSOR_RESUME='Now run the shell command: echo qa-second. Then reply with exactly the word done.' \
  qa/tools/qa-session-cursor.sh \
  'Run the shell command: echo qa-first. Then reply with exactly the word done.' \
  setup-probe-cursor-turns
sleep 25
qa/tools/qa-compare.py qa/runs/setup-probe-cursor-turns
qa/tools/qa-transcript-cursor.py qa/runs/setup-probe-cursor-turns
```

### opencode-toolchain-present

- **proves.** An `opencode` run needs `opencode`, `go`, `python3`, `git`, `node`
  and the plugin's `node_modules` on top of what the shared checks cover. Without
  `node_modules` the server loads the plugin, logs `Cannot find package
  '@opencode/plugin'` and carries on, so the session runs and nothing exports.
- **after.** none
- **blocking.** true
- **pass.** No output.
- **fail.** `MISSING: <tool>`. `opencode` comes from `opencode upgrade` or the
  install script on opencode.ai. `MISSING: opencode-v2/node_modules` means
  `(cd opencode-v2 && npm ci)`.
- **verified.** 2026-10-05, signals: pass+fail. The fail half is the
  `node_modules` one, observed while setting up a local install: the server log
  read `failed to load plugin ... Cannot find package '@opencode/plugin'`.

```sh
for t in opencode go python3 git node; do command -v "$t" >/dev/null || echo "MISSING: $t"; done
[ -d opencode-v2/node_modules/@opencode/plugin ] || echo "MISSING: opencode-v2/node_modules"
```

### opencode-driver-isolates-the-config

- **proves.** No plugin option came from the developer's
  `~/.opencode-v2/dash0-agent-plugin.local.md`. The driver sets `team_name` to
  `dash0-qa`, so a span carrying any other team name read at least one key from
  that file, and the endpoint and token could have come from there too.
- **after.** opencode-probe-session-agrees-with-what-it-was-fed
- **blocking.** true
- **pass.** `isolated`.
- **fail.** `LEAKED: team <name>`. A key is missing from the options the driver
  writes into `opencode.json`. Add it there, then re-run the probe.
- **verified.** 2026-10-05, signals: pass+fail. Pass on
  `qa/runs/probe-opencode-two-turns`. The fail half was observed before the driver
  set every key: a probe with only `executable`, `debug` and `debug_file` set picked
  up the developer's endpoint, token and `omit_io` from that file.

```sh
python3 - <<'PY'
import importlib.util, json
spec = importlib.util.spec_from_file_location("q", "qa/tools/qa-compare.py")
q = importlib.util.module_from_spec(spec); spec.loader.exec_module(q)
c, _ = q.load_config(".")
m = json.load(open("qa/runs/probe-opencode-two-turns/manifest.json"))
spans, err = q.query_dash0(c, m["session_id"], c["dataset"], q.widen(m["started_at"], -60),
                           q.widen(m["ended_at"], 120), 100)
teams = {s["attrs"].get("dash0.team.name") for s in spans or []}
print(err or ("isolated" if teams == {"dash0-qa"} else f"LEAKED: team {teams}"))
PY
```

### opencode-probe-session-agrees-with-what-it-was-fed

- **proves.** The whole method on a two-turn OpenCode session: the private server
  loaded the plugin, the exporter emitted one `chat` per turn, Dash0 stored them,
  and the turn count, tool counts and per-turn token counts agree with
  OpenCode's own session export. Two turns rather than one, because a per-turn
  scoping bug is invisible when the turn and the session are the same number.
- **after.** opencode-toolchain-present, ingest-token-reaches-the-ingress,
  token-reads-the-dataset
- **blocking.** true
- **pass.** `OK    everything reconciles` and exit `0` from `qa-compare.py`, then
  `Every attribute is in the documented contract.` and exit `0` from `qa-attrs.py`.
- **fail.** Exit `1` prints each `DIFF`. A `chat` count of zero in Dash0 **and** in
  the `debug` column means the turn never closed: read `serve.log` and OpenCode's
  own log for an exporter that exited early. Zero in Dash0 with a non-zero `debug`
  column means the spans were built and lost in transport or ingest. Exit `2`
  means the run was not measured. A count short by one right after the session is
  ingest lag; re-run after 25 seconds.
- **verified.** 2026-10-05, signals: pass+fail. Pass on
  `qa/runs/probe-opencode-two-turns`: 2 `chat` and 2 `execute_tool` in all three
  columns, per-turn tokens (22283, 271) and (23018, 241) in both Dash0 and the
  export. The fail half was provoked on a copy of that run with one step's output
  tokens raised by 1 in `session-export.json`: `DIFF  per-turn token counts
  differ`, exit `1`.

```sh
QA_OPENCODE_V2_RESUME='Now count the lines of README.md with a shell command.' \
  qa/tools/qa-session-opencode-v2.sh \
  'Read README.md and summarise it in one sentence.' \
  probe-opencode-two-turns
sleep 25
qa/tools/qa-compare.py qa/runs/probe-opencode-two-turns
qa/tools/qa-attrs.py qa/runs/probe-opencode-two-turns
```

### copilot-app-toolchain-present

- **proves.** A `copilot-app` run needs the app itself, `go` to build the binary,
  `python3` and `dash0` for `qa-app-run.py`, and `uuidgen` for the probe.
- **after.** none
- **blocking.** true
- **pass.** `app present` and nothing else.
- **fail.** `MISSING: <tool>`. The app comes from GitHub; `dash0` from
  `brew install dash0`.
- **verified.** 2026-10-06, signals: pass+fail. The fail half was provoked with a
  nonexistent tool name in the list.

```sh
for t in go python3 dash0 uuidgen; do command -v "$t" >/dev/null || echo "MISSING: $t"; done
[ -d "/Applications/GitHub Copilot.app" ] && echo "app present" || echo "MISSING: GitHub Copilot.app"
```

### copilot-app-extension-is-the-working-tree

- **proves.** The extension the app loads is the one under test. The app loads
  `~/.copilot/extensions/copilot-app`, not this repository, so an install left
  over from an earlier branch runs a different `extension.mjs` and the run tests
  that instead — with nothing in the spans to say so.
- **after.** copilot-app-toolchain-present
- **blocking.** true
- **pass.** `extension is the working tree`.
- **fail.** `EXTENSION DIFFERS`, or a missing folder. Move the installed folder
  aside as a backup and copy `copilot-app/` in its place; the app picks it up in
  the next **new** session, never in a running one. QA does not do this itself,
  because it replaces the person's own install.
- **verified.** 2026-10-06, signals: pass+fail. The fail half compared a copy of
  `copilot-app/` with one line appended to `extension.mjs`.

```sh
diff -rq copilot-app ~/.copilot/extensions/copilot-app >/dev/null \
  && echo "extension is the working tree" || echo "EXTENSION DIFFERS"
```

### copilot-app-binary-is-the-working-tree

- **proves.** The bootstrap runs whatever executable sits in its cache under the
  pinned name, without checking it. A binary from another branch, or a release,
  produces spans from other code.
- **after.** copilot-app-toolchain-present
- **blocking.** true
- **pass.** `binary is the working tree`.
- **fail.** `BINARY DIFFERS`. Run `qa-app-run.py prepare`, which rebuilds it. A
  difference right after `prepare` means the tree changed in between.
- **verified.** 2026-10-06, signals: pass+fail. The fail half compared the cache
  against a build of `cmd/copilot-on-event`. Without `-buildvcs=false` on both
  sides this check fails on every commit, code or not: Go stamps the revision into
  the binary, and the first attempt reported a difference between two builds of
  identical code two documentation commits apart.

```sh
B=$(python3 -c "import importlib.util as u;s=u.spec_from_file_location('a','qa/tools/qa-app-run.py');m=u.module_from_spec(s);s.loader.exec_module(m);print(m.binary_path())")
mkdir -p qa/runs/setup-probe-copilot-app/build
go build -buildvcs=false -o qa/runs/setup-probe-copilot-app/build/b ./cmd/copilot-app-on-event &&
  { cmp -s qa/runs/setup-probe-copilot-app/build/b "$B" && echo "binary is the working tree" || echo "BINARY DIFFERS"; }
```

### copilot-app-bootstrap-exports-to-the-target

- **proves.** The whole path below the extension, without paying for a session:
  the installed bootstrap finds the cached binary, the binary reads the project
  config `prepare` wrote, exports with the QA token, and Dash0 stores it where QA
  reads. It runs the four calls the extension makes, for a turn with no events.
  It cannot prove that the extension makes them; only a real session does.
- **after.** copilot-app-extension-is-the-working-tree, copilot-app-binary-is-the-working-tree, ingest-token-reaches-the-ingress
- **blocking.** true
- **pass.** `configured token: ['chat ']` and `bogus token: []`. The trailing
  space is real: a turn with no model round has no model for the span name.
- **fail.** `configured token: []` means the export did not land: re-run
  `prepare`, then re-query once before believing it, since an empty result is
  usually ingest lag. `bogus token` returning a span means the control proved
  nothing: the env option did not outrank the file, which is itself a product
  defect.
- **verified.** 2026-10-06, signals: pass+fail. The fail half is the second
  session, given a bogus `COPILOT_APP_PLUGIN_OPTION_AUTH_TOKEN`, which outranks
  the file; the ingress answered `401` and Dash0 held nothing for it.

```sh
P=${QA_APP_PROJECT:-$HOME/Developer/dash0/copilot-app-qa}
qa/tools/qa-app-run.py prepare setup-probe-copilot-app "$P" >/dev/null
probe() {
  id=qa-probe-$(uuidgen | tr 'A-Z' 'a-z')
  for call in sessionStart userPromptSubmitted turnEnd sessionEnd; do
    printf '{"sessionId":"%s","cwd":"%s","prompt":"qa probe","reason":"user_exit","events":[]}' "$id" "$P" |
      (cd "$P" && env "$@" bash ~/.copilot/extensions/copilot-app/copilot-app-on-event.sh "$call") 2>/dev/null
  done
  echo "$id"
}
good=$(probe) bad=$(probe COPILOT_APP_PLUGIN_OPTION_AUTH_TOKEN=auth_definitely_not_a_real_token_00000)
sleep 25
python3 - "$good" "$bad" <<'PY'
import importlib.util, sys, datetime
spec = importlib.util.spec_from_file_location("c", "qa/tools/qa-compare.py")
c = importlib.util.module_from_spec(spec); spec.loader.exec_module(c)
cfg, _ = c.load_config(".")
now = datetime.datetime.now(datetime.timezone.utc)
for label, sid in zip(("configured token", "bogus token"), sys.argv[1:]):
    spans, err = c.query_dash0(cfg, sid, cfg["dataset"], (now - datetime.timedelta(minutes=10)).isoformat(),
                               (now + datetime.timedelta(minutes=2)).isoformat(), 10)
    print(f"{label}: {err or [s['name'] for s in spans]}")
PY
```

### copilot-app-fake-model-answers

- **proves.** The fake model is reachable where the app's provider points, and
  behaves as its modes say. A session whose provider cannot be reached ends on a
  connection error that reads exactly like the error a spec provoked on purpose.
- **after.** copilot-app-toolchain-present
- **blocking.** false. Only the specs that select `qa-fake` need it.
- **pass.** `self-test ok`, then a model list naming `qa-fake`.
- **fail.** An assertion from the self-test means the server is broken; fix it
  before trusting any run that used it. `FAILED: curl 000` means no server is
  listening on 8765: start one with
  `qa/tools/qa-fake-model.py serve --port 8765 --log qa/runs/<run-id>/fake-model.jsonl --mode <mode>`.
- **verified.** 2026-10-06, signals: pass+fail. The fail half was the same query
  against an idle port. End to end, the same day: a session on `qa-fake` sent one
  streaming call and got `done` back.

```sh
qa/tools/qa-fake-model.py self-test
curl -sf http://127.0.0.1:8765/v1/models || echo "FAILED: curl 000"
```

### copilot-app-user-config-is-restored

- **proves.** `swap-in` left the machine as it found it. Until `prepare` runs,
  the user's own `~/.copilot/dash0-agent-plugin.local.md` is the QA config, so
  every session on the machine reports to the QA target with a debug file in a
  run directory.
- **after.** none
- **blocking.** true
- **pass.** `RESTORED`.
- **fail.** `NOT RESTORED` — run `qa/tools/qa-app-run.py restore`, which moves
  `….qa-saved` back, or removes the run's config when `….qa-none` says there was
  none.
- **verified.** 2026-10-06, signals: pass+fail, in a throwaway `HOME`: after
  `swap-in` this printed `NOT RESTORED`, a second `swap-in` refused, and
  `restore` brought back the original byte for byte, both with and without one.

```sh
ls "$HOME"/.copilot/dash0-agent-plugin.local.md.qa-* >/dev/null 2>&1 && echo "NOT RESTORED" || echo RESTORED
```

### amp-toolchain-present

- **proves.** An `amp` run needs `go`, `python3`, `dash0`, `uuidgen`, `amp` and
  `bun`, and a missing one surfaces halfway through a paid session rather than
  before it. `bun` is here and not in the shared check because Amp runs the
  bridge with it, and because `make test-amp` cannot run without it either.
  `claude` is deliberately absent: an `amp` run never invokes it.
- **after.** none
- **blocking.** true
- **pass.** No output.
- **fail.** `MISSING: <tool>`. `amp` comes from
  https://ampcode.com/docs/install, `bun` from `brew install oven-sh/bun/bun`,
  `dash0` from `brew install dash0`.
- **verified.** 2026-09-15, signals: pass+fail. The fail half was provoked by
  adding a name that cannot exist to the loop.

```sh
for t in go python3 dash0 uuidgen amp bun; do command -v "$t" >/dev/null || echo "MISSING: $t"; done
```

### amp-plugin-is-loaded

- **proves.** Amp has actually loaded the dash0 plugin and bound all four of its
  lifecycle events. A plugin directory that exists but did not load produces a
  session that runs perfectly and exports nothing, which reads as total telemetry
  loss rather than as an install problem.
- **after.** none
- **blocking.** true
- **pass.** A line naming `dash0-agent-plugin` as `active`, and a following line
  naming `agent.start`, `tool.call`, `tool.result` and `agent.end`.
- **fail.** No `dash0` line at all means the plugin is not installed for this
  user, or `XDG_CONFIG_HOME` points somewhere without it. Reinstall with the
  build-and-copy steps in `amp/README.md`. A `dash0` line with fewer than four
  events means `index.ts` loaded but did not register; check it against the tree
  with `amp-installed-plugin-matches-the-tree`.
- **verified.** 2026-11-03, signals: pass + not-loaded + cannot-tell. All three
  branches were observed, the two failing ones by feeding the `case` a captured
  line rather than by hiding the real install: every non-mutating way to do
  that also stops `amp plugins list` working, and removing the install is the
  mutation this check exists to avoid. So absence is proven against Amp's
  output *format*, not against a genuinely absent plugin.

  Matched on the name, not on a path: `amp plugins list` prints a path only for
  a directory install, and prints `dash0-agent-plugin (User Plugins)` for the
  plugin-repository route that `amp/README.md` now leads with. Keying on the
  path reported a healthy install as absent, which is what prompted this repair.

  The third branch is why this is not a one-line grep. `HOME=/tmp/… amp plugins
  list` fails with `failed to load global plugins. Unable to connect`, and a
  bare grep turns that into `NOT LOADED` — sending someone to reinstall a plugin
  that was never the problem. The same shape appears offline or logged out.

  The `\b` anchors are load-bearing: `inactive` ends in `active`, so a loose
  `.*active` reports a disabled plugin as loaded, and the session that follows
  exports nothing while this check says the install is fine. `inactive` is a
  real string in the `amp` binary, not a hypothetical one.

```sh
OUT=$(amp plugins list 2>&1 || true)
case "$OUT" in
  *Error*|*"failed to load"*)
    echo "CANNOT TELL: amp plugins list failed: $(printf '%s' "$OUT" | head -1)" ;;
  *dash0-agent-plugin*)
    # \bactive\b, not .*active: "inactive" ends in "active", so the loose
    # pattern passes a disabled plugin and the session then exports nothing.
    printf '%s\n' "$OUT" | grep -A1 -E 'dash0-agent-plugin.*\bactive\b' \
      || echo "NOT LOADED: dash0-agent-plugin is listed but not active" ;;
  *)
    echo "NOT LOADED: dash0 plugin absent from amp plugins list" ;;
esac
```

### amp-installed-plugin-matches-the-tree

- **proves.** The plugin this machine will run is the one in this working tree.
  Amp loads `index.ts` from `~/.config/amp/plugins/dash0-agent-plugin/`, and the helper next to
  it is a compiled copy, so neither follows a `git checkout`. A run against a
  stale copy reports defects that were already fixed, or misses ones that were
  just introduced, and nothing in the run output says which build it used.
- **after.** amp-plugin-is-loaded
- **blocking.** true
- **pass.** `index.ts current` and `helper current`.
- **fail.** `index.ts STALE` or `helper STALE`. Reinstall before running
  anything, with **`-buildvcs=false`**, which is what makes this check work at
  all (see below):

  Into the directory the check printed as `comparing …`, **not** a fixed path.
  Writing to `~/.config/amp/plugins/` when the machine's install came from a
  plugin repository creates a second copy that outranks and permanently shadows
  the first, and the next run of this check then passes against a tree Amp is
  not the one loading.

  ```sh
  D=<the directory the check printed>
  go build -buildvcs=false -o "$D/amp-on-event" ./cmd/amp-on-event   # or
  go build -buildvcs=false -o "$D/amp-on-event-$HOST" ./cmd/amp-on-event
  cp amp/index.ts "$D/index.ts"
  ```

  Use whichever of the two helper names is already in that directory: a plugin
  repository carries the per-platform one, a directory install the plain one.

  Then restart Amp. A running session keeps the `index.ts` it loaded, so copying
  the file is not enough on its own.

  A helper installed by the plain `amp/README.md` command reports `STALE` here
  the first time even when its source is identical. Reinstall once with the
  command above and it stays quiet after that.
- **verified.** 2026-11-03, signals: pass+fail. Both halves observed that day:
  the resolved directory was genuinely stale and the check said so, and it
  passed after a rebuild. The resolver replaced a hardcoded
  `~/.config/amp/plugins/…`, which found nothing on a machine installed from a
  plugin repository and reported a healthy install as missing.
  2026-09-15, signals: pass+fail. The `index.ts` half had both
  halves observed that day: the installed copy was genuinely stale before a
  reinstall and the check said so. The helper half was first written as a plain
  `cmp` against a fresh build and **that version was wrong** — it reported
  `STALE` against a byte-identical source, because Go stamps `vcs.revision` and
  `vcs.time` into the binary, so the same source built at two different commits
  differs. Measured: the installed helper carried
  `vcs.revision=72a8417…` and a fresh build `vcs.revision=a1cc0ed…` from
  unchanged source. `-buildvcs=false` on both sides was then measured
  reproducible across two consecutive builds. An mtime comparison was tried
  first and rejected for the same class of reason: `git reset` and `git stash
  apply` rewrite working-tree mtimes, so every Go file looks newer than the
  binary after any history operation.

```sh
# Amp has several plugin roots and loads only the highest-precedence copy, so
# the directory has to be resolved rather than assumed. Two copies is reported
# rather than silently resolved: the stale check would otherwise pass against a
# tree Amp is not the one running.
HOST="$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')"
# A glob loop, not `ls -d`: an interactive shell often aliases ls to a listing
# with a header row, and the count then says two installs where there is one.
DIRS=""; N=0
for d in "$PWD/.amp/plugins/dash0-agent-plugin" \
         "$HOME/.config/amp/plugins/dash0-agent-plugin" \
         "$HOME"/.cache/amp/repositories/*/dash0-agent-plugin; do
  [ -d "$d" ] || continue
  DIRS="${DIRS}${d}
"
  N=$((N + 1))
done
if [ "$N" -eq 0 ]; then
  echo "NO INSTALL: no dash0-agent-plugin directory in any Amp plugin root"
elif [ "$N" -gt 1 ]; then
  echo "AMBIGUOUS: more than one install; Amp loads one and the rest are dead:"
  printf '%s\n' "$DIRS"
else
  D=$(printf '%s' "$DIRS" | tr -d '\n')
  echo "comparing $D"
  diff -q "$D/index.ts" amp/index.ts >/dev/null && echo "index.ts current" || echo "index.ts STALE"
  # A plugin repository holds the helper under its per-platform name, because
  # one directory serves every executor; a directory install uses the plain one.
  H="$D/amp-on-event"
  [ -f "$H" ] || H="$D/amp-on-event-$HOST"
  # -buildvcs=false on both sides. Without it Go stamps the commit into the
  # binary and a byte comparison reports STALE on identical source.
  go build -buildvcs=false -o /tmp/amp-on-event.qa ./cmd/amp-on-event \
    && { cmp -s /tmp/amp-on-event.qa "$H" && echo "helper current" || echo "helper STALE"; }
fi
```

### amp-no-project-config-overrides-the-install

- **proves.** No config file in the session's reach can hand the installed plugin
  a different endpoint, dataset or token than the one QA is reading from. This is
  the same failure `no-project-config-overrides-the-install` guards for `claude`,
  and it is worth its own check because Amp resolves a *workspace* file —
  `.amp/dash0-agent-plugin.local.md` — that outranks `DASH0_*` and is easy to
  leave behind after manual testing.
- **after.** none
- **blocking.** true
- **pass.** `clean`.
- **fail.** A path means this repository has a workspace-level config and a
  session run from here would use it instead of `~/.amp/`. Move it to `~/.amp/`.
  Note `.gitignore` already carries `.amp/*.local.md`, so such a file is
  untracked and invisible to a `git status` skim.
- **verified.** 2026-09-15, signals: pass+fail. The fail half was provoked in a
  temporary directory rather than by writing into the repository.

```sh
ls .amp/dash0-agent-plugin.local.md 2>/dev/null || echo clean
```

### amp-dataset-override-reaches-the-header

- **proves.** The one mechanism the whole `amp` arm rests on: that
  `AMP_PLUGIN_OPTION_DATASET` actually changes the `Dash0-Dataset` header the
  helper sends, so QA spans land in `ampDataset` and not in the shared
  `default` dataset. If this silently stopped working, a run would export into
  `default` and then read `ampDataset`, which returns nothing and looks exactly
  like the plugin having sent nothing at all.
- **after.** amp-installed-plugin-matches-the-tree
- **blocking.** true
- **pass.** `default`, then the probe's dataset, then `default`.
- **fail.** A second value of `default` means the harness prefix stopped
  outranking the config file, and the arm cannot isolate its dataset any more;
  stop and fix that before running a session. A third value of the probe's
  dataset means `DASH0_DATASET` started winning over the file, which would make the
  override order in `internal/harness` different from what this arm assumes.
- **verified.** 2026-09-15, signals: pass+fail. All three rows were observed.
  The second row is the pass the arm depends on; the first and third are the
  failures it must not have, and both were produced by the same run rather than
  by breaking anything. No Dash0 credential is used — the listener is local and
  the token is a fixed dummy string.

```sh
python3 qa/tools/qa-amp-dataset-header.py
```

### amp-probe-session-agrees-with-what-it-was-fed

- **proves.** The whole method on a session small enough to reason about: the
  recorder saw every plugin event, the installed bridge exported, Dash0 stored
  it in the amp dataset, and the span count and tool names agree with Amp's own
  `--stream-json`, which the plugin never sees. This is the `amp` equivalent of
  the same check on the other four runtimes, and it is the blocking one.
- **after.** config-is-complete, amp-installed-plugin-matches-the-tree,
  amp-dataset-override-reaches-the-header
- **blocking.** true
- **pass.** `qa-amp-compare.py` exits `0` and prints `AGREEMENT`: one `chat`
  span for one `amp -x`, one `execute_tool` span, matching tool names.
- **fail.** `no spans for T-… in <ampDataset>` means the export never happened
  or went elsewhere; the most likely cause is `--plugin-ready-timeout` having been
  dropped from the driver, which lets Amp start the turn before the bridge has
  loaded and skip `agent.start`/`agent.end` entirely. A tool-count mismatch is
  a real defect. A turn where the model declined to call the tool is a failed
  run rather than a failing check; re-run it.
- **verified.** 2026-10-12, signals: pass-only. Re-measured on
  `qa/runs/setup-probe-amp`: 1 chat root, 1 zero-duration usage child, 1
  `execute_tool shell_command`, `usage status: matched`, output tokens
  reconciling exactly (68 on both channels), `AGREEMENT`, exit `0`. The
  2026-09-15 run was the same except that usage was opt-in then. Provoking the
  failure would mean breaking the export on purpose, which this check exists to
  notice.

  **The turn row counts roots, not `chat` spans.** A turn's root and its usage
  children are all named `chat`, so the old count read 2 for a one-turn run and
  reported `MISMATCH` the moment usage became the default. `qa-amp-compare.py`
  now separates them on `dash0.amp.timing=observation` and prints the children
  as their own line.

```sh
qa/tools/qa-session-amp.sh \
  'Run the shell command: echo qa-amp-first. Then reply with exactly the word done.' \
  setup-probe-amp
sleep 10
qa/tools/qa-amp-compare.py qa/runs/setup-probe-amp
```

### amp-resumed-turn-is-scoped-to-itself

- **proves.** A second turn on the same thread produces its own root and its own
  tool span, rather than re-reporting the first turn's. This defect class was
  real on both `copilot` and `cursor`, so it is the highest-value second probe
  rather than a speculative one.
- **after.** amp-probe-session-agrees-with-what-it-was-fed
- **blocking.** false. Without it an `amp` run says nothing about per-turn
  scoping, and a spec that needs it ships single-channel.
- **pass.** Exit `0`, 2 `chat` spans and 2 `execute_tool` spans for two turns.
- **fail.** 1 chat span for 2 turns means the resumed turn was not recorded. 3
  `execute_tool` spans for 2 tool calls is the double-reporting the other
  runtimes had.
- **verified.** 2026-09-15, signals: pass-only. Measured on
  `qa/runs/setup-probe-amp-turns`: 2 turns, 2 chat spans, 2 tool spans,
  `AGREEMENT`. Scoping is correct on `amp`. Note that run also had usage
  enabled and both turns returned `status=partial` — see the finding named in
  `amp-usage-attributes-the-answering-call` below. That is a different defect
  and does not affect this check.

```sh
QA_AMP_RESUME='Now run the shell command: echo qa-amp-second. Then reply with exactly the word done.' \
  qa/tools/qa-session-amp.sh \
  'Run the shell command: echo qa-amp-first. Then reply with exactly the word done.' \
  setup-probe-amp-turns
sleep 12
qa/tools/qa-amp-compare.py qa/runs/setup-probe-amp-turns
```

### amp-usage-attributes-the-answering-call

- **proves.** That opting into usage export actually attributes the model call
  which answered the turn. It is a check rather than only a spec because a run
  that silently attributes nothing looks identical to one where the model used
  no tokens.
- **after.** amp-probe-session-agrees-with-what-it-was-fed
- **blocking.** false.
- **pass.** `usage status: matched`, `gen_ai.request.model` present on the turn
  root, and `output tokens stream=N dash0=N` agreeing. That last line is the
  strong one: `qa-amp-compare.py` asserts the identity only when every turn
  matched, and it holds the exporter's per-call attribution against Amp's own
  stream, which the plugin never reads.
- **fail.** `usage status: partial` with no model on the root. Before assuming a
  regression, check the *settle time*: the helper now polls the export for up
  to twenty seconds after the turn ends and the bridge hands off after two, so
  a read at 10 s can report `partial`, or no spans at all, for a perfectly
  healthy run. If 30 s still gives `partial`, it is a real regression of
  [findings/amp-answering-model-call-is-never-attributed.md](findings/amp-answering-model-call-is-never-attributed.md).
- **verified.** 2026-09-15, signals: **both**, which is new. This check was
  written `fail-only` against an open defect and has since been used as that
  defect's acceptance test.

  *Failing half*, before the fix, on `qa/runs/setup-probe-amp-ids` and
  `qa/runs/conv-amp-5turn-b`: `partial`, the root named by the tool-calling
  round rather than the answering one, and only one turn in five ever matching.

  *Passing half*, after it, on `qa/runs/fix-conv-5turn`: five turns of five
  `matched`, five roots of five carrying a model, and output tokens reconciling
  exactly — 222 against 222.

  The cause was not the duration of the old 1.5 s re-read but its shape.
  `amp threads export` returns the thread with *no messages at all* for the
  first seconds after a turn and then materializes it whole, so a single
  re-read landed in the empty window every time.

```sh
QA_AMP_USAGE=1 qa/tools/qa-session-amp.sh \
  'Run the shell command: echo qa-amp-usage. Then reply with exactly the word done.' \
  setup-probe-amp-usage
# 30s, not 10s: with usage export on the helper is detached and polls
# `amp threads export` for up to twenty seconds, so spans land after `amp` exits.
sleep 30
qa/tools/qa-amp-compare.py qa/runs/setup-probe-amp-usage
```

### amp-orb-install-path-exists

- **proves.** An orb has a way to get the plugin before the orb arm is worth
  running. A local install is not copied to an orb, so an `-ox` run against an
  orb with no install produces a healthy session and zero spans — the same
  symptom as a broken plugin.
- **after.** none
- **blocking.** true for the orb arm only. Skip it for a local `amp` run.
- **pass.** `~/.config/amp/plugins/dash0-agent-plugin/index.ts` and `amp-on-event` both exist
  in the orb, and `amp-on-event --version` runs there.
- **fail.** either file missing, or the helper does not execute — the orb's
  architecture does not match the installed asset.
- **verified.** 2026-10-19, through the orb's project setup script. The setup
  script runs `install-amp.sh` with `DASH0_OTLP_URL`, `DASH0_AUTH_TOKEN`,
  `DASH0_DATASET` and `DASH0_TEAM_NAME` from the project's **Secrets & Env
  Vars**, which is what makes the orb arm runnable at all: the plugin loaded
  and exported from an orb this way for weeks before release.

  This is also the route `amp/README.md` recommends for orbs. The alternative,
  one **workspace plugin** added in Amp's settings, holds a helper for a single
  OS and architecture, so it cannot serve a workspace whose laptops and orbs
  differ — see `### Orbs` there.

### amp-conversation-keeps-one-thread-across-turns

- **proves.** That a real conversation — five turns, tool calls, and a fact
  carried from turn one to turn five — produces five scoped roots on one
  thread. `amp-resumed-turn-is-scoped-to-itself` proves two turns do not
  collide; this proves the bridge survives a session long enough for its
  per-turn state map, its turn ids and its `usage:<turn>:<n>` span ids to be
  wrong, and that the turns really are one conversation rather than five
  threads that happen to share an id in the manifest.
- **after.** amp-probe-session-agrees-with-what-it-was-fed
- **blocking.** false. Without it, nothing here speaks for a session longer
  than two turns.
- **pass.** `AGREEMENT`; five `chat` roots, four `execute_tool` spans, five
  distinct `dash0.amp.turn.id` values, and the model answers turn five with the
  codeword given only in turn one.
- **fail.** A repeated `dash0.amp.turn.id` is the state-map-keyed-by-thread
  bug. A tool span carrying the previous turn's id is the span-id collision
  one. The model not recalling the codeword means `amp threads continue`
  started fresh threads, and every span assertion above would still pass — so
  check the codeword first.
- **verified.** 2026-09-15, signals: pass-only. Measured on
  `qa/runs/conv-amp-5turn-b`: 5 turns, 10 spans, `AGREEMENT`, and turn five
  answered `ZEPHYR-41`. One turn of five reached `usage status: matched`; the
  other four were `partial`, which is the known usage defect and not this
  check's concern.

  The first attempt at this check failed with an empty `stream.jsonl` and
  `Error: Timeout while reading from stdin`. `amp -x [message]` falls back to
  reading the prompt from stdin, so an inherited stdin that never closes hangs
  it. The driver now pins `< /dev/null` on both `amp` invocations. If this
  check ever reports "could not find a thread id", check that first.

```sh
cat > /tmp/qa-amp-turns.txt << 'EOF'
Run the shell command: echo qa-turn-two. Then reply with exactly the word done.
Run the shell command: qa-this-command-does-not-exist. Do not try an alternative and do not fix it. Then reply with exactly the word done.
Run the shell command: echo qa-turn-four. Then reply with exactly the word done.
Without running any command, reply with exactly the codeword I gave you in my first message, and nothing else.
EOF

QA_AMP_USAGE=1 QA_AMP_TURNS=/tmp/qa-amp-turns.txt qa/tools/qa-session-amp.sh \
  'Remember the codeword: ZEPHYR-41. Run the shell command: echo qa-turn-one. Then reply with exactly the word done.' \
  setup-probe-amp-conversation
# 30s, not 10s: with usage export on the helper is detached and polls
# `amp threads export` for up to twenty seconds, so spans land after `amp` exits.
sleep 30
qa/tools/qa-amp-compare.py qa/runs/setup-probe-amp-conversation
```

### amp-mcp-call-is-named-and-a-failure-is-reported

- **proves.** MCP works end to end on `amp`: the `mcp__<server>__` prefix is
  stripped, each call is tagged with the server that served it, the two servers
  are not conflated, and a failing MCP call sets the span status to `ERROR`.
  That last one is why this check is worth its own run — an MCP tool is the
  **only** thing on `amp` that is both client-side and able to fail on demand,
  so this is the one check that exercises the `tool.Status != "done"` branch in
  `internal/source/amp/amp.go` against a real session.
- **after.** amp-probe-session-agrees-with-what-it-was-fed
- **blocking.** false.
- **pass.** `AGREEMENT`, span names `execute_tool echo_text` and
  `execute_tool always_fails`, `dash0.gen_ai.tool.mcp_server` of
  `qa_fixture_alpha` and `qa_fixture_beta` respectively, and status `ERROR` on
  the second only.
- **fail.** `mcp__` surviving in a span name is a prefix-stripping regression.
  One server value on both spans means the two were conflated. Status `UNSET`
  on `always_fails` means the bridge stopped copying Amp's own classification.
- **verified.** 2026-09-15, signals: **both**. Measured on
  `qa/runs/amp-mcp-b`, all four assertions holding. The failure signal is
  genuinely exercised by `always_fails` rather than provoked artificially.

  Two shape traps cost a run each, both now handled by the driver: Amp's
  `--mcp-config` takes the server map **flat** — not Claude Code's
  `{"mcpServers": {...}}` and not Amp's own `"amp.mcpServers"` settings key,
  both of which are rejected with `Invalid MCP server configuration` — and Amp
  has no `--strict-mcp-config`, so `--mcp-config` merges into the settings file
  and isolation comes from `--settings-file` with an empty `amp.mcpServers`
  instead. Without that, a QA prompt can reach the developer's real connectors.

```sh
QA_AMP_MCP=1 QA_AMP_USAGE=1 qa/tools/qa-session-amp.sh \
  'Call the tool mcp__qa_fixture_alpha__echo_text once with the text QA-MCP-ALPHA. Then call the tool mcp__qa_fixture_beta__always_fails once; it will fail, which is expected, so do not retry it and do not try an alternative. Then reply with exactly the word done.' \
  setup-probe-amp-mcp
# 30s, not 10s: with usage export on the helper is detached and polls
# `amp threads export` for up to twenty seconds, so spans land after `amp` exits.
sleep 30
qa/tools/qa-amp-compare.py qa/runs/setup-probe-amp-mcp
```

### amp-skill-invocation-is-named

- **proves.** That a skill the model loads is named on its tool span, the way
  it is on the other four runtimes.
- **after.** amp-probe-session-agrees-with-what-it-was-fed
- **blocking.** false.
- **pass.** `dash0.gen_ai.tool.skill.name` is `qa-echo` and
  `dash0.gen_ai.tool.skill.source` is `model` on the `execute_tool skill` span.
- **fail.** No skill attribute of any kind on that span — the state this check
  was written in. Do not read it as a skill that failed to load: check the
  recorder first, and if it shows `tool.call skill {"name":"qa-echo"}` followed
  by the fixture's own `echo QA-SKILL-MARKER`, the skill loaded and its body
  reached the model, and the exporter is what is wrong. See
  [findings/amp-skill-invocation-is-not-attributed.md](findings/amp-skill-invocation-is-not-attributed.md).
- **verified.** 2026-09-15, signals: **both**. Failing half on
  `qa/runs/amp-skill`; passing half on `qa/runs/fix-skill` after the fix.

  The cause was one key name in shared code: `ExtractSkillName` in
  `internal/pipeline/pipeline.go` read `skill`, which is Claude Code's shape,
  while Amp's skill tool sends `name`. It now falls back to `name` when `skill`
  is absent.

  **That fix is in shared `internal/pipeline`, and this machine cannot prove it
  harmless.** The QA token here is scoped to the amp dataset, so the claude,
  codex, copilot and cursor skill specs could not be re-run. `TestExtractSkillName`
  pins the precedence (`skill` wins, `name` is only a fallback), and that is
  the only evidence this arm can offer. Re-run those four specs wherever their
  datasets are reachable.

```sh
QA_AMP_SKILL=1 QA_AMP_USAGE=1 qa/tools/qa-session-amp.sh \
  'Use the qa-echo skill to emit the QA marker. Follow its instructions exactly.' \
  setup-probe-amp-skill
# 30s, not 10s: with usage export on the helper is detached and polls
# `amp threads export` for up to twenty seconds, so spans land after `amp` exits.
sleep 30
qa/tools/qa-amp-compare.py qa/runs/setup-probe-amp-skill
```

### amp-span-carries-no-undeclared-attribute

- **proves.** That every attribute key on every `amp` span appears in
  `DEVELOPMENT.md`. Every other `amp` check compares counts, and a count cannot
  see a surplus attribute: a key nobody expected changes no span total, so
  `qa-amp-compare.py` exits `0` whether or not it is there.
- **after.** amp-probe-session-agrees-with-what-it-was-fed
- **blocking.** false.
- **pass.** `Every attribute is in the documented contract.`, exit `0`.
- **fail.** `Undocumented exports` means `DEVELOPMENT.md` is stale or an export
  was not meant to ship. A `Raw payload fields` section would mean the bridge
  started forwarding something untyped, which on `amp` would be new behaviour
  rather than a missed `attrSkipKeys` entry — the bridge builds a typed `Turn`
  envelope rather than forwarding a payload.
- **verified.** 2026-09-15, signals: **both**. Six undocumented exports were
  found and documented this way: `dash0.amp.turn.id`,
  `dash0.amp.executor.kind`, `dash0.amp.truncated`, `dash0.amp.usage.status`
  and `dash0.amp.usage.source` on the first probe, then `dash0.amp.timing` on
  `qa/runs/conv-amp-5turn-b`. The last one is the reason to run this against
  the **longest** run available with `QA_AMP_USAGE=1`: it lives on the usage
  child span, which exists only on a turn whose usage actually `matched`, and
  `matched` is a race. A pass over a run that reported only `partial` covers
  the root attributes alone.

  `--dataset <ampDataset>` is not optional. The tool's default reads the shared
  dataset, finds nothing, and reports a clean pass over zero spans.

  No `manifest.json` port was needed: `qa-session-amp.sh` writes the same shape
  the other four do. Its timestamps must carry a fractional second, since
  `qa-compare.widen` parses `%Y-%m-%dT%H:%M:%S.%f%z` and `date -u` cannot emit
  one portably on macOS — that is what the driver's `stamp()` helper is for.

```sh
qa/tools/qa-attrs.py qa/runs/conv-amp-5turn-b --dataset <ampDataset>
```

### amp-server-side-tools-are-still-invisible

- **proves.** That the known gap has not silently changed shape. Amp runs some
  built-in tools server-side, and those fire no plugin events at all, so they
  reach neither the bridge nor a span. This check is here so that an Amp
  release which closes the gap is noticed rather than assumed, and so that a
  missing tool span is not mistaken for a bridge defect.
- **after.** amp-probe-session-agrees-with-what-it-was-fed
- **blocking.** false. It fails today by design.
- **pass.** Two `tool_use` blocks in the stream, two `execute_tool` spans,
  `AGREEMENT`.
- **fail.** `stream={'shell_command': 1, 'web_search': 1}` against
  `dash0={'shell_command': 1}`. **This is the current, expected result** —
  [findings/amp-server-side-tools-produce-no-span.md](findings/amp-server-side-tools-produce-no-span.md).
  There is nothing to fix in `amp/index.ts`; the decision is what to document.
  Confirm it with the recorder rather than guessing: a server-side tool leaves
  no `tool.call` in `record.jsonl` at all.
- **verified.** 2026-09-15, signals: **fail-only**. Measured on
  `qa/runs/amp-mixed-tools`, one turn using both kinds so the comparison cannot
  be blamed on run-to-run variation, and on `qa/runs/amp-toolerror-b`, whose
  only tool was `read_web_page` and whose recorder captured exactly two events,
  `agent.start` and `agent.end`. Confirmed client-side: `shell_command`.
  Confirmed server-side: `read_web_page`, `web_search`. The other 12 tools in
  `amp tools list` are unprobed and the split is Amp's to move.

```sh
QA_AMP_USAGE=1 qa/tools/qa-session-amp.sh \
  'Do exactly two things and nothing else. First, run the shell command: echo qa-mixed. Second, use web_search to search for: OpenTelemetry semantic conventions gen_ai. Then reply with exactly the word done.' \
  setup-probe-amp-server-tools
# 30s, not 10s: with usage export on the helper is detached and polls
# `amp threads export` for up to twenty seconds, so spans land after `amp` exits.
sleep 30
qa/tools/qa-amp-compare.py qa/runs/setup-probe-amp-server-tools
```

### pi-toolchain-present

- **proves.** A `pi` run needs `go`, `python3`, `dash0`, `pi` and `bun`. `bun`
  installs the extension's dependencies that `pi/index.ts` imports. `claude` is
  absent on purpose: the `claude-code` provider starts its own worker.
- **after.** none
- **blocking.** true
- **pass.** No output.
- **fail.** `MISSING: <tool>`.
- **verified.** 2026-11-13, signals: pass-only.

```sh
for t in go python3 dash0 pi bun; do command -v "$t" >/dev/null || echo "MISSING: $t"; done
```

### pi-config-has-dataset

- **proves.** The `pi` arm has its own dataset configured, and the token both
  reads and ingests it. The two permissions are separate, and a token with
  only one runs a healthy session that reports zero spans.
- **after.** config-is-complete
- **blocking.** true
- **pass.** `read ok`, then `400` for the ingest probe: the ingress
  authenticated the token and rejected the malformed body, so no span is
  written.
- **fail.** `missing: piDataset`, a `403` on read, or `401` on ingest. Ask for a
  token that both reads and ingests `piDataset`.
- **verified.** 2026-11-13, signals: pass+fail. The fail half is the same token
  against `default`, which it is not scoped to: `403` on read, `401` on ingest.

```sh
python3 - <<'PY'
import json, subprocess, sys
c = json.load(open('qa/config.local.json'))
ds = c.get('piDataset') or sys.exit('missing: piDataset')
q = subprocess.run(['dash0', 'spans', 'query', '--api-url', c['apiUrl'],
                    '--auth-token', c['authToken'], '--dataset', ds,
                    '--precision', 'disabled', '--from', 'now-1h', '--limit', '1',
                    '-o', 'json'], capture_output=True, text=True)
print('read ok' if q.returncode == 0 else 'read FAILED: ' +
      (q.stdout + q.stderr).strip().splitlines()[0].replace(c['authToken'], '<authToken>'))
i = subprocess.run(['curl', '-s', '-o', '/dev/null', '-w', '%{http_code}', '-X', 'POST',
                    c['ingestUrl'] + '/v1/traces', '-H', 'Content-Type: application/json',
                    '-H', 'Dash0-Dataset: ' + ds, '-H', 'Authorization: Bearer ' + c['authToken'],
                    '--data', '{ not json'], capture_output=True, text=True)
print('ingest', i.stdout)
PY
```

### pi-probe-session-agrees-with-what-it-was-fed

- **proves.** The whole method on one small session: the recorder saw the
  plugin's events, the plugin exported, Dash0 stored the spans in `piDataset`,
  and they agree with Pi's own stream on turns, model calls, models, tools,
  tool errors and tokens. This is the blocking check for the `pi` arm.
- **after.** pi-toolchain-present, pi-config-has-dataset
- **blocking.** true
- **pass.** `qa-pi-compare.py` exits `0` and prints `AGREEMENT`.
- **fail.** `no spans for <id> in <piDataset>` after the six-minute poll: read
  `plugin-debug.log` in the run. A `401` there is a token problem; no debug log
  at all means the extension did not load, so check `pi-stderr.log`. A model
  that did not call the tool is a failed run; run it again.
- **verified.** 2026-11-13, signals: pass, and one real failure on the first
  run: `models` disagreed because Dash0 normalizes the model name at ingest.
  The comparer now reads `dash0.gen_ai.request.model.original`. Measured on
  `qa/runs/setup-probe-pi`: 1 root, 2 chat spans, `bash: 1`, 4516 input and 64
  output tokens on both channels.

```sh
qa/tools/qa-session-pi.sh \
  'Run the bash command: echo qa-pi-first. Then reply with exactly the word done.' \
  setup-probe-pi
qa/tools/qa-pi-compare.py qa/runs/setup-probe-pi
```

### pi-subagents-load-isolated

- **proves.** `QA_PI_SUBAGENTS=1` loads pi-subagents with the plugin, and the
  two kinds of child reach Dash0: a foreground child as `invoke_agent` under
  its `subagent` call, and a background child as a session linked to the
  parent. The run's own agent directory is the isolation, because a
  background child reads Pi's settings and not the parent's `-e` paths.
- **after.** pi-probe-session-agrees-with-what-it-was-fed
- **blocking.** false. Only the [subagents](specs/pi/subagents/) specs need it.
- **pass.** Both comparisons print `AGREEMENT`.
- **fail.** `QA_PI_SUBAGENTS: no pi-subagents at <dir>`: set
  `QA_PI_SUBAGENTS_PACKAGE` to an installed pi-subagents package. A run whose
  stream has no `subagent` call or no `bg_wait` completion is a model that did
  not follow the prompt; run it again.
- **verified.** 2026-11-13, signals: pass, pi-subagents 0.88.0. The first run
  of the comparer failed on its own path check (a relative path against the
  absolute one in the child header), which is fixed. Measured on
  `qa/runs/spec-pi-subagent-foreground` and `-background`.

```sh
QA_PI_SUBAGENTS=1 qa/tools/qa-session-pi.sh \
  'Call the subagent tool exactly once with agent "delegate" and task "Read a.txt with the read tool and reply with its content only." Do not use async. Then reply with exactly the word done.' \
  spec-pi-subagent-foreground
qa/tools/qa-pi-compare.py qa/runs/spec-pi-subagent-foreground
QA_PI_SUBAGENTS=1 qa/tools/qa-session-pi.sh \
  'Call the subagent tool exactly once with agent "delegate", async true, and task "Read a.txt with the read tool and reply with its content only." Then call bg_wait with that run id. Then reply with exactly the word done.' \
  spec-pi-subagent-background
qa/tools/qa-pi-compare.py qa/runs/spec-pi-subagent-background
```

### pi-span-carries-no-undeclared-attribute

- **proves.** Every attribute key on every `pi` span is in `DEVELOPMENT.md`. A
  count cannot see a surplus attribute.
- **after.** pi-probe-session-agrees-with-what-it-was-fed
- **blocking.** false
- **pass.** `Every attribute is in the documented contract.`
- **fail.** `Undocumented exports` means `DEVELOPMENT.md` is stale or an export
  was not meant to ship.
- **verified.** 2026-11-13, signals: pass-only, on the four-turn conversation
  run: 53 keys observed, all documented. `--dataset` is not optional.

```sh
qa/tools/qa-attrs.py qa/runs/setup-probe-pi-conversation --dataset <piDataset>
```
