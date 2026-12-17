# Devin integration

This plugin exports Devin prompts, completed tool calls, and turns as OTLP/HTTP
JSON traces. It uses Devin's command hooks, which Devin documents for CLI,
Desktop, and cloud sessions. The adapter does not poll the Devin API or require
a Devin API key to export telemetry.

**Not released yet.** The checked-in version matches the other integrations,
but existing releases do not contain `devin-on-event`. Use the local build below
until a coordinated release includes it. Linux CLI canaries delivered redacted
traces to Dash0 for repeated tools, MCP success and failure, and no-tool turns.
Rejected telemetry did not block the CLI. Desktop, cloud, native macOS/Windows
installation, live concurrency, and interruption still need validation.

## Install

After the first release containing the Devin helper:

```bash
devin plugins install 'dash0hq/dash0-agent-plugin#devin'
```

This installs in your personal Devin scope and syncs to cloud sessions. Use
`--local` for one machine. Install the **`devin` subdirectory**, not the repository
root, so Devin does not discover another runtime's files or repository guidance.
Plugin management requires Devin login.

The hook registration invokes Bash explicitly. Linux and macOS already provide
it; Windows needs Git for Windows with `bash` on PATH. Run the Windows install
command from Git Bash. The Go helper builds for Linux, macOS, and Windows on
amd64 and arm64. Native Windows and macOS execution has not been validated as
part of this integration. `devin-on-event.ps1` is also available for manually
configured PowerShell hooks; it is not used by the shipped registration.

For a cloud organization, use **Customize → Plugins → Add plugin → From
repository**, select `dash0hq/dash0-agent-plugin`, and set the subdirectory to
`devin`. Installing at organization scope affects new sessions for the whole
organization. Keep the install personal until live validation is complete.

Start a new session after installing or changing plugin configuration. `/hooks`
in the CLI lists loaded hooks. Expect `SessionStart`, `UserPromptSubmit`,
`PostToolUse`, and `Stop`, each with one Dash0 command.

## Configure

Use `.devin/dash0-agent-plugin.local.md` in the project or
`~/.devin/dash0-agent-plugin.local.md` for all projects:

```yaml
---
otlp_url: "https://ingress.<region>.aws.dash0.com"
auth_token: "your-dash0-auth-token"
dataset: "default"
team_name: "platform"
omit_io: true
---
```

Protect the file with `chmod 600` on POSIX or a user-only Windows ACL. Do not
commit credentials. This is the plugin's configuration, separate from Devin's
own `~/.config/devin/config.json` or `%APPDATA%\devin\config.json`.

The shared configuration rules apply:

- Ordinary options resolve from `DEVIN_PLUGIN_OPTION_<KEY>`, then the selected
  Markdown file, then `DASH0_<KEY>`. The project file takes priority over the
  home file; the files are not merged.
- Authentication resolves from a configured macOS keychain entry, then
  `DEVIN_PLUGIN_OPTION_AUTH_TOKEN`, then the file's `auth_token`.
  `DASH0_AUTH_TOKEN` is deliberately ignored.
- `enabled: false` in the selected file disables telemetry. An absent endpoint
  disables export unless `debug: true` is set.
- `omit_io` defaults to `true`. Prompts, responses, tool arguments, results,
  and tool error text are redacted before disk storage and export. Unknown
  payload fields are dropped. With `omit_io: false`, exported prompts, responses,
  tool arguments, and results use the shared 16 KB limit. Tool error text is
  not truncated in span status or `exception.message`. Unfinished turns can
  retain untruncated content on disk.
- `omit_user_info`, `omit_identity_fallback`, `agent_name`, `team_name`,
  `dataset`, `debug`, and `debug_file` use the shared harness accessors.
  Identity comes from local git or the OS, not the Devin account. On cloud VMs
  that can identify the VM account rather than the person who started Devin;
  set `omit_identity_fallback: true` to suppress OS-account fallback.

For cloud hooks, use a managed plugin entry with a Devin secret reference:

```json
{
  "requiredPlugins": [
    {
      "source": "git-subdir",
      "url": "https://github.com/dash0hq/dash0-agent-plugin.git",
      "path": "devin",
      "env": {
        "DEVIN_PLUGIN_OPTION_OTLP_URL": "https://ingress.<region>.aws.dash0.com",
        "DEVIN_PLUGIN_OPTION_AUTH_TOKEN": "secret:org:DASH0_AUTH_TOKEN",
        "DEVIN_PLUGIN_OPTION_DATASET": "default",
        "DEVIN_PLUGIN_OPTION_TEAM_NAME": "platform",
        "DEVIN_PLUGIN_OPTION_OMIT_IDENTITY_FALLBACK": "true"
      }
    }
  ]
}
```

Create the referenced secret in Devin first. Do not paste the token into the
manifest. The VM needs network access to GitHub release downloads and the Dash0
ingress. The helper verifies release checksums before execution.

## Telemetry and limits

| Signal | Exported behavior |
| --- | --- |
| Turn | `chat` root from `UserPromptSubmit` to the first observed `Stop` |
| Conversation | Original `session_id` as `gen_ai.conversation.id` |
| Turn correlation | `dash0.devin.prompt.id`; overlapping prompt IDs keep separate traces |
| Agent identity | `service.name` and `gen_ai.harness.name` default to `devin` |
| Tool | One `execute_tool` child per `PostToolUse`, including identical concurrent calls |
| Tool failure | `tool_response.success: false` sets span status Error; error text follows `omit_io` |
| MCP | `mcp__server__tool` becomes tool `tool` with `dash0.gen_ai.tool.mcp_server=server` |
| Tool timing | Zero-duration observation at hook receipt, marked `dash0.devin.tool.timing=observation` |
| Content | Prompt, tool input/output, and `last_assistant_message` when supplied; redacted by default |
| Metadata | Shared repository, team, identity, PR/issue/commit extraction; `exec` command family |
| Tokens, cost, model, provider | Not reported by these hooks; omitted, never filled with zero or guessed |
| Sub-agents | Spawn/read tools are ordinary tools; no reconstructed child-agent tree |

The adapter does not consume tool-call IDs or measure tool duration. CLI
3000.17.20 supplied `tool_use_id` in the live canary, but the adapter drops that
field and emits independent PostToolUse observations. It does not pair hooks by
name or arguments, because identical or parallel calls make that ambiguous.
A span's generated ID is not a Devin call ID.

Tool failure follows Devin's boolean, not the shell exit code. In CLI 3000.17.20,
`false` returned exit code 1 with `success: true`, so its span had no Error status.
An MCP protocol error returned `success: false` and produced an Error span.

Stop means Devin wants to stop, not proof that every other Stop hook allowed it.
If another hook continues the same prompt, this integration has already closed
that turn. Tool events after Stop, or before a captured prompt, are dropped.
Interrupted sessions with no Stop have no completed root. Unknown event types
and tool responses lacking a boolean `success` are ignored.

Devin's native CLI OTel export separately provides model/token events as logs
and metrics. This plugin does **not** consume those events. Configuring native
OTel is a separate integration with different privacy defaults; it does not add
usage to these traces. SDK tracing is another supported Devin route, but only
for sessions connected through the SDK.

Telemetry is best effort. Hooks write no decisions or model context to stdout
and exit zero on telemetry errors. The shared exporter retries transient
failures but has no durable delivery queue. A per-turn cross-process lock has
a fifteen-second acquisition budget, allowing one preceding export's two
five-second attempts and retry delay to finish. An overlapping hook may therefore
wait up to fifteen seconds before it processes its event. Longer contention can
still drop hooks rather than run them without synchronization. A killed helper
can leave a lock, suppressing later events for that prompt until it is removed.

State and cached binaries live under `DEVIN_PLUGIN_DATA`, then
`DASH0_PLUGIN_DATA`, then `${XDG_STATE_HOME:-~/.local/state}/dash0-agent-plugin/devin`.
Completed turns remove their scratch logs without needing SessionEnd, which
cloud sessions do not send. Interrupted turns and orphaned locks remain; remove
`turns/` and `locks/` only when no Devin sessions are active. This does not
remove the cached binaries in `bin/`.

## Build and test before release

From the repository root, in Bash:

```bash
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
EXT=""
case "$OS" in mingw*|msys*|cygwin*) OS=windows; EXT=.exe ;; esac
ARCH=$(uname -m)
case "$ARCH" in x86_64) ARCH=amd64 ;; aarch64) ARCH=arm64 ;; esac
VERSION=$(sed -n 's/^VERSION="\(.*\)"/\1/p' devin/devin-on-event.sh)
BASE="${DEVIN_PLUGIN_DATA:-${DASH0_PLUGIN_DATA:-${XDG_STATE_HOME:-$HOME/.local/state}/dash0-agent-plugin/devin}}"
go build -o "$BASE/bin/devin-on-event-$VERSION-$OS-$ARCH$EXT" ./cmd/devin-on-event
devin plugins install --local ./devin
```

Configure the plugin as above and start a new Devin session. This sideloads the
working-tree helper into the exact cache path the bootstrap reads. It does not
publish anything or work for cloud VMs. Rebuild after changing Go code.

The credential-free test runs the commands in `hooks.json`, passes JSON through
the real bootstrap into a fresh helper process for each event, and checks the
OTLP receiver. It covers concurrent calls, privacy opt-in/defaults, configuration
precedence, disablement, duplicate Stop, malformed input, and an offline receiver:

```bash
go test -race ./internal/source/devin ./cmd/devin-on-event
go test -race -tags=e2e -run '^TestE2EDevinPluginHooks$' -v ./test/e2e
make ci
```

The Linux canary used CLI 3000.17.20 and a local source install. One session
and a resumed turn each ran one `echo` command. Devin's ATIF export and captured
hooks agreed with four stored spans: two turn roots and two correctly
parented tool children, with distinct prompt IDs and traces. Prompt, response,
arguments, and results were redacted; completed turn state and locks were gone.

Select a model available to the account; a model appearing in
`devin models list` does not prove that the account can run it.

An additional three-turn Linux run on the same CLI version exercised two identical
shell calls, a nonzero shell exit, successful and failing MCP fixture calls, and a
resumed no-tool turn. The independent ATIF export and hook recorder agreed with
seven stored spans: two roots and five tools, including one redacted MCP Error.
The third turn used an invalid ingestion credential: all export requests returned
401, no spans from that turn were stored, and the CLI still completed its tool and
answer with exit code zero. All three turns removed their state and locks.

A local slow-receiver regression reproduced a missing root when Stop overlapped a
three-second tool export. Extending the lock wait from two to fifteen seconds
preserved both spans and cleaned the state in three consecutive packaged test runs.
The live hook recordings were also replayed through the updated helper to a local
receiver. The lock-wait change has not been exercised by a new live CLI session.

Live overlapping hooks, interruptions, Desktop, cloud, and native macOS/Windows
installation remain pending. Local receiver tests and recorded-hook replay do not
certify those paths. These canaries use a source-built helper, not a released asset.

## Remove

Use `devin plugins remove dash0-agent-plugin`, or add `--local` for a local
install. Organization installs are removed from Customize by an administrator.
Start a new session afterwards. Remove the plugin configuration and its state
directory separately if you no longer need them; do not remove other agents'
state when `DASH0_PLUGIN_DATA` is shared.

## Upstream contracts

- [Command hooks](https://docs.devin.ai/cli/extensibility/hooks/overview)
- [Lifecycle payloads](https://docs.devin.ai/cli/extensibility/hooks/lifecycle-hooks)
- [Plugin layout and installation](https://docs.devin.ai/cli/extensibility/plugins/overview)
- [Cloud plugin environment and secret references](https://docs.devin.ai/product-guides/plugins#plugin-environment-variables)
- [CLI changelog](https://docs.devin.ai/cli/changelog/stable), including
  `DEVIN_PLUGIN_ROOT` and `last_assistant_message` in Stop hooks
- [Native CLI OTel](https://docs.devin.ai/cli/reference/otel)
- [SDK tracing](https://docs.devin.ai/sdk/guides/tracing)
