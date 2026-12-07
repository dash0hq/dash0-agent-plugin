# Grok Build (formerly Cursor) source — developer reference

This directory holds everything shipped to the Grok Build desktop app (formerly Cursor) — the bootstrap wrapper
(`grok-build-on-event.sh`), the hook registration template (`hooks.json`),
and skills. It is the developer reference: how to build, sideload local changes,
and cut releases.

End-user install / configure / uninstall docs live in
[.cursor-plugin/README.md](../.cursor-plugin/README.md).

Grok Build was called Cursor until 30 Nov 2026. Everything this repository
names is now `grok-build`, including the telemetry value. The paths and
variables the desktop app defines keep their Cursor names: `~/.cursor/`,
`.cursor-plugin/plugin.json`, and the `CURSOR_*` environment variables. The
plugin's own variables are now `GROK_BUILD_PLUGIN_OPTION_*` and
`GROK_BUILD_PLUGIN_DATA`; the binary still reads the `CURSOR_PLUGIN_*` names
when the new one is unset. The installer replaces hook entries and files left
by a pre-rename install.

The `grok` CLI is a separate product. It reads `~/.cursor/hooks.json` but runs
none of its entries unless `[features] cursor_hook_entries` is on, so this
integration does not cover it.

## Install layout (hybrid)

The `install-grok-build.sh` script lays the plugin down at `~/.cursor/plugins/local/dash0-agent-plugin/`, which Grok Build scans on startup:

```
~/.cursor/plugins/local/dash0-agent-plugin/
├── .cursor-plugin/plugin.json          (manifest — declares skills, no hooks)
├── grok-build/hooks.json                   (installer template — see below)
├── grok-build/skills/dash0-configure/…     (shipped skills)
└── grok-build/grok-build-on-event.sh           (bootstrap wrapper Grok Build invokes)
```

**Hooks are registered in `~/.cursor/hooks.json`, not in the plugin manifest.** Grok Build 3.9.x loads the local plugin (making the name + skills surface in the UI with a "local plugin" label) but silently ignores any `hooks` field in the manifest — verified with a probe plugin whose only hook was a `printf … >> /tmp/probe.log` script; no invocation was ever recorded despite `[pluginsSubsystem] loadUserLocalPlugin` log lines confirming the manifest loaded. Hooks fire only from `~/.cursor/hooks.json` (user scope) and `<project>/.cursor/hooks.json` (project scope).

`install-grok-build.sh` therefore reads `grok-build/hooks.json` (source of truth for which events the plugin listens to), translates each `./grok-build/grok-build-on-event.sh` command to `$HOME/.cursor/plugins/local/dash0-agent-plugin/grok-build/grok-build-on-event.sh` (Grok Build expands `$HOME` at invocation time), and merges the entries into `~/.cursor/hooks.json` — preserving any non-Dash0 hooks already there. `uninstall-grok-build.sh` uses the reverse strip: remove entries whose `command` contains `grok-build-on-event.sh`, delete the file if it ends up with no hooks, else write the reduced JSON back.

Both scripts require `jq` for reliable JSON manipulation.

Two other Grok Build (then Cursor 3.9) quirks worth remembering:
- The `~/.cursor/plugins/local/` sub-directory is required. A plugin dropped one level higher at `~/.cursor/plugins/<name>/` is silently ignored (that path is reserved for Grok Build's own Marketplace-managed installs).
- No trust/enable dialog is required on first load — headless / `curl | bash` install stays fully non-interactive.

## Build

For your current platform:

```bash
go build ./cmd/grok-build-on-event
```

Cross-compile the full release matrix (matches `.goreleaser.yaml`):

```bash
for OS in darwin linux; do
  for ARCH in amd64 arm64; do
    GOOS=$OS GOARCH=$ARCH CGO_ENABLED=0 go build \
      -ldflags="-s -w -X github.com/dash0hq/dash0-agent-plugin/internal/version.Version=dev" \
      -o dist/grok-build-on-event-${OS}-${ARCH} \
      ./cmd/grok-build-on-event
  done
done
```

Run unit tests (grok-build adapter + everything else):

```bash
go test ./...
```

## Package

GoReleaser builds every runtime's binaries from one tag; `.goreleaser.yaml` is
the list. See [DEVELOPMENT.md](../DEVELOPMENT.md#releasing) for the flow.

`DASH0_VERSION` pins a release: `install-grok-build.sh` reads it when resolving what
to install, and `grok-build-on-event.sh` reads it at runtime to override the version
it was installed with. Only the bootstrap validates it — see
[DEVELOPMENT.md](../DEVELOPMENT.md#releasing) for what the installer does not.

## Install in a local Grok Build instance

Replicates what `install-grok-build.sh` does, but sideloads a locally-built
binary instead of downloading from a release. Use this to test changes
without tagging.

**1. Build the binary at the path the bootstrap script expects:**

```bash
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
VERSION=$(grep '^VERSION=' grok-build/grok-build-on-event.sh | cut -d'"' -f2)
BIN_DIR="$HOME/.local/state/dash0-agent-plugin/grok-build/bin"
mkdir -p "$BIN_DIR"
go build -o "$BIN_DIR/grok-build-on-event-${VERSION}-${OS}-${ARCH}" \
  ./cmd/grok-build-on-event
```

**2. Symlink the repo into Grok Build's local-plugins scan directory (surfaces the plugin manifest + skills in Grok Build's UI):**

```bash
mkdir -p ~/.cursor/plugins/local
ln -sfn "$PWD" ~/.cursor/plugins/local/dash0-agent-plugin
```

**3. Merge the plugin's hooks into `~/.cursor/hooks.json`.** Grok Build 3.9.x does
not fire hooks from local-plugin manifests, so hooks must live in the global
`~/.cursor/hooks.json` file. Same shape as the install-grok-build.sh merge, done
by hand for sideload:

```bash
jq --arg cmd '$HOME/.cursor/plugins/local/dash0-agent-plugin/grok-build/grok-build-on-event.sh' \
   '{version: (.version // 1), hooks: (.hooks | map_values(map(.command = $cmd)))}' \
   grok-build/hooks.json > ~/.cursor/hooks.json
```

Replace the `>` with the merge invocation from `install-grok-build.sh` if you
already have hooks in `~/.cursor/hooks.json` you want to keep.

**4. Write a config file** at `~/.cursor/dash0-agent-plugin.local.md`:

```yaml
---
otlp_url: "https://ingress.<region>.aws.dash0.com"
auth_token: "your-dash0-auth-token"
dataset: "default"
agent_name: "grok-build"
omit_io: false
# For local debugging — every emitted span is also appended to this file:
# debug: true
# debug_file: /tmp/dash0-grok-build-debug.log
---
```

```bash
chmod 600 ~/.cursor/dash0-agent-plugin.local.md
```

**5. Quit and relaunch Grok Build** (Cmd+Q on macOS) — Grok Build reads
`~/.cursor/hooks.json` at startup. Subsequent rebuilds (step 1) take effect
on the next hook fire without another restart, since the bootstrap script
`exec`'s a fresh binary each time. Changes to the hook event list
(`grok-build/hooks.json`) require re-running step 3 and restarting.

To tear down the sideload:

```bash
rm ~/.cursor/plugins/local/dash0-agent-plugin
rm ~/.cursor/hooks.json                                # or edit to drop Dash0 entries
rm ~/.cursor/dash0-agent-plugin.local.md
rm -rf ~/.local/state/dash0-agent-plugin/grok-build
```

## Verify

With `debug: true` set in the config, every emitted span lands in the debug
file as one `[dash0:trace] {...}` line. In another terminal:

```bash
tail -F /tmp/dash0-grok-build-debug.log
```

Run a prompt that uses at least one tool. You should see:

- one `execute_tool <Name>` span per tool call
- one `chat default` span at turn end carrying `gen_ai.usage.input_tokens`,
  `output_tokens`, and `cache_read.input_tokens`
- the same `traceId` on every span in the turn
- the tool span's `parentSpanId` matching the chat span's `spanId`

## Switch to capture mode

To collect new fixture payloads instead of emitting spans, swap in the
capture `hooks.json` — see [`test/capture/grok-build/README.md`](../test/capture/grok-build/README.md).

## Uninstall

Use the top-level uninstaller — it handles both the current native-plugin
layout and any pre-0.1.17 shell-installer leftovers:

```bash
./uninstall-grok-build.sh --yes
```

Or from a source checkout:

```bash
bash uninstall-grok-build.sh --yes
```
