# Dash0 Agent Plugin

Connect your coding agent to [Dash0](https://dash0.com) for deep insight into how it's used — prompts and responses, tool calls, MCP calls, sub-agent activity, and token consumption — emitted as OpenTelemetry traces.

Trace through a session, see what each turn cost, find where the agent got stuck, and join agent activity with the systems it touches.

## Setup

Check out our documentation for setting up and configuring the Dash0 Agent Plugin: [Set Up AI SDLC Insights](https://www.dash0.com/docs/dash0/darkplane/insights/setup)

## Supported runtimes

- **Claude Code** — installation, configuration, and usage in [`.claude-plugin/README.md`](./.claude-plugin/README.md).
- **Cursor** — installation, configuration, and usage in [`.cursor-plugin/README.md`](./.cursor-plugin/README.md).
- **OpenAI Codex** — installation, configuration, and usage in [`.codex-plugin/README.md`](./.codex-plugin/README.md).
- **GitHub Copilot CLI** — installation, configuration, and usage in [`.github/plugin/README.md`](./.github/plugin/README.md).
- **OpenCode V2** — installation, configuration, and usage in [`opencode-v2/README.md`](./opencode-v2/README.md).
- **GitHub Copilot app** — installation, configuration, and usage in [`copilot-app/README.md`](./copilot-app/README.md).
- **Amp / ampcode CLI and Orbs** — native plugin, installed through an Amp plugin repository (which reaches Orbs too) or scripted onto one machine (`install-amp.sh`, `install-amp.ps1`), and per-model usage in [`amp/README.md`](./amp/README.md). Completed-turn telemetry; export-based usage is on by default, is partial, and uses an unstable Amp export schema.
- **Pi** — native extension, installed with `pi install npm:@dash0/agent-plugin-pi`, in [`pi/README.md`](./pi/README.md). Completed-turn telemetry with per-call tokens, and pi-subagents children.
- **Devin** — unreleased command-hook integration for the documented CLI, Desktop, and cloud plugin contracts in [`devin/README.md`](./devin/README.md). Turn and tool traces; no token usage or tool duration. Local hook-to-collector tests pass; live Devin validation is pending.

The helpers build for macOS, Linux, and Windows, on `amd64` or `arm64`. The shell-hook integrations use bootstrap scripts; Amp and Pi instead load `amp/index.ts` and `pi/index.ts` as native extensions. Amp invokes its installed helper directly; Pi runs a bootstrap that downloads and caches its helper when the first session starts. On Windows, Claude Code and Devin's shipped hook registration also need [Git for Windows](https://gitforwindows.org/). Devin's native Windows and macOS execution still needs validation.

## Repository layout

This repo ships one shared Go pipeline (`cmd/`, `internal/`) and runtime-specific
plugin surfaces. Each `<runtime>/` holds everything shipped to that runtime. The
hook integrations include a `<runtime>-on-event.sh` bootstrap wrapper; Amp and Pi
contain their native TypeScript extension instead, and Pi a bootstrap for its helper.

| Path | Runtime | Purpose |
|---|---|---|
| `amp/` (`index.ts`, built `amp-on-event` helper), `install-amp.sh` | Amp CLI and Orbs | Native plugin events, bounded completed-turn batches, optional exact-message per-model export usage, installer |
| `claude/` (`.claude-plugin/plugin.json`, `claude-on-event.sh`, `hooks.json`, `commands/`, `skills/`, `tools/`), `.claude-plugin/README.md` | Claude Code | Self-contained plugin folder (manifest, icon, bootstrap wrapper, hook registration, slash commands, configure skill, diagnostic scripts); marketplaces install it as a `git-subdir` source. The root `.claude-plugin/` holds only the user guide |
| `cursor/` (`cursor-on-event.sh`, `hooks.json`, `skills/`), `.cursor-plugin/`, `install-cursor.sh` | Cursor | Bootstrap wrapper, hook registration, configure skill, manifest, installer |
| `codex/` (`codex-on-event.sh`, `hooks.json`), `.codex-plugin/`, `.agents/plugins/marketplace.json`, `install-codex.sh` | OpenAI Codex | Bootstrap wrapper, hook registration, manifest, self-hosted Codex marketplace, installer. Installed via marketplace (`codex plugin add`) or the installer (hooks written to `~/.codex/config.toml`). `.agents/plugins/` is Codex-only — Claude reads `claude/.claude-plugin/`, Cursor its own dir |
| `copilot/` (`copilot-on-event.sh`, `plugin.json`, `hooks.json`, `skills/`), `.github/plugin/marketplace.json` | GitHub Copilot CLI | Self-contained plugin package (bootstrap wrapper, manifest, camelCase hooks, configure skill) + self-hosted Copilot marketplace listing it. Installed via marketplace (`copilot plugin install dash0-agent-plugin@dash0`) or the `:copilot` subpath. `.github/plugin/` is Copilot-only |
| `opencode-v2/` (`index.js`, bootstraps, `skills/`, npm metadata) | OpenCode V2 | V2 `Plugin.define` package, configure skill and persistent event-stream consumer. Installed with `opencode plugin add @dash0/agent-plugin-opencode-v2` (npm, published by the release workflow) or from a cloned path |
| `pi/` (`index.ts`, bootstraps, `skills/`, npm metadata) | Pi | Native extension that sends each settled turn, with its model calls, tools and foreground pi-subagents children, to the helper, plus configure skill. Installed with `pi install npm:@dash0/agent-plugin-pi` (npm, published by the release workflow) or from a cloned path |
| `copilot-app/` (`extension.mjs`, `copilot-app-on-event.sh`, `skills/`) | GitHub Copilot app | Session extension (no manifest) that turns the app's session events into one binary call per turn, plus bootstrap wrapper and configure skill. Installed with `install_extension` pointed at this folder |
| `devin/` (`.devin-plugin/plugin.json`, `hooks.json`, bootstraps) | Devin | Self-contained plugin subdirectory; command hooks feed the shared pipeline with prompt-scoped state |

The dotted directories are fixed by each agent's plugin discovery and cannot move. Keeping every other runtime asset under `amp/`, `claude/`, `cursor/`, `codex/`, `copilot/`, `opencode-v2/`, `copilot-app/`, `pi/`, and `devin/` stops one marketplace from auto-discovering another runtime's components. `scripts/` is repo tooling only (release, version checks, the Docker test harness) — nothing there is shipped to a user.

## Contributing

Start with [DEVELOPMENT.md](DEVELOPMENT.md) for coding conventions, verification
commands and local runtime development. [ARCHITECTURE.md](ARCHITECTURE.md) explains
event flow, package ownership and telemetry contracts.
[AGENTS.md](AGENTS.md) provides the short version for coding agents.

## Releasing

**Actions → Release.** Pick `patch`, `minor` or `major`; the workflow bumps every
file that pins a version, builds, verifies, publishes, and moves `main` last. One
button, no PR.

`dry_run` builds and checks without publishing anything.

Full detail in [DEVELOPMENT.md](./DEVELOPMENT.md#releasing).

## License

Apache-2.0 — see [LICENSE](LICENSE).
