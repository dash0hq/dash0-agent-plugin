#!/usr/bin/env bash
# Grok Build install/config contracts (runnable locally and in CI):
#   - credential delivery (config file + env vars) reaches a real OTLP request
#   - install-grok-build.sh lays out the plugin dir + merges into ~/.cursor/hooks.json (preserving user entries)
#   - uninstall-grok-build.sh strips Dash0 entries, preserves non-Dash0 hooks
# Requires: go, make, jq, python3, curl, bash + network (the install contract
# resolves + downloads the latest grok-build release). No grok-build CLI needed.
set -euo pipefail
# shellcheck source=test/contracts/lib.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

start_mock_otlp   # http://localhost:4319

echo "== Grok Build credential delivery reaches a real OTLP request =="
export DASH0_PLUGIN_DATA=/tmp/grok-build-pdata
VERSION=$(grep '^VERSION=' "$REPO/grok-build/grok-build-on-event.sh" | sed 's/VERSION="//;s/"//')
rm -rf "$DASH0_PLUGIN_DATA"; mkdir -p "$DASH0_PLUGIN_DATA/bin"
make -C "$REPO" build-binary PKG=./cmd/grok-build-on-event OUT="$DASH0_PLUGIN_DATA/bin/grok-build-on-event-${VERSION}-$(os_arch)"

# credentials from ~/.cursor/dash0-agent-plugin.local.md.
export HOME=/tmp/grok-build-home-cfg; rm -rf "$HOME"; mkdir -p "$HOME/.cursor"
cat > "$HOME/.cursor/dash0-agent-plugin.local.md" <<'MD'
---
otlp_url: "http://localhost:4319"
auth_token: "grok-build-cfg-token"
dataset: "grok-build-cfg-ds"
---
MD
# Clean cwd so the repo's own .cursor/ can't shadow the global config.
( cd "$(mktemp -d)" \
  && echo '{"hook_event_name":"sessionStart","session_id":"contract-d1","conversation_id":"contract-d1","model":"default"}' \
     | bash "$REPO/grok-build/grok-build-on-event.sh" )

# credentials from env vars only, no config file present.
export HOME=/tmp/grok-build-home-env; rm -rf "$HOME"; mkdir -p "$HOME/.cursor"
( cd "$(mktemp -d)" \
  && echo '{"hook_event_name":"sessionStart","session_id":"contract-d2","conversation_id":"contract-d2","model":"default"}' \
     | DASH0_OTLP_URL=http://localhost:4319 \
       GROK_BUILD_PLUGIN_OPTION_AUTH_TOKEN=grok-build-env-token \
       DASH0_DATASET=grok-build-env-ds \
       bash "$REPO/grok-build/grok-build-on-event.sh" )

sleep 2
RESULT=$(curl -s http://localhost:4319/requests)
echo "$RESULT" | jq .
fail=0
[ "$(echo "$RESULT" | jq '[.requests[]|select(.auth=="Bearer grok-build-cfg-token")]|length')" -ge 1 ] \
  || { echo "ERROR: grok-build config-file token did not reach the OTLP request"; fail=1; }
[ "$(echo "$RESULT" | jq '[.requests[]|select(.auth=="Bearer grok-build-env-token")]|length')" -ge 1 ] \
  || { echo "ERROR: grok-build env-var token did not reach the OTLP request"; fail=1; }
[ "$fail" -eq 0 ] || exit 1
echo "PASS: config-file and env-var credentials flow through grok-build-on-event.sh to real OTLP requests"

echo "== install-grok-build.sh lays out the plugin dir + merges into ~/.cursor/hooks.json =="
# Capture curl output first, then parse — piping directly into `grep -m1` closes
# the pipe early and makes curl exit 23 (write error) under `set -o pipefail`.
latest_json=$(curl -fsSL https://api.github.com/repos/dash0hq/dash0-agent-plugin/releases/latest) \
  || skip_or_fail "could not reach the GitHub releases API (network or rate limit)"
DASH0_VERSION=$(printf '%s' "$latest_json" | grep -m1 '"tag_name"' | cut -d'"' -f4 | sed 's/^v//' || true)
[ -n "$DASH0_VERSION" ] \
  || skip_or_fail "the releases API returned no tag_name — no published release to test the installer against"
echo "testing installer against v$DASH0_VERSION artifacts"

# Releases from before the Grok Build rename ship no grok-build-on-event binary,
# so the installer cannot succeed against them. Skipped, not failed, until the
# first release after the rename; then this guard never fires again.
checksums=$(curl -fsSL "https://github.com/dash0hq/dash0-agent-plugin/releases/download/v${DASH0_VERSION}/checksums.txt") \
  || skip_or_fail "could not download checksums.txt for v$DASH0_VERSION"
if ! printf '%s' "$checksums" | grep -q ' grok-build-on-event-'; then
  echo "::warning::v$DASH0_VERSION predates the Grok Build rename — install/uninstall contracts not run"
  exit 0
fi

export HOME=/tmp/grok-build-installer-home XDG_STATE_HOME=/tmp/grok-build-installer-state
rm -rf "$HOME" "$XDG_STATE_HOME"; mkdir -p "$HOME/.cursor"

# Seed a foreign hook the installer must preserve, plus the hook entry and files
# a pre-rename (Cursor) install left, which the installer must replace.
LEGACY_PLUGIN_DIR="$HOME/.cursor/plugins/local/dash0-agent-plugin/cursor"
LEGACY_STATE_DIR="$XDG_STATE_HOME/dash0-agent-plugin/cursor"
mkdir -p "$LEGACY_PLUGIN_DIR" "$LEGACY_STATE_DIR/bin"
touch "$LEGACY_PLUGIN_DIR/cursor-on-event.sh" "$LEGACY_STATE_DIR/bin/cursor-on-event-0.1.34-$(os_arch)"
cat > "$HOME/.cursor/hooks.json" <<'JSON'
{
  "version": 1,
  "hooks": {
    "beforeSubmitPrompt": [{"command": "/tmp/user-owned-hook.sh"}],
    "sessionStart": [{"command": "$HOME/.cursor/plugins/local/dash0-agent-plugin/cursor/cursor-on-event.sh"}]
  }
}
JSON

DASH0_VERSION="$DASH0_VERSION" \
DASH0_OTLP_URL=http://localhost:4319 \
DASH0_AUTH_TOKEN=e2e-token \
  bash "$REPO/install-grok-build.sh" 2>&1 | tail -25

fail=0
EXPECTED_PATHS=(
  "$HOME/.cursor/plugins/local/dash0-agent-plugin/.cursor-plugin/plugin.json"
  "$HOME/.cursor/plugins/local/dash0-agent-plugin/grok-build/hooks.json"
  "$HOME/.cursor/plugins/local/dash0-agent-plugin/grok-build/skills/dash0-configure/SKILL.md"
  "$HOME/.cursor/plugins/local/dash0-agent-plugin/grok-build/grok-build-on-event.sh"
  "$HOME/.cursor/dash0-agent-plugin.local.md"
  "$HOME/.cursor/hooks.json"
)
for p in "${EXPECTED_PATHS[@]}"; do
  [ -f "$p" ] || { echo "ERROR: installer did not create expected file: $p"; fail=1; }
done
[ -x "$HOME/.cursor/plugins/local/dash0-agent-plugin/grok-build/grok-build-on-event.sh" ] \
  || { echo "ERROR: bootstrap script is not executable"; fail=1; }
cat "$HOME/.cursor/hooks.json"

# shellcheck disable=SC2016  # literal $HOME — Grok Build expands it at hook invocation time
EXPECTED_CMD='$HOME/.cursor/plugins/local/dash0-agent-plugin/grok-build/grok-build-on-event.sh'
for ev in sessionStart sessionEnd beforeSubmitPrompt afterAgentResponse preToolUse postToolUse postToolUseFailure subagentStart subagentStop; do
  got=$(jq -r --arg ev "$ev" '.hooks[$ev] // [] | map(select(.command | contains("grok-build-on-event.sh"))) | .[0].command // ""' "$HOME/.cursor/hooks.json")
  [ "$got" = "$EXPECTED_CMD" ] || { echo "ERROR: hooks.json missing or wrong command for $ev (got: $got)"; fail=1; }
done
user_hook=$(jq -r '.hooks.beforeSubmitPrompt[] | select(.command == "/tmp/user-owned-hook.sh") | .command' "$HOME/.cursor/hooks.json")
[ "$user_hook" = "/tmp/user-owned-hook.sh" ] \
  || { echo "ERROR: installer removed user-authored beforeSubmitPrompt hook"; fail=1; }
legacy_left=$(jq -r '.hooks | to_entries[] | .value[]? | .command // empty' "$HOME/.cursor/hooks.json" | grep -c "cursor-on-event.sh" || true)
[ "$legacy_left" -eq 0 ] || { echo "ERROR: installer kept $legacy_left pre-rename cursor-on-event.sh entry/entries"; fail=1; }
for p in "$LEGACY_PLUGIN_DIR" "$LEGACY_STATE_DIR"; do
  [ -e "$p" ] && { echo "ERROR: installer left pre-rename files behind: $p"; fail=1; }
done
[ "$fail" -eq 0 ] || exit 1
echo "PASS: installer produced expected plugin dir + merged hooks with foreign entry preserved and pre-rename install replaced"

echo "== uninstall-grok-build.sh strips Dash0 entries, preserves non-Dash0 hooks =="
[ -f "$HOME/.cursor/hooks.json" ] || { echo "ERROR: the install step did not produce a hooks.json"; exit 1; }
bash "$REPO/uninstall-grok-build.sh" --yes 2>&1 | tail -20
fail=0
for p in \
  "$HOME/.cursor/plugins/local/dash0-agent-plugin" \
  "$HOME/.cursor/dash0-agent-plugin.local.md" \
  "$XDG_STATE_HOME/dash0-agent-plugin/grok-build" ; do
  [ -e "$p" ] && { echo "ERROR: uninstaller left behind: $p"; fail=1; }
done
if [ ! -f "$HOME/.cursor/hooks.json" ]; then
  echo "ERROR: uninstaller deleted ~/.cursor/hooks.json but a user-owned entry was present"; fail=1
else
  cat "$HOME/.cursor/hooks.json"
  dash0_left=$(jq -r '.hooks | to_entries[] | .value[]? | .command // empty' "$HOME/.cursor/hooks.json" | grep -c "grok-build-on-event.sh" || true)
  [ "$dash0_left" -eq 0 ] || { echo "ERROR: uninstaller left $dash0_left Dash0 hook entry/entries"; fail=1; }
  user_hook=$(jq -r '.hooks.beforeSubmitPrompt[]? | select(.command == "/tmp/user-owned-hook.sh") | .command' "$HOME/.cursor/hooks.json")
  [ "$user_hook" = "/tmp/user-owned-hook.sh" ] \
    || { echo "ERROR: uninstaller removed user-authored beforeSubmitPrompt hook"; fail=1; }
fi
[ "$fail" -eq 0 ] || exit 1
echo "PASS: uninstaller stripped Dash0 entries and preserved the user-authored hook"
echo "ALL GROK BUILD CONTRACTS PASSED"
