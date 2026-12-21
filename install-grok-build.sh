#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
# SPDX-License-Identifier: Apache-2.0

# Dash0 — Grok Build (formerly Cursor) telemetry installer.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/dash0hq/dash0-agent-plugin/main/install-grok-build.sh | bash
#
# With CLI flags (pass after `bash -s --` when piping from curl):
#   curl -fsSL .../install-grok-build.sh | bash -s -- \
#     --endpoint https://ingress.<region>.aws.dash0.com \
#     --token <auth-token> \
#     --dataset <dataset>
#
# Or, non-interactively (e.g. provisioning):
#   DASH0_OTLP_URL=... DASH0_AUTH_TOKEN=... \
#     curl -fsSL .../install-grok-build.sh | bash
#
# All flags are optional. Any flag not provided is prompted for interactively,
# or (in a non-interactive run) left blank. Without --endpoint and --token the
# plugin installs but stays inactive until the config file is filled in.
#
# Flags (each provided flag skips the corresponding prompt; the value is
# written to the config file):
#   --endpoint URL   Dash0 OTLP endpoint URL
#   --token TOKEN    Dash0 auth token
#   --dataset NAME   Dash0 dataset (defaults to "default")
#   --team NAME      Team name
#
# Optional env vars: DASH0_DATASET, DASH0_TEAM_NAME.
#   DASH0_VERSION pins a specific release (e.g. "0.1.9"); without it, the
#   installer resolves the latest GitHub release at runtime.
#
# What this installs:
#   ~/.cursor/plugins/local/dash0-agent-plugin/
#       .cursor-plugin/plugin.json          Grok Build plugin manifest (name, skills).
#       grok-build/hooks.json            Source of truth for which Grok Build events
#                                           the plugin listens to — read by this
#                                           installer to update ~/.cursor/hooks.json.
#       grok-build/skills/<skill>/SKILL.md      Skills the plugin ships.
#       grok-build/grok-build-on-event.sh          Bootstrap Grok Build invokes on each event.
#   ~/.local/state/dash0-agent-plugin/grok-build/bin/grok-build-on-event-<v>-<os>-<arch>
#       The binary the bootstrap execs. Pre-downloaded so the connectivity
#       check below can run before Grok Build restarts.
#   ~/.cursor/hooks.json
#       Grok Build's user-scope hook registrations. This installer merges its
#       events in (with commands pointing at
#       $HOME/.cursor/plugins/local/dash0-agent-plugin/grok-build/grok-build-on-event.sh
#       — Grok Build expands $HOME at hook time), preserving any non-Dash0
#       entries the file already contained. Local plugins are surfaced in
#       Grok Build's UI and provide skills, but Grok Build 3.9.x does NOT fire hooks
#       from local-plugin manifests — hooks must live in this file.
#   ~/.cursor/dash0-agent-plugin.local.md
#       YAML-frontmatter config carrying your OTLP URL + auth token.

set -u

REPO="dash0hq/dash0-agent-plugin"

# ---------------------------------------------------------------------------
# Parse CLI flags. Values land in the same vars the prompt step reads, so a
# provided flag naturally skips its prompt.
# ---------------------------------------------------------------------------

DASH0_OTLP_URL="${DASH0_OTLP_URL:-}"
DASH0_AUTH_TOKEN="${DASH0_AUTH_TOKEN:-}"
DASH0_DATASET="${DASH0_DATASET:-}"
DASH0_TEAM_NAME="${DASH0_TEAM_NAME:-}"

while [ $# -gt 0 ]; do
  case "$1" in
    --endpoint)
      [ $# -ge 2 ] || { printf "✗ --endpoint requires a value\n" >&2; exit 1; }
      DASH0_OTLP_URL="$2"; shift 2 ;;
    --token)
      [ $# -ge 2 ] || { printf "✗ --token requires a value\n" >&2; exit 1; }
      DASH0_AUTH_TOKEN="$2"; shift 2 ;;
    --dataset)
      [ $# -ge 2 ] || { printf "✗ --dataset requires a value\n" >&2; exit 1; }
      DASH0_DATASET="$2"; shift 2 ;;
    --team)
      [ $# -ge 2 ] || { printf "✗ --team requires a value\n" >&2; exit 1; }
      DASH0_TEAM_NAME="$2"; shift 2 ;;
    -h|--help)
      cat <<'EOF'
Usage: install-grok-build.sh [--endpoint URL] [--token TOKEN] [--dataset NAME] [--team NAME]

All flags are optional. Any flag not provided is prompted for interactively,
or (in a non-interactive run) left blank. Without --endpoint and --token the
plugin installs but stays inactive.

Flags (each provided flag skips the corresponding prompt):
  --endpoint URL   Dash0 OTLP endpoint URL
  --token TOKEN    Dash0 auth token
  --dataset NAME   Dash0 dataset (defaults to "default")
  --team NAME      Team name

Env vars: DASH0_OTLP_URL, DASH0_AUTH_TOKEN, DASH0_DATASET, DASH0_TEAM_NAME,
          DASH0_VERSION (pins a specific release).
EOF
      exit 0 ;;
    *)
      printf "✗ unknown argument: %s (try --help)\n" "$1" >&2
      exit 1 ;;
  esac
done

# Color helpers (skip if stdout isn't a TTY).
if [ -t 1 ]; then
  C_R=$'\033[31m'; C_G=$'\033[32m'; C_Y=$'\033[33m'; C_B=$'\033[1m'; C_N=$'\033[0m'
else
  C_R=""; C_G=""; C_Y=""; C_B=""; C_N=""
fi

info()  { printf "%s\n" "$1"; }
ok()    { printf "${C_G}✓${C_N} %s\n" "$1"; }
warn()  { printf "${C_Y}!${C_N} %s\n" "$1"; }
die()   { printf "${C_R}✗${C_N} %s\n" "$1" >&2; exit 1; }

printf '%sDash0 → Grok Build (formerly Cursor) telemetry installer%s\n\n' "$C_B" "$C_N"

# ---------------------------------------------------------------------------
# 1. Platform detection.
# ---------------------------------------------------------------------------

OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m)
case "$ARCH" in
  x86_64)  ARCH="amd64" ;;
  aarch64) ARCH="arm64" ;;
  arm64)   ARCH="arm64" ;;
  *)       die "unsupported architecture: $ARCH (need amd64 or arm64)" ;;
esac
case "$OS" in
  darwin|linux) : ;;
  *) die "unsupported OS: $OS (need darwin or linux)" ;;
esac
ok "detected $OS/$ARCH"

# ---------------------------------------------------------------------------
# 2. Set up fetch/checksum helpers.
# ---------------------------------------------------------------------------

if command -v curl >/dev/null 2>&1; then
  fetch() { curl -fsSL -o "$2" "$1"; }
  fetch_stdout() { curl -fsSL "$1"; }
elif command -v wget >/dev/null 2>&1; then
  fetch() { wget -qO "$2" "$1"; }
  fetch_stdout() { wget -qO- "$1"; }
else
  die "neither curl nor wget found"
fi

if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
  # Fail closed on integrity: without a hash tool the download cannot be
  # verified, and an unverified binary is not installed. Every supported platform
  # ships one of these, so this is a stop rather than a fallback.
  die "sha256sum or shasum is required to verify the download"
fi

# Merging Dash0 hook entries into a user-owned ~/.cursor/hooks.json needs
# reliable JSON manipulation. jq is the de-facto tool; require it explicitly
# so failure is clear at the top, not hidden inside a merge step.
command -v jq >/dev/null 2>&1 \
  || die "jq is required (install via 'brew install jq' on macOS or your distro's package manager on Linux)"

# ---------------------------------------------------------------------------
# 3. Resolve VERSION.
#    DASH0_VERSION env var pins a specific release; otherwise query the
#    GitHub API for the latest published tag.
# ---------------------------------------------------------------------------

VERSION="${DASH0_VERSION:-}"
if [ -z "$VERSION" ]; then
  info "resolving latest release..."
  LATEST_JSON=$(fetch_stdout "https://api.github.com/repos/${REPO}/releases/latest" || true)
  VERSION=$(echo "$LATEST_JSON" | grep -m1 '"tag_name"' | cut -d'"' -f4 | sed 's/^v//')
  if [ -z "$VERSION" ]; then
    die "could not resolve latest release; set DASH0_VERSION to pin a specific version"
  fi
fi
ok "using v${VERSION}"

# ---------------------------------------------------------------------------
# 4. Resolve install paths.
# ---------------------------------------------------------------------------

STATE_BASE="${XDG_STATE_HOME:-$HOME/.local/state}/dash0-agent-plugin/grok-build"
BIN_DIR="$STATE_BASE/bin"
BIN_PATH="$BIN_DIR/grok-build-on-event-${VERSION}-${OS}-${ARCH}"

PLUGIN_DIR="$HOME/.cursor/plugins/local/dash0-agent-plugin"
SCRIPT_PATH="$PLUGIN_DIR/grok-build/grok-build-on-event.sh"
MANIFEST_PATH="$PLUGIN_DIR/.cursor-plugin/plugin.json"
HOOKS_MANIFEST_PATH="$PLUGIN_DIR/grok-build/hooks.json"
SKILLS_DIR="$PLUGIN_DIR/grok-build/skills"

CONFIG_PATH="$HOME/.cursor/dash0-agent-plugin.local.md"
HOOKS_PATH="$HOME/.cursor/hooks.json"

mkdir -p "$BIN_DIR" "$PLUGIN_DIR/.cursor-plugin" "$PLUGIN_DIR/grok-build" "$SKILLS_DIR" "$HOME/.cursor" \
  || die "could not create install directories"

# ---------------------------------------------------------------------------
# 5. Download the binary with checksum verification.
#    Pre-downloading lets the connectivity check below succeed before Grok Build
#    is relaunched. The bootstrap script would otherwise download it on first
#    hook fire.
# ---------------------------------------------------------------------------

BASE_URL="https://github.com/${REPO}/releases/download/v${VERSION}"
BIN_ASSET="grok-build-on-event-${OS}-${ARCH}"
RAW_BASE="https://raw.githubusercontent.com/${REPO}/v${VERSION}"

info "downloading grok-build-on-event v${VERSION}..."
fetch "$BASE_URL/$BIN_ASSET" "$BIN_PATH" \
  || die "failed to download binary: $BASE_URL/$BIN_ASSET"

CHECKSUMS=$(fetch_stdout "$BASE_URL/checksums.txt") \
  || die "failed to download $BASE_URL/checksums.txt"

# Fail closed on integrity, matching the bootstraps: a binary that cannot be
# verified is deleted rather than installed. A missing entry means the release is
# malformed, which is not a reason to trust the download.
EXPECTED=$(echo "$CHECKSUMS" | grep "  ${BIN_ASSET}\$" | cut -d' ' -f1)
if [ -z "$EXPECTED" ]; then
  rm -f "$BIN_PATH"
  die "no checksum for $BIN_ASSET in v${VERSION} — refusing to install an unverified binary"
fi
ACTUAL=$(sha256 "$BIN_PATH")
if [ "$ACTUAL" != "$EXPECTED" ]; then
  rm -f "$BIN_PATH"
  die "checksum mismatch for $BIN_ASSET (expected $EXPECTED, got $ACTUAL)"
fi
chmod +x "$BIN_PATH"
ok "installed binary → $BIN_PATH"

# ---------------------------------------------------------------------------
# 5b. Install plugin files.
#     Fetch each plugin file from the tagged git ref so the on-disk layout
#     is byte-identical to what a native Grok Build Marketplace install would
#     produce. Skills live inside the plugin dir at grok-build/skills/<name>/.
# ---------------------------------------------------------------------------

install_plugin_file() {
  # install_plugin_file <repo-relative-source> <local-dest> [--executable]
  local src="$1" dest="$2" flag="${3:-}"
  info "downloading ${src}..."
  fetch "$RAW_BASE/$src" "$dest" || die "failed to download: $RAW_BASE/$src"
  if [ "$flag" = "--executable" ]; then
    chmod +x "$dest"
  fi
  ok "installed → $dest"
}

install_plugin_file ".cursor-plugin/plugin.json"     "$MANIFEST_PATH"
# No legacy fallback: releases from before the Grok Build rename ship neither
# these paths nor a grok-build-on-event binary, so pinning DASH0_VERSION to one
# already failed at the download above.
install_plugin_file "grok-build/hooks.json"              "$HOOKS_MANIFEST_PATH"
install_plugin_file "grok-build/grok-build-on-event.sh"      "$SCRIPT_PATH" --executable

SKILLS="dash0-configure"
for skill in $SKILLS; do
  skill_dest_dir="$SKILLS_DIR/$skill"
  mkdir -p "$skill_dest_dir" || die "could not create $skill_dest_dir"
  install_plugin_file "grok-build/skills/${skill}/SKILL.md" "$skill_dest_dir/SKILL.md"
done

# ---------------------------------------------------------------------------
# 6. Collect configuration.
#    Precedence: env var > interactive prompt > skip (with warning).
# ---------------------------------------------------------------------------

prompt_value() {
  # prompt_value VAR_NAME "Label" "default"
  local var="$1" label="$2" default="${3:-}"
  local val="${!var:-}"
  if [ -z "$val" ]; then
    if [ -r /dev/tty ]; then
      if [ -n "$default" ]; then
        printf "%s [%s]: " "$label" "$default" > /dev/tty
      else
        printf "%s: " "$label" > /dev/tty
      fi
      IFS= read -r val < /dev/tty || val=""
      val="${val:-$default}"
    else
      val="$default"
    fi
  fi
  printf -v "$var" "%s" "$val"
}

prompt_secret() {
  local var="$1" label="$2"
  local val="${!var:-}"
  if [ -z "$val" ]; then
    if [ -r /dev/tty ]; then
      printf "%s (input hidden): " "$label" > /dev/tty
      stty -echo < /dev/tty 2>/dev/null
      IFS= read -r val < /dev/tty || val=""
      stty echo  < /dev/tty 2>/dev/null
      printf "\n" > /dev/tty
    fi
  fi
  printf -v "$var" "%s" "$val"
}

DASH0_AGENT_NAME="grok-build"

prompt_value  DASH0_OTLP_URL    "Dash0 OTLP endpoint URL (e.g. https://ingress.<region>.aws.dash0.com)"
prompt_secret DASH0_AUTH_TOKEN  "Dash0 auth token"
prompt_value  DASH0_DATASET     "Dash0 dataset (optional)"               "default"
prompt_value  DASH0_TEAM_NAME   "Team name (optional)"

if [ -z "$DASH0_OTLP_URL" ] || [ -z "$DASH0_AUTH_TOKEN" ]; then
  warn "OTLP URL or auth token not provided. The plugin will install but stay inactive."
  warn "Re-run with DASH0_OTLP_URL and DASH0_AUTH_TOKEN set, or edit $CONFIG_PATH later."
fi

# ---------------------------------------------------------------------------
# 7. Write the config file (chmod 600 — it holds the token in cleartext).
# ---------------------------------------------------------------------------

{
  echo "---"
  echo "otlp_url: \"$DASH0_OTLP_URL\""
  echo "auth_token: \"$DASH0_AUTH_TOKEN\""
  [ -n "$DASH0_DATASET" ]    && echo "dataset: \"$DASH0_DATASET\""
  [ -n "$DASH0_AGENT_NAME" ] && echo "agent_name: \"$DASH0_AGENT_NAME\""
  [ -n "$DASH0_TEAM_NAME" ]  && echo "team_name: \"$DASH0_TEAM_NAME\""
  echo "---"
} > "$CONFIG_PATH"
chmod 600 "$CONFIG_PATH"
ok "wrote config → $CONFIG_PATH (chmod 600)"

# ---------------------------------------------------------------------------
# 8. Merge hook registrations into ~/.cursor/hooks.json.
#    Grok Build 3.9.x does not fire hooks declared in a local plugin manifest —
#    only ~/.cursor/hooks.json (user scope) and <project>/.cursor/hooks.json
#    are honored. Grok Build DOES expand $HOME in the `command` field at hook
#    invocation time, so we point each entry at
#    $HOME/.cursor/plugins/local/dash0-agent-plugin/grok-build/grok-build-on-event.sh
#    (literal $HOME string).
#
#    Merge strategy: preserve every existing entry whose command does NOT
#    contain "grok-build-on-event.sh" or, from before the Grok Build rename,
#    "cursor-on-event.sh"; replace every entry whose command DOES; add our
#    fresh set from the just-installed grok-build/hooks.json.
# ---------------------------------------------------------------------------

info "merging Dash0 hook registrations into ${HOOKS_PATH}..."

# shellcheck disable=SC2016 # literal $HOME on purpose: Grok Build expands it at hook invocation time
DASH0_HOOK_CMD='$HOME/.cursor/plugins/local/dash0-agent-plugin/grok-build/grok-build-on-event.sh'
DASH0_HOOKS_TMP=$(mktemp)
jq --arg cmd "$DASH0_HOOK_CMD" \
   '{version: (.version // 1), hooks: (.hooks | map_values(map(.command = $cmd)))}' \
   "$HOOKS_MANIFEST_PATH" > "$DASH0_HOOKS_TMP" \
  || die "failed to build Dash0 hook entries from $HOOKS_MANIFEST_PATH"

if [ -e "$HOOKS_PATH" ]; then
  MERGED_TMP=$(mktemp)
  jq --slurpfile dash0 "$DASH0_HOOKS_TMP" '
    .version = (.version // 1) |
    .hooks //= {} |
    reduce ($dash0[0].hooks | to_entries[]) as $e (
      .;
      .hooks[$e.key] = (
        ((.hooks[$e.key] // []) | map(select(.command | (contains("grok-build-on-event.sh") or contains("cursor-on-event.sh")) | not)))
        + $e.value
      )
    )
  ' "$HOOKS_PATH" > "$MERGED_TMP" \
    || { rm -f "$DASH0_HOOKS_TMP" "$MERGED_TMP"; die "failed to merge Dash0 hooks into $HOOKS_PATH"; }
  mv "$MERGED_TMP" "$HOOKS_PATH"
  ok "merged Dash0 hooks into $HOOKS_PATH"
else
  mv "$DASH0_HOOKS_TMP" "$HOOKS_PATH"
  ok "wrote hooks → $HOOKS_PATH"
fi
rm -f "$DASH0_HOOKS_TMP"

# Files from before the Grok Build rename. Removed only now that no registration
# points at them, so a failed merge above leaves the old install working.
rm -rf "$PLUGIN_DIR/cursor" "${XDG_STATE_HOME:-$HOME/.local/state}/dash0-agent-plugin/cursor"

# ---------------------------------------------------------------------------
# 9. Connectivity check.
#    Pipe a fake sessionStart through the binary. It logs the connectivity
#    result to stderr; we capture and surface it here.
#
#    No credentials are passed in. The binary resolves otlp_url, auth_token and
#    dataset from the file written in step 7, exactly as it will on a real hook
#    fire, so this validates that file rather than the values held in this shell.
#    Passing the token as GROK_BUILD_PLUGIN_OPTION_AUTH_TOKEN would outrank the file
#    and hide a token the installer wrote but the binary cannot use.
#
#    The check runs in an empty scratch directory, which is also its state root.
#    A project-level config file in the installer's working directory outranks
#    the user-level one, and this check has no business validating some unrelated
#    repository's configuration.
# ---------------------------------------------------------------------------

if [ -n "$DASH0_OTLP_URL" ] && [ -n "$DASH0_AUTH_TOKEN" ]; then
  info "running connectivity check..."
  CHECK_DIR=$(mktemp -d)
  CHECK_OUT=$(
    cd "$CHECK_DIR" \
      && echo '{"hook_event_name":"sessionStart","session_id":"install-check","conversation_id":"install-check","model":"default"}' \
      | DASH0_PLUGIN_DATA="$CHECK_DIR" "$BIN_PATH" 2>&1 || true
  )
  rm -rf "$CHECK_DIR"
  case "$CHECK_OUT" in
    *"connectivity check failed"*)
      warn "connectivity check failed:"
      printf "    %s\n" "$CHECK_OUT"
      ;;
    *"connected"*)
      ok "connectivity check passed"
      ;;
    *)
      warn "connectivity check returned unexpected output:"
      printf "    %s\n" "$CHECK_OUT"
      ;;
  esac
fi

# ---------------------------------------------------------------------------
# 10. Done.
# ---------------------------------------------------------------------------

printf '\n%sNext steps%s\n' "$C_B" "$C_N"
printf "  1. Quit Grok Build (Cmd+Q on macOS) and relaunch — Grok Build scans %s on startup.\n" "$HOME/.cursor/plugins/local/"
printf "  2. Open any repo in the Grok Build desktop app; run a prompt. Spans should land in your Dash0 dataset.\n"
printf "     The grok CLI is not supported: it does not run these hooks.\n"
printf "\nTo reconfigure later, edit %s (no restart needed).\n" "$CONFIG_PATH"
printf "To uninstall: curl -fsSL https://raw.githubusercontent.com/%s/main/uninstall-grok-build.sh | bash\n" "$REPO"
