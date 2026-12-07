# Grok Build hook payload capture

Scaffolding to record real Grok Build hook payloads so we can write the
`internal/source/grokbuild` adapter against ground-truth shapes rather than
the handoff brief's prose.

## Setup

1. Install Grok Build.
2. Write the capture `hooks.json` into Grok Build's user-scope config, stamping in
   the absolute path of *your* checkout. Run this from anywhere inside the repo:

   ```bash
   mkdir -p ~/.cursor
   REPO=$(git rev-parse --show-toplevel)
   jq --arg cmd "$REPO/test/capture/grok-build/capture.sh" \
      '.hooks |= map_values(map(.command = $cmd))' \
      "$REPO/test/capture/grok-build/hooks.json" > ~/.cursor/hooks.json
   ```

   The checked-in `hooks.json` is the source of truth for *which* events are
   captured; its `command` values are the placeholder `SET_BY_SETUP_STEP`,
   which the `jq` above replaces. Grok Build needs an absolute path here, so
   copying the file unmodified will not work. (This is the same rewrite
   `install-grok-build.sh` does for the real plugin hooks.)

   > If you already have a `~/.cursor/hooks.json` with other hooks, merge by
   > hand — Grok Build's hooks config does not deep-merge across scopes the way
   > you might expect, and the command above overwrites the file.
3. Make the capture script executable:

   ```bash
   chmod +x test/capture/grok-build/capture.sh
   ```
4. Restart Grok Build so it picks up the new hooks file.

## Run

Open Grok Build on this repo (or anywhere) and exercise as many of these as you
can in one session:

- **Prompt + response** — type any prompt and let the agent reply.
- **File tool calls** — ask the agent to read a file, then edit a file.
- **Shell** — ask the agent to run a shell command.
- **MCP** — invoke any MCP server you have configured.
- **Subagent** — ask the agent to delegate a sub-task (Task tool).
- **Compaction** — if you have a long session that compacts, that's also useful.

Each hook invocation writes a JSON file under:

```
test/capture/grok-build/captured/<timestamp>_<event_name>.json
```

If you want to direct captures elsewhere, set `DASH0_GROK_BUILD_CAPTURE_DIR`
before launching Grok Build.

## What we'll look at

For each captured payload:

1. Confirm the field names match the handoff brief (`conversation_id`,
   `generation_id`, `tool_use_id`, `tool_input`, `tool_output`, …).
2. For events that carry `transcript_path`, open the transcript file and
   inspect its format — specifically, whether it contains per-API-call
   token usage (input_tokens / output_tokens / cache_*). If it does, the
   Grok Build source can read tokens the same way `internal/transcript` does
   today. If not, v1 ships without per-turn token data.
3. Verify hook firing order across a real turn: which events fire and in
   what sequence. This anchors the trace-context lifecycle in the
   Grok Build adapter.

## Teardown

Remove or rename `~/.cursor/hooks.json` to stop capturing. The
`test/capture/grok-build/captured/` directory is git-ignored.
