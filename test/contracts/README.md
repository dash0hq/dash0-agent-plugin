# Install / config contracts

Executable contract tests for the plugin install, credential-delivery, and
uninstall flows — the behaviour the runtime READMEs' *Installation* and
*Configuration* sections depend on. They run **locally** (while iterating on an
installer) and in CI (the `install-config-contract` job just calls these).

| Script | Contracts | Needs | Local? |
|---|---|---|---|
| `claude.sh` | settings.json ≠ install · `--config` credential storage · creds → OTLP | `claude` CLI, network, go/jq/curl | mostly anywhere; the credential-storage contract is **Linux-only** (see below) |
| `grok-build.sh` | creds → OTLP · install layout + hooks merge · uninstall strip | network (install/uninstall resolve the latest release), go/jq/curl | yes |
| `codex.sh`  | creds → OTLP · install merge + pre-trust · uninstall strip | go/jq/python3/curl | yes (no codex CLI) |
| `amp.sh` | install layout · credential/default preservation · interactive token rotation and team clearing · frontmatter/body separation · scoped uninstall | go/make/bash/python3 | yes (no Amp CLI or network) |
| `bootstrap.sh` | every `*-on-event.sh` stages the download in a temp and rename · neither the scripts nor the Claude binary ends a hook non-zero · `DASH0_VERSION` cannot retarget the download or escape `BIN_DIR` · an unrunnable cached binary neither errors nor re-downloads · concurrent cold-cache runs converge | curl, sha256sum/shasum, go; network for the contracts that download | yes |
| `release.sh` | every Release dispatch resolves to the right version, tag and bump, and the guarded combinations are refused · the artifact list follows `.goreleaser.yaml` · a bump rewrites all fifteen pins | jq, git | yes |

## Run

```bash
./test/contracts/run.sh            # all six
./test/contracts/run.sh codex      # one agent
```

Each script is hermetic — it uses throwaway `HOME`s under `/tmp` and a mock OTLP
server on `:4319`, so it never touches your real `~/.claude` / `~/.cursor` /
`~/.codex` / `~/.amp`.

## Notes

- **The `claude.sh` credential-storage contract is Linux-only.** It pins *where*
  `claude plugin install --config` persists credentials (non-sensitive →
  `settings.json`, `AUTH_TOKEN` → the secrets store, with a `.credentials.json`
  fallback on Linux). macOS uses the Keychain and a different layout, so it
  **skips** off Linux; CI (Linux) validates it.
- **`bootstrap.sh`'s concurrency contract skips when the pinned release isn't
  published**, including in CI — that is the normal state of a version-bump PR,
  and turning every one of those red would just train people to ignore it. The
  static contract in the same script runs unconditionally and is the one that
  actually holds the line.
- The `grok-build.sh` install/uninstall contracts download the latest published
  release's Grok Build binary, so they need network and an existing release. If the
  release can't be resolved they **skip locally but fail in CI** (`$CI` set) —
  a silently skipped contract would report green while testing nothing.
