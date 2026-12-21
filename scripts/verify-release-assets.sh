#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
# SPDX-License-Identifier: Apache-2.0
#
# Assert that a published release carries a binary for every platform each
# bootstrap can ask for, at the exact public URL the bootstrap builds.
#
# Asset names are read out of the scripts, not hardcoded: hardcoding them once
# let a rename through, where the bootstrap asked for claude-on-event-<os>-<arch>
# while this probed on-event-<os>-<arch> and passed. A script may list several
# candidates and try them in order, so the requirement is that at least ONE
# resolves per platform.
#
# Usage:
#   scripts/verify-release-assets.sh <version>            # missing release => warn
#   scripts/verify-release-assets.sh --strict <version>   # missing release => fail
#
# Non-strict is for CI on a bump PR, where the tag comes only after the merge.
# Strict is for the release workflow, where a missing release IS the failure.

set -euo pipefail

STRICT=0
if [ "${1:-}" = "--strict" ]; then STRICT=1; shift; fi
VERSION="${1:-}"
[ -n "$VERSION" ] || { echo "usage: $0 [--strict] <version>" >&2; exit 2; }

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

die() { echo "::error::$1" >&2; exit 1; }

# The fork's own releases when this runs in a fork's CI, so --strict does not
# pass by validating what upstream published.
BASE="https://github.com/${GITHUB_REPOSITORY:-dash0hq/dash0-agent-plugin}/releases/download/v${VERSION}"
PLATFORMS=(linux-amd64 linux-arm64 darwin-amd64 darwin-arm64
           windows-amd64 windows-arm64)
# install-amp.sh rather than a bootstrap: Amp loads a native plugin and has no
# wrapper script, so the installer is the thing that names the release assets.
# It is parsed the same way, which is why it builds its asset name from AGENT.
BOOTSTRAPS=(claude/claude-on-event.sh grok-build/grok-build-on-event.sh
            codex/codex-on-event.sh copilot/copilot-on-event.sh
            opencode-v2/opencode-v2-on-event.sh copilot-app/copilot-app-on-event.sh
            pi/pi-on-event.sh install-amp.sh)
# The Windows bootstraps ask for windows assets only, and always with .exe.
PS_BOOTSTRAPS=(grok-build/grok-build-on-event.ps1 codex/codex-on-event.ps1
               copilot/copilot-on-event.ps1 opencode-v2/opencode-v2-on-event.ps1
               copilot-app/copilot-app-on-event.ps1 pi/pi-on-event.ps1 install-amp.ps1)

# 403 is retried alongside 429 and 5xx: it is what github.com answers for
# anonymous rate limiting, and this script makes about thirty unauthenticated
# requests per run. Treating it as unclassifiable would hard-fail the strict
# check after the release is already public.
#
# Retries live here, in the one place every request goes through, so the
# checksums gate below gets them too. It used to be the only unretried request
# in the strict path — and it is the first one, so a single 429 killed the run
# reporting "release has no checksums.txt", which is a lie about a published
# release.
#
# Bounded by one deadline for the whole script rather than per request. Thirty
# probes each willing to sleep independently is minutes of unbounded wait, and
# the job calling this has a 20-minute timeout it would blow through — after
# Publish, which is the worst place to be killed.
RETRY_DEADLINE=${RETRY_DEADLINE:-180}
START=$SECONDS

# `|| true` because a DNS or connection failure exits curl 6/7, which under
# `set -e` would abort at the assignment — skipping the classification that
# distinguishes "not published" from "could not ask". curl still writes 000.
status() {
  local s attempt
  for attempt in 1 2 3 4; do
    s=$(curl -sI -o /dev/null -w '%{http_code}' -L "$1" || true)
    case "$s" in
      429|403|5??|000)
        [ $((SECONDS - START)) -lt "$RETRY_DEADLINE" ] || break
        echo "  .. HTTP $s for $1, retrying" >&2
        sleep $((attempt * 3))
        ;;
      *) break ;;
    esac
  done
  printf '%s' "$s"
}

# 404 is a real miss and lets the next candidate name be tried. Anything else is
# a failure to ask, which must not be reported as a missing asset — a strict
# release run would otherwise fail claiming a binary is absent when it is there.
resolves() {
  local s
  s=$(status "$1")
  case "$s" in
    200) return 0 ;;
    404) return 1 ;;
    *)   die "could not reach $1 (HTTP $s)" ;;
  esac
}

# Classified once, for both modes. Only a 404 means "not published". Anything
# else is a failure to ask, and saying "has no checksums.txt" about a 503 is the
# same lie in strict mode that the skip would be in CI — it blames the release
# for the network.
CHECKSUMS_STATUS=$(status "${BASE}/checksums.txt")
case "$CHECKSUMS_STATUS" in
  200) ;;
  404)
    [ "$STRICT" -eq 0 ] \
      || die "release v${VERSION} is not published — no checksums.txt at ${BASE}"
    # Expected on a version-bump PR. Validated for real by the release workflow.
    echo "::warning::release v${VERSION} is not published yet — asset check skipped"
    exit 0
    ;;
  *) die "could not reach ${BASE}/checksums.txt (HTTP $CHECKSUMS_STATUS) — this says nothing about whether v${VERSION} is published" ;;
esac

# probe <script> <platform> <candidate names…> — at least one must resolve. More
# than one is how a published asset can be renamed without coordinating the
# release: the bootstrap lists the new name first and falls back to the old.
# Windows binaries arrived after v0.1.25, so on a PR pinning an older release
# they are genuinely absent and every Windows probe would fail — with nothing to
# fix. Asking the release itself, rather than hardcoding a cutover version, means
# this retires on its own: the first release carrying them checks them for real.
# Never skipped under --strict, where the release was just built and must be
# complete.
WINDOWS=1
if [ "$STRICT" -eq 0 ]; then
  # Body and status captured separately. `! curl … | grep -q` would report a
  # connection failure as "no windows entries", which is the one answer this
  # must not guess: it would skip ten probes and still print PASS.
  MANIFEST=$(curl -sS -L -w '\n%{http_code}' "${BASE}/checksums.txt") \
    || die "could not fetch ${BASE}/checksums.txt to decide whether it has Windows assets"
  [ "${MANIFEST##*$'\n'}" = "200" ] \
    || die "unexpected HTTP ${MANIFEST##*$'\n'} for ${BASE}/checksums.txt"
  if ! printf '%s' "$MANIFEST" | grep -q -- '-windows-'; then
    echo "::warning::v${VERSION} predates the Windows binaries — Windows assets not checked"
    WINDOWS=0
  fi
fi

# An agent added after the pinned release has no binary in it until the next
# release, so on a PR its probes would fail with nothing to fix. Listed by name
# rather than inferred from the manifest: inferring would also skip a released
# agent whose asset name was renamed by mistake, which is what this check is for.
# Once the pinned release ships a listed agent, its assets are checked like any
# other's, with a warning to remove the stale entry. Failing instead would turn
# every PR red between a release and that one-line cleanup. Never skipped under
# --strict. grok-build is the Cursor integration renamed on purpose: releases
# before the rename ship cursor-on-event-*, not grok-build-on-event-*.
UNRELEASED_AGENTS=(amp pi grok-build)
fail=0
predates() { # <agent> <candidate names…>
  local agent="$1" name listed
  shift
  [ "$STRICT" -eq 0 ] || return 1
  for listed in "${UNRELEASED_AGENTS[@]}"; do
    [ "$listed" = "$agent" ] || continue
    for name in "$@"; do
      if printf '%s' "$MANIFEST" | grep -q -- " ${name}-"; then
        echo "::warning::v${VERSION} ships $agent — checking it; remove it from UNRELEASED_AGENTS"
        return 1
      fi
    done
    echo "::warning::v${VERSION} predates $agent — its assets not checked"
    return 0
  done
  return 1
}

probe() {
  local script="$1" platform="$2" name asset suffix="" found=""
  shift 2
  # ${EXE} is empty off Windows and ".exe" on it. Stripped by the parser and
  # re-applied here, so one candidate list covers every platform. It goes on the
  # END of the asset name — GoReleaser appends it after the os-arch suffix, so
  # the published file is grok-build-on-event-windows-amd64.exe.
  [ "${platform#windows-}" = "$platform" ] || suffix=".exe"
  for name in "$@"; do
    asset="${name}-${platform}${suffix}"
    if resolves "${BASE}/${asset}"; then found="$asset"; break; fi
  done
  if [ -n "$found" ]; then
    echo "  ok  $script -> $found"
  else
    echo "::error::$script can obtain no binary for $platform from v${VERSION} — tried: $*" >&2
    fail=1
  fi
}

for script in "${BOOTSTRAPS[@]}"; do
  # Every "<name>-${OS}-${ARCH}${EXE}" literal, i.e. the names it will try.
  # Checked non-empty: a parser matching nothing would report success having
  # checked nothing — which is how a rename once shipped, the script asking for
  # claude-on-event-<os>-<arch> while the check probed on-event-<os>-<arch>.
  # shellcheck disable=SC2016  # matching literal ${OS}/${ARCH} in the script text
  candidates=$(grep -oE '"[a-zA-Z${}_-]+-\$\{OS\}-\$\{ARCH\}(\$\{EXE\})?"' "$script" \
    | tr -d '"' | sed 's/-\${OS}-\${ARCH}\(\${EXE}\)\{0,1\}$//' | sort -u)
  # ${AGENT} resolved with bash, not sed: escaping a literal $ on the left while
  # expanding a variable on the right silently produces a pattern matching
  # nothing, and every candidate stays unexpanded.
  agent=$(sed -n 's/^AGENT="\(.*\)"/\1/p' "$script")
  # shellcheck disable=SC2016  # '${AGENT}' is the literal being replaced
  candidates=${candidates//'${AGENT}'/$agent}
  # shellcheck disable=SC2016  # '${' is the literal an unexpanded name leaves
  case "$candidates" in
    ''|*'${'*)
      echo "::error::could not read the asset names from $script — update this parser" >&2
      fail=1; continue ;;
  esac
  # shellcheck disable=SC2086  # one candidate per word, deliberately split
  predates "$agent" $candidates && continue
  for platform in "${PLATFORMS[@]}"; do
    [ "$WINDOWS" -eq 1 ] || [ "${platform#windows-}" = "$platform" ] || continue
    # shellcheck disable=SC2086  # one candidate per word, deliberately split
    probe "$script" "$platform" $candidates
  done
done

for script in "${PS_BOOTSTRAPS[@]}"; do
  [ "$WINDOWS" -eq 1 ] || continue
  agent=$(sed -n "s/^\$Agent = '\(.*\)'/\1/p" "$script")
  [ -n "$agent" ] || { echo "::error::could not read \$Agent from $script" >&2; fail=1; continue; }
  # These name windows explicitly, so only the arch varies. .exe comes from
  # probe, which appends it for every windows platform.
  predates "$agent" "${agent}-on-event" && continue
  probe "$script" windows-amd64 "${agent}-on-event"
  probe "$script" windows-arm64 "${agent}-on-event"
done

[ "$fail" -eq 0 ] || exit 1
N=${#PLATFORMS[@]}
[ "$WINDOWS" -eq 1 ] || N=$((N - 2))
echo "PASS: every bootstrap resolves a binary for all $N platforms in v${VERSION}"
