package codex

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dash0hq/dash0-agent-plugin/internal/filelog"
	"github.com/dash0hq/dash0-agent-plugin/internal/otlp"
)

// logEvent mirrors what pipeline.Process does before each hook: stamp a
// timestamp and append to the session events.jsonl.
func logEvent(t *testing.T, sessionDir string, event map[string]any, ts time.Time) {
	t.Helper()
	event["timestamp"] = ts.Format(time.RFC3339Nano)
	require.NoError(t, filelog.WriteEvent(event, sessionDir))
}

func TestNormalizeDerivesDurationFromPreToolUse(t *testing.T) {
	dir := t.TempDir()
	pre := time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC)
	post := pre.Add(1500 * time.Millisecond)

	logEvent(t, dir, map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_use_id":     "call_abc",
		"tool_name":       "Bash",
	}, pre)

	event := Normalize(map[string]any{
		"hook_event_name": "PostToolUse",
		"tool_use_id":     "call_abc",
		"tool_name":       "Bash",
		"tool_response":   "done",
	}, dir, post)

	require.NotNil(t, event)
	d, ok := event["duration_ms"].(float64)
	require.True(t, ok, "duration_ms should be injected as float64")
	assert.Equal(t, float64(1500), d)
}

func TestNormalizeKeepsExistingDuration(t *testing.T) {
	dir := t.TempDir()
	event := Normalize(map[string]any{
		"hook_event_name": "PostToolUse",
		"tool_use_id":     "call_abc",
		"duration_ms":     float64(42),
	}, dir, time.Now().UTC())
	assert.Equal(t, float64(42), event["duration_ms"])
}

func TestNormalizeNoMatchingPreToolUse(t *testing.T) {
	dir := t.TempDir()
	event := Normalize(map[string]any{
		"hook_event_name": "PostToolUse",
		"tool_use_id":     "call_missing",
	}, dir, time.Now().UTC())
	_, ok := event["duration_ms"]
	assert.False(t, ok, "no duration when no matching PreToolUse exists")
}

func TestNormalizeNonToolEventsPassThrough(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"SessionStart", "UserPromptSubmit", "Stop", "SubagentStop"} {
		in := map[string]any{"hook_event_name": name, "session_id": "s1"}
		out := Normalize(in, dir, time.Now().UTC())
		require.NotNil(t, out)
		_, ok := out["duration_ms"]
		assert.False(t, ok, "%s must not gain duration_ms", name)
		assert.Equal(t, "s1", out["session_id"])
	}
}

// TestNormalizeOverCapturedFixtures replays the real captured hook stream the
// way the pipeline would (log each event, then normalize), and asserts every
// PostToolUse that has a preceding PreToolUse with the same tool_use_id gets a
// non-negative duration. This guards the normalizer against real payload shapes.
func TestNormalizeOverCapturedFixtures(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "captured_events.jsonl"))
	require.NoError(t, err)
	defer f.Close()

	dir := t.TempDir()
	base := time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC)

	seenPre := map[string]bool{}
	posts, withDuration := 0, 0

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	i := 0
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var event map[string]any
		require.NoError(t, json.Unmarshal(line, &event))

		ts := base.Add(time.Duration(i) * time.Second)
		i++
		name, _ := event["hook_event_name"].(string)
		id, _ := event["tool_use_id"].(string)

		if name == "PreToolUse" && id != "" {
			seenPre[id] = true
		}

		// Log then normalize, mirroring pipeline ordering (pre-events already on disk).
		logEvent(t, dir, cloneMap(event), ts)
		out := Normalize(event, dir, ts)
		require.NotNil(t, out)

		if name == "PostToolUse" {
			posts++
			if _, ok := out["duration_ms"].(float64); ok {
				withDuration++
			} else {
				// Only acceptable when there was no matching PreToolUse.
				assert.False(t, seenPre[id], "PostToolUse %s had a PreToolUse but no duration_ms", id)
			}
		}
	}
	require.NoError(t, sc.Err())

	assert.Positive(t, posts, "fixture should contain PostToolUse events")
	assert.Positive(t, withDuration, "at least some PostToolUse events should get a derived duration")
	t.Logf("PostToolUse: %d total, %d with derived duration", posts, withDuration)
}

// A compressed rollout can't be read without a zstd dependency; the Stop event
// gets no token usage but is marked so the gap is visible/queryable in telemetry.
func TestNormalizeMarksCompressedRollout(t *testing.T) {
	dir := t.TempDir()
	out := Normalize(map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "s1",
		"transcript_path": "/home/u/.codex/sessions/rollout-x.jsonl.zst",
	}, dir, time.Now().UTC())

	require.NotNil(t, out)
	assert.Equal(t, true, out["dash0.codex.rollout.compressed"])
	_, hasUsage := out["gen_ai.usage.input_tokens"]
	assert.False(t, hasUsage, "compressed rollout must not produce token usage")
}

// A sub-agent's compressed rollout (agent_transcript_path) is marked the same way.
func TestNormalizeMarksCompressedSubagentRollout(t *testing.T) {
	dir := t.TempDir()
	out := Normalize(map[string]any{
		"hook_event_name":       "SubagentStop",
		"session_id":            "s1",
		"transcript_path":       "/home/u/.codex/sessions/rollout-main.jsonl",
		"agent_transcript_path": "/home/u/.codex/sessions/rollout-worker.jsonl.zst",
	}, dir, time.Now().UTC())

	require.NotNil(t, out)
	assert.Equal(t, true, out["dash0.codex.rollout.compressed"])
}

// Codex namespaces the spawn tool with no separator and has changed the prefix:
// 0.142.5 sent bare "spawn_agent", 0.149.1 sends "collaborationspawn_agent".
// Both must be anchored, because the anchor is what gives the sub-agent's spans
// a parent that exists. Measured on qa/runs/probe-codex-subagent, 2026-08-25:
// with the 0.149.1 name unmatched, the invoke_agent span and the sub-agent's
// Bash span both pointed at a span id nothing had emitted.
func TestNormalizeAnchorsSpawnAgentUnderAnyPrefix(t *testing.T) {
	for _, toolName := range []string{"spawn_agent", "collaborationspawn_agent"} {
		t.Run(toolName, func(t *testing.T) {
			dir := t.TempDir()
			out := Normalize(map[string]any{
				"hook_event_name": "PostToolUse",
				"session_id":      "s1",
				"tool_name":       toolName,
				"tool_use_id":     "call-1",
				"tool_response":   `{"agent_id":"01a03a2a-e017-7240-9a94-2a2bca352eaf"}`,
			}, dir, time.Now().UTC())

			require.NotNil(t, out)
			assert.Equal(t, "Agent", out["tool_name"],
				"the spawn call must be renamed so the pipeline treats it as the agent's anchor")
			assert.Contains(t, out["tool_response"], `"agentId":"01a03a2a-e017-7240-9a94-2a2bca352eaf"`,
				"the camelCase key is what the pipeline's agent-id extractor reads")
		})
	}
}

// writeSpawnRollout puts a rollout carrying SubAgentActivity records on disk.
func writeSpawnRollout(t *testing.T, records ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	content := `{"type":"session_meta","payload":{"id":"thread-1"}}` + "\n"
	for _, r := range records {
		content += r + "\n"
	}
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

func subAgentActivity(kind, callID, agentThreadID string) string {
	return `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"SubAgentActivity",` +
		`"id":"` + callID + `","kind":"` + kind + `","agent_thread_id":"` + agentThreadID + `"}}}`
}

// Codex 0.149.1's spawn response carries only task_name, so the agent id has to
// come from the SubAgentActivity record Codex writes into the calling thread's
// rollout. Two spawns are present to prove the lookup keys on the call id rather
// than taking the first or the last record: on the reference run both sub-agents
// were even given the same task name, so a name-based join would have been
// ambiguous where this is not.
func TestNormalizeAnchorsSpawnFromTheRolloutMapping(t *testing.T) {
	path := writeSpawnRollout(t,
		subAgentActivity("started", "call-first", "agent-first"),
		subAgentActivity("started", "call-second", "agent-second"),
	)
	dir := t.TempDir()
	out := Normalize(map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "s1",
		"tool_name":       "collaborationspawn_agent",
		"tool_use_id":     "call-second",
		"transcript_path": path,
		"tool_response":   `{"task_name":"/root/run_echo"}`,
	}, dir, time.Now().UTC())

	require.NotNil(t, out)
	assert.Equal(t, "Agent", out["tool_name"])
	assert.Contains(t, out["tool_response"], `"agentId":"agent-second"`)
}

// An agent_id in the response still wins, so a 0.142.5 payload needs no rollout
// and pays no wait.
func TestNormalizeAnchorPrefersTheResponseAgentID(t *testing.T) {
	path := writeSpawnRollout(t, subAgentActivity("started", "call-1", "agent-from-rollout"))
	dir := t.TempDir()
	out := Normalize(map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "s1",
		"tool_name":       "spawn_agent",
		"tool_use_id":     "call-1",
		"transcript_path": path,
		"tool_response":   `{"agent_id":"agent-from-response"}`,
	}, dir, time.Now().UTC())

	require.NotNil(t, out)
	assert.Contains(t, out["tool_response"], `"agentId":"agent-from-response"`)
}

// "interacted" is written when the model talks to an agent that is already
// running, under its own call id. Anchoring on it would give one agent a second
// anchor span and re-parent its work.
func TestNormalizeIgnoresInteractedActivity(t *testing.T) {
	path := writeSpawnRollout(t, subAgentActivity("interacted", "call-1", "agent-1"))
	dir := t.TempDir()
	out := Normalize(map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "s1",
		"tool_name":       "collaborationspawn_agent",
		"tool_use_id":     "call-1",
		"transcript_path": path,
		"tool_response":   `{"task_name":"/root/x"}`,
	}, dir, time.Now().UTC())

	require.NotNil(t, out)
	assert.Equal(t, "collaborationspawn_agent", out["tool_name"],
		"no anchor, so the call must not be renamed")
}

// A tool whose name merely contains "agent" is not the spawn call and must be
// left alone, or its span is renamed and the trace grows a second anchor.
func TestNormalizeLeavesOtherAgentToolsAlone(t *testing.T) {
	dir := t.TempDir()
	out := Normalize(map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "s1",
		"tool_name":       "collaborationwait_agent",
		"tool_use_id":     "call-2",
		"tool_response":   `{"agent_id":"01a03a2a-e017-7240-9a94-2a2bca352eaf"}`,
	}, dir, time.Now().UTC())

	require.NotNil(t, out)
	assert.Equal(t, "collaborationwait_agent", out["tool_name"])
}

// Codex reports five usage figures and only three reached a span: the cache
// WRITE half was never parsed, and reasoning tokens were parsed and dropped.
// Measured 2026-08-26 across 115 real token_count events, 1382 reasoning tokens
// reached no span at all. Both are subsets of a figure already emitted, so cost
// was unaffected — what was missing was the breakdown.
func TestNormalizeEmitsBothCacheHalvesAndReasoning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	content := `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{` +
		`"input_tokens":14525,"cached_input_tokens":9984,"cache_write_input_tokens":4096,` +
		`"output_tokens":108,"reasoning_output_tokens":17}}}}` + "\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	out := Normalize(map[string]any{
		"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path,
	}, t.TempDir(), time.Now().UTC())

	require.NotNil(t, out)
	assert.Equal(t, int64(14525), out["gen_ai.usage.input_tokens"])
	assert.Equal(t, int64(108), out["gen_ai.usage.output_tokens"])
	assert.Equal(t, int64(9984), out["gen_ai.usage.cache_read.input_tokens"])
	assert.Equal(t, int64(4096), out["gen_ai.usage.cache_creation.input_tokens"],
		"the cache write half is on the wire and must reach the span")
	assert.Equal(t, int64(17), out["gen_ai.usage.reasoning.output_tokens"])
}

// Zero is a measurement for the cache halves and must be emitted: dropping the
// key makes "this turn cached nothing" indistinguishable from "this runtime does
// not report caching". Reasoning is the other way round — absence means the turn
// did no thinking, which is how Claude and Copilot already report it.
func TestNormalizeKeepsZeroCacheButOmitsZeroReasoning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	content := `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{` +
		`"input_tokens":100,"cached_input_tokens":0,"cache_write_input_tokens":0,` +
		`"output_tokens":5,"reasoning_output_tokens":0}}}}` + "\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	out := Normalize(map[string]any{
		"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path,
	}, t.TempDir(), time.Now().UTC())

	require.NotNil(t, out)
	assert.Equal(t, int64(0), out["gen_ai.usage.cache_read.input_tokens"])
	assert.Equal(t, int64(0), out["gen_ai.usage.cache_creation.input_tokens"])
	_, hasReasoning := out["gen_ai.usage.reasoning.output_tokens"]
	assert.False(t, hasReasoning, "a turn that did no thinking carries no reasoning key")
}

// Codex records effort on turn_context, not on the hook or token_count payload.
// Exercise the reader, normalizer and final span with content/identity redaction
// enabled: effort is request metadata and must survive those privacy controls.
func TestNormalizeRolloutReasoningEffort(t *testing.T) {
	for _, tc := range []struct {
		name, field, want string
	}{
		{"medium", `"effort":"medium"`, "medium"},
		{"xhigh", `"effort":"xhigh"`, "xhigh"},
		{"ultra", `"effort":"ultra"`, "ultra"},
		{"none is a reported setting", `"effort":"none"`, "none"},
		{"future value is not remapped", `"effort":"future-level"`, "future-level"},
		{"absent", `"model":"test-model"`, ""},
		{"empty", `"effort":""`, ""},
		{"null", `"effort":null`, ""},
		{"number", `"effort":3`, ""},
		{"boolean", `"effort":true`, ""},
		{"object", `"effort":{"level":"high"}`, ""},
		{"array", `"effort":["high"]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeEffortRollout(t,
				`{"type":"event_msg","payload":{"type":"task_started"}}`,
				`{"type":"turn_context","payload":{`+tc.field+`}}`,
				`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":60,"cache_write_input_tokens":5,"output_tokens":7,"reasoning_output_tokens":3}},"rate_limits":{"plan_type":"pro"}}}`,
			)
			now := time.Unix(123, 0).UTC()
			out := Normalize(map[string]any{
				"hook_event_name": "Stop", "session_id": "effort-test", "transcript_path": path,
			}, t.TempDir(), now)
			assert.Equal(t, int64(100), out["gen_ai.usage.input_tokens"])
			assert.Equal(t, int64(60), out["gen_ai.usage.cache_read.input_tokens"])
			assert.Equal(t, int64(5), out["gen_ai.usage.cache_creation.input_tokens"])
			assert.Equal(t, int64(7), out["gen_ai.usage.output_tokens"])
			assert.Equal(t, int64(3), out["gen_ai.usage.reasoning.output_tokens"])
			assert.Equal(t, "subscription", out["dash0.gen_ai.billing_mode"])
			assertReasoningEffort(t, out, tc.want)
		})
	}
}

func TestNormalizeReasoningEffortScopesToCurrentTurn(t *testing.T) {
	for _, boundary := range []string{"task_started", "user_message"} {
		for _, tc := range []struct{ name, context, want string }{
			{"changed", `{"type":"turn_context","payload":{"effort":"medium"}}`, "medium"},
			{"no context", "", ""},
			{"absent effort", `{"type":"turn_context","payload":{}}`, ""},
			{"null effort", `{"type":"turn_context","payload":{"effort":null}}`, ""},
			{"malformed effort", `{"type":"turn_context","payload":{"effort":{}}}`, ""},
		} {
			t.Run(boundary+"/"+tc.name, func(t *testing.T) {
				start := `{"type":"event_msg","payload":{"type":"` + boundary + `"}}`
				path := writeEffortRollout(t, start,
					`{"type":"turn_context","payload":{"effort":"xhigh"}}`,
					`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":900}}}}`,
					start, tc.context,
					`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":20}}}}`,
				)
				out := Normalize(map[string]any{
					"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path,
				}, t.TempDir(), time.Unix(123, 0).UTC())
				assert.Equal(t, int64(20), out["gen_ai.usage.input_tokens"])
				assertReasoningEffort(t, out, tc.want)
			})
		}
	}
}

func TestNormalizeReasoningEffortRepeatedContext(t *testing.T) {
	for _, tc := range []struct{ name, field, want string }{
		{"updated", `"effort":"medium"`, "medium"},
		{"unreported", `"model":"test-model"`, ""},
		{"invalid", `"effort":false`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeEffortRollout(t,
				`{"type":"event_msg","payload":{"type":"task_started"}}`,
				`{"type":"turn_context","payload":{"effort":"xhigh"}}`,
				`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10}}}}`,
				`{"type":"turn_context","payload":{`+tc.field+`}}`,
				`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":20}}}}`,
				`{"type":"turn_context","payload":{"effort":`, // interrupted flush
			)
			out := Normalize(map[string]any{
				"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path,
			}, t.TempDir(), time.Unix(123, 0).UTC())
			assert.Equal(t, int64(30), out["gen_ai.usage.input_tokens"], "context updates must not reset usage")
			assertReasoningEffort(t, out, tc.want)
		})
	}
}

func TestNormalizeReasoningEffortStopEvents(t *testing.T) {
	parent := writeEffortRollout(t, `{"type":"turn_context","payload":{"effort":"high"}}`)
	child := writeEffortRollout(t, `{"type":"turn_context","payload":{"effort":"low"}}`)
	unknownChild := writeEffortRollout(t, `{"type":"turn_context","payload":{}}`)
	for _, tc := range []struct{ name, hook, child, want string }{
		{"main", "Stop", "", "high"},
		{"failure", "StopFailure", "", "high"},
		{"child", "SubagentStop", child, "low"},
		{"child does not inherit parent effort", "SubagentStop", unknownChild, ""},
		{"unreadable child does not inherit parent effort", "SubagentStop", filepath.Join(t.TempDir(), "missing.jsonl"), ""},
		{"compressed child", "SubagentStop", "child.jsonl.zst", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := map[string]any{
				"hook_event_name": tc.hook, "session_id": "s1", "transcript_path": parent,
			}
			if tc.hook == "SubagentStop" {
				event["agent_type"] = "worker"
				event["agent_transcript_path"] = tc.child
			}
			out := Normalize(event, t.TempDir(), time.Unix(123, 0).UTC())
			assertReasoningEffort(t, out, tc.want)
			assert.NotContains(t, out, "gen_ai.usage.input_tokens", "effort must not invent usage")
		})
	}
}

func TestNormalizeSubagentStopWithoutChildRollout(t *testing.T) {
	parent := writeEffortRollout(t,
		`{"type":"turn_context","payload":{"effort":"high"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"reasoning_output_tokens":3}}}}`,
	)
	for name, event := range map[string]map[string]any{
		"missing": {},
		"null":    {"agent_transcript_path": nil},
		"empty":   {"agent_transcript_path": ""},
	} {
		t.Run(name, func(t *testing.T) {
			event["hook_event_name"] = "SubagentStop"
			event["session_id"] = "s1"
			event["agent_id"] = "child"
			event["agent_type"] = "worker"
			event["transcript_path"] = parent
			event["effort"] = map[string]any{"level": "high"}
			out := Normalize(event, t.TempDir(), time.Unix(123, 0).UTC())
			assertReasoningEffort(t, out, "")
			assert.NotContains(t, out, "gen_ai.usage.input_tokens")
			assert.NotContains(t, out, "gen_ai.usage.reasoning.output_tokens")
		})
	}
}

func TestNormalizeEffortComesOnlyFromRollout(t *testing.T) {
	path := writeEffortRollout(t, `{"type":"turn_context","payload":{"effort":"low"}}`)
	unselected := writeEffortRollout(t, `{"type":"turn_context","payload":{}}`)
	for _, effort := range []any{
		nil, "", 3, true, map[string]any{}, map[string]any{"level": false},
		"high", map[string]any{"level": "high"},
	} {
		out := Normalize(map[string]any{
			"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path, "effort": effort,
		}, t.TempDir(), time.Unix(123, 0).UTC())
		assertReasoningEffort(t, out, "low")

		out = Normalize(map[string]any{
			"hook_event_name": "Stop", "session_id": "s1", "transcript_path": unselected, "effort": effort,
		}, t.TempDir(), time.Unix(123, 0).UTC())
		assertReasoningEffort(t, out, "")
	}
}

func TestNormalizeToolOmitsReasoningEffort(t *testing.T) {
	path := writeEffortRollout(t, `{"type":"turn_context","payload":{"effort":"low"}}`)
	now := time.Unix(123, 0).UTC()
	for _, effort := range []any{"high", map[string]any{"level": "high"}} {
		out := Normalize(map[string]any{
			"hook_event_name": "PostToolUse", "session_id": "s1", "tool_name": "shell",
			"transcript_path": path, "effort": effort,
		}, t.TempDir(), now)
		assert.NotContains(t, out, "effort")
		span := otlp.NewToolSpan("aaaabbbbccccddddaaaabbbbccccdddd", "1111222233334444", "5555666677778888",
			now, now, out, false, otlp.Config{OmitIO: true, OmitUserInfo: true})
		for _, attr := range span.Attributes {
			assert.NotEqual(t, "gen_ai.request.reasoning.level", attr.Key)
			assert.NotEqual(t, "effort", attr.Key)
		}
	}
}

// Optional metadata must never make otherwise valid boundaries or usage fail
// to decode, even if it appears on a record other than turn_context.
func TestNormalizeReasoningEffortDoesNotBreakOtherRecords(t *testing.T) {
	for _, effort := range []string{`[]`, `"low"`} {
		t.Run(effort, func(t *testing.T) {
			path := writeEffortRollout(t,
				`{"type":"turn_context","payload":{"effort":"high"}}`,
				`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":900}}}}`,
				`{"type":"event_msg","payload":{"type":"task_started","effort":{}}}`,
				`{"type":"event_msg","payload":{"type":"token_count","effort":`+effort+`,"info":{"last_token_usage":{"input_tokens":20}}}}`,
			)
			out := Normalize(map[string]any{
				"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path,
			}, t.TempDir(), time.Unix(123, 0).UTC())
			assert.Equal(t, int64(20), out["gen_ai.usage.input_tokens"])
			assertReasoningEffort(t, out, "")
		})
	}
}

func writeEffortRollout(t *testing.T, records ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(strings.Join(records, "\n")+"\n"), 0o600))
	return path
}

func assertReasoningEffort(t *testing.T, event map[string]any, want string) {
	t.Helper()
	if want == "" {
		assert.NotContains(t, event, "effort")
	} else {
		assert.Equal(t, want, event["effort"])
	}
	span := otlp.NewLLMSpan("aaaabbbbccccddddaaaabbbbccccdddd", "1111222233334444", "",
		time.Unix(123, 0), time.Unix(124, 0), event, event["hook_event_name"] == "StopFailure",
		otlp.Config{OmitIO: true, OmitUserInfo: true})
	if event["hook_event_name"] == "SubagentStop" {
		assert.Equal(t, "invoke_agent worker", span.Name)
	}
	attrs := make(map[string]otlp.AttrValue)
	for _, attr := range span.Attributes {
		attrs[attr.Key] = attr.Value
	}
	if want == "" {
		assert.NotContains(t, attrs, "gen_ai.request.reasoning.level")
	} else {
		assert.Equal(t, otlp.StringVal(want), attrs["gen_ai.request.reasoning.level"])
	}
	assert.NotContains(t, attrs, "effort", "the span uses the semantic convention, not the raw payload key")
}

// userMessage renders the rollout's shape for a message in the conversation.
func userMessage(role, text string) string {
	body, _ := json.Marshal(text)
	return `{"type":"response_item","payload":{"type":"message","role":"` + role +
		`","content":[{"type":"input_text","text":` + string(body) + `}]}}`
}

// skillBlock is what Codex injects when a skill is loaded, verbatim in shape.
func skillBlock(name string) string {
	return userMessage("user", "<skill>\n<name>"+name+"</name>\n<path>/home/u/.agents/skills/"+
		name+"/SKILL.md</path>\n\nDo the thing.\n")
}

// Codex has no Skill tool: it loads a skill by injecting it into the
// conversation, so the only record is in the rollout. When the person names it
// with Codex's $mention, that is them choosing — the same distinction Claude
// Code draws between a slash command and the model reaching for a skill.
func TestNormalizeAttributesASkillTheUserAskedFor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	content := `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		userMessage("developer", "<skills_instructions>\n## Skills\nqa-echo: prints a marker\n") + "\n" +
		userMessage("user", "<recommended_plugins>\nsome plugin\n") + "\n" +
		userMessage("user", "Use the $qa-echo skill to emit the QA marker.") + "\n" +
		skillBlock("qa-echo") + "\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	out := Normalize(map[string]any{
		"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path,
	}, t.TempDir(), time.Now().UTC())

	require.NotNil(t, out)
	assert.Equal(t, "qa-echo", out["skill_name"])
	assert.Equal(t, "command", out["skill_source"],
		"the person named it with $qa-echo, so the choice was theirs")
}

// The same load with no $mention is the model choosing from the catalogue.
func TestNormalizeAttributesASkillTheModelChose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	content := `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		userMessage("user", "Emit the QA marker please.") + "\n" +
		skillBlock("qa-echo") + "\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	out := Normalize(map[string]any{
		"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path,
	}, t.TempDir(), time.Now().UTC())

	require.NotNil(t, out)
	assert.Equal(t, "qa-echo", out["skill_name"])
	assert.Equal(t, "model", out["skill_source"])
}

// <skills_instructions> lists every skill AVAILABLE and is present in every
// session that has any. Reading it as a signal would attribute a skill to every
// turn, including turns that used none.
func TestNormalizeIgnoresTheSkillCatalogue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	content := `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		userMessage("developer", "<skills_instructions>\n## Skills\nqa-echo: prints a marker\n") + "\n" +
		userMessage("user", "Just say hello.") + "\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	out := Normalize(map[string]any{
		"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path,
	}, t.TempDir(), time.Now().UTC())

	require.NotNil(t, out)
	_, has := out["skill_name"]
	assert.False(t, has, "a turn that loaded no skill carries no skill attribute")
}

// A skill loaded in an earlier turn does not belong to this one, exactly as
// per-turn usage does not.
func TestNormalizeScopesTheSkillToItsOwnTurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	content := `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		userMessage("user", "Use the $qa-echo skill.") + "\n" +
		skillBlock("qa-echo") + "\n" +
		`{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		userMessage("user", "Now just say hello.") + "\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	out := Normalize(map[string]any{
		"hook_event_name": "Stop", "session_id": "s1", "transcript_path": path,
	}, t.TempDir(), time.Now().UTC())

	require.NotNil(t, out)
	_, has := out["skill_name"]
	assert.False(t, has, "the second turn loaded no skill of its own")
}

// The $mention decides who chose the skill, so its edges matter. A plain
// substring search also matches a longer name, which would report `command`
// because the person named a different skill; and holding out every message
// that opens with an angle bracket loses a real prompt that happens to start
// with one, reporting `model` for a skill the person named.
func TestSkillMentionEdges(t *testing.T) {
	for _, c := range []struct {
		prompt, skill string
		want          bool
	}{
		{"Use the $qa-echo skill", "qa-echo", true},
		{"Use the $qa-echo-v2 skill", "qa-echo", false},
		{"$qa-echo", "qa-echo", true},
		{"see $qa-echo.", "qa-echo", true},
		{"run $writing:unslop on it", "writing:unslop", true},
		{"nothing here", "qa-echo", false},
	} {
		assert.Equal(t, c.want, mentions(c.prompt, c.skill), "mentions(%q, %q)", c.prompt, c.skill)
	}

	assert.False(t, isCodexInjection("<T> is a generic type. Use the $qa-echo skill."),
		"a person's prompt may open with an angle bracket")
	assert.True(t, isCodexInjection("<recommended_plugins>\nfoo\n"))
	assert.True(t, isCodexInjection("<skills_instructions>\n## Skills\n"))
}

// The rollout line is shared by the usage reader and the message reader, so a
// message shape the second does not recognise must not cost the first its
// tokens. Content stays raw for that reason.
func TestUnusualMessageShapeKeepsTheLinesUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	content := `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		// content as a bare string rather than an array of parts
		`{"type":"response_item","payload":{"type":"message","role":"user","content":"plain string"}}` + "\n" +
		`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{` +
		`"input_tokens":4242,"cached_input_tokens":0,"output_tokens":7}}}}` + "\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	usage, err := ReadTurnUsage(path)
	require.NoError(t, err)
	require.NotNil(t, usage, "the token_count line must survive an unfamiliar message shape")
	assert.Equal(t, int64(4242), usage.InputTokens)
}

// writeRollout puts a one-turn rollout on disk and returns its path. rateLimits
// is spliced in verbatim so each case controls the exact wire shape.
func writeRollout(t *testing.T, rateLimits string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	payload := `{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":10,"output_tokens":5}}`
	if rateLimits != "" {
		payload += `,"rate_limits":` + rateLimits
	}
	content := `{"type":"event_msg","payload":{"type":"user_message","message":"hi"}}` + "\n" +
		`{"type":"event_msg","payload":` + payload + `}}` + "\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

// A full rate_limits block lands on the span under the harness-neutral
// dash0.gen_ai.* namespace — the same problem exists for Claude Code, Cursor and
// Copilot, so one consumer-side label should serve all four.
func TestNormalizeEmitsRateLimits(t *testing.T) {
	path := writeRollout(t, `{"limit_id":"codex","plan_type":"pro",`+
		`"primary":{"used_percent":29,"window_minutes":43200,"resets_at":1786008501},`+
		`"rate_limit_reached_type":"primary",`+
		`"credits":{"has_credits":true,"unlimited":false,"balance":12.5}}`)

	out := Normalize(map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "s1",
		"transcript_path": path,
	}, t.TempDir(), time.Now().UTC())
	require.NotNil(t, out)

	assert.Equal(t, "subscription", out["dash0.gen_ai.billing_mode"])
	assert.Equal(t, "pro", out["dash0.gen_ai.plan_type"])
	assert.Equal(t, 29.0, out["dash0.gen_ai.rate_limit.primary.used_percent"])
	assert.Equal(t, int64(43200), out["dash0.gen_ai.rate_limit.primary.window_minutes"])
	assert.Equal(t, int64(1786008501), out["dash0.gen_ai.rate_limit.primary.resets_at"])
	assert.Equal(t, "primary", out["dash0.gen_ai.rate_limit.reached_type"])
	assert.Equal(t, true, out["dash0.gen_ai.credits.available"])
	assert.Equal(t, false, out["dash0.gen_ai.credits.unlimited"])
	assert.Equal(t, 12.5, out["dash0.gen_ai.credits.balance"])

	// Token usage still rides along from the same single pass.
	assert.Equal(t, int64(100), out["gen_ai.usage.input_tokens"])
}

// Without a rate_limits block we still say something: "unknown" records that we
// looked and could not tell, which is different from never having looked. Every
// other attribute stays off the span rather than being emitted as a zero.
func TestNormalizeEmitsUnknownBillingModeWithoutRateLimits(t *testing.T) {
	out := Normalize(map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "s1",
		"transcript_path": writeRollout(t, ""),
	}, t.TempDir(), time.Now().UTC())
	require.NotNil(t, out)

	assert.Equal(t, "unknown", out["dash0.gen_ai.billing_mode"])
	for _, k := range []string{
		"dash0.gen_ai.plan_type",
		"dash0.gen_ai.rate_limit.primary.used_percent",
		"dash0.gen_ai.rate_limit.primary.window_minutes",
		"dash0.gen_ai.rate_limit.primary.resets_at",
		"dash0.gen_ai.rate_limit.secondary.used_percent",
		"dash0.gen_ai.rate_limit.reached_type",
		"dash0.gen_ai.credits.available",
		"dash0.gen_ai.credits.unlimited",
		"dash0.gen_ai.credits.balance",
	} {
		_, present := out[k]
		assert.False(t, present, "%s must be absent, not zero-valued", k)
	}
}

// Both windows are emitted under matching keys, so a consumer reads whichever it
// needs by window_minutes rather than by guessing which slot holds which
// duration.
func TestNormalizeEmitsBothRateLimitWindows(t *testing.T) {
	out := Normalize(map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "s1",
		"transcript_path": writeRollout(t, `{"plan_type":"pro",`+
			`"primary":{"used_percent":29,"window_minutes":43200,"resets_at":1786008501},`+
			`"secondary":{"used_percent":80,"window_minutes":300,"resets_at":1786000000}}`),
	}, t.TempDir(), time.Now().UTC())
	require.NotNil(t, out)

	assert.Equal(t, 29.0, out["dash0.gen_ai.rate_limit.primary.used_percent"])
	assert.Equal(t, int64(43200), out["dash0.gen_ai.rate_limit.primary.window_minutes"])
	assert.Equal(t, 80.0, out["dash0.gen_ai.rate_limit.secondary.used_percent"])
	assert.Equal(t, int64(300), out["dash0.gen_ai.rate_limit.secondary.window_minutes"])
	assert.Equal(t, int64(1786000000), out["dash0.gen_ai.rate_limit.secondary.resets_at"])
}

// A window the plan does not report is omitted entirely — the asymmetry between
// the two slots must not surface as a fabricated zero.
func TestNormalizeOmitsNullSecondaryWindow(t *testing.T) {
	out := Normalize(map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "s1",
		"transcript_path": writeRollout(t, `{"plan_type":"free",`+
			`"primary":{"used_percent":5,"window_minutes":43200,"resets_at":1},"secondary":null}`),
	}, t.TempDir(), time.Now().UTC())
	require.NotNil(t, out)

	assert.Equal(t, 5.0, out["dash0.gen_ai.rate_limit.primary.used_percent"])
	for _, k := range []string{
		"dash0.gen_ai.rate_limit.secondary.used_percent",
		"dash0.gen_ai.rate_limit.secondary.window_minutes",
		"dash0.gen_ai.rate_limit.secondary.resets_at",
	} {
		_, present := out[k]
		assert.False(t, present, "%s must be absent when the plan reports no second window", k)
	}
}

// A compressed rollout is unreadable without a zstd dependency this module
// avoids, so we never learn the billing mode — and must not guess it. The span
// carries the reader diagnostic instead, keeping the gap visible in telemetry.
func TestNormalizeCompressedRolloutEmitsNoBillingMode(t *testing.T) {
	out := Normalize(map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "s1",
		"transcript_path": "/home/u/.codex/sessions/rollout-x.jsonl.zst",
	}, t.TempDir(), time.Now().UTC())
	require.NotNil(t, out)

	assert.Equal(t, true, out["dash0.codex.rollout.compressed"])
	_, present := out["dash0.gen_ai.billing_mode"]
	assert.False(t, present, "an unreadable rollout tells us nothing, not \"unknown\"")
}

// A limit that has not been hit reports null, and a null throttle event is not
// an event — it must not appear on the span at all.
func TestNormalizeOmitsUnreachedThrottleAndAbsentBalance(t *testing.T) {
	out := Normalize(map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "s1",
		"transcript_path": writeRollout(t, `{"plan_type":"free","primary":{"used_percent":5,"window_minutes":43200,"resets_at":1},`+
			`"rate_limit_reached_type":null,"credits":{"has_credits":false,"unlimited":false,"balance":null}}`),
	}, t.TempDir(), time.Now().UTC())
	require.NotNil(t, out)

	assert.Equal(t, "subscription", out["dash0.gen_ai.billing_mode"])
	assert.Equal(t, false, out["dash0.gen_ai.credits.available"])

	_, hasReached := out["dash0.gen_ai.rate_limit.reached_type"]
	assert.False(t, hasReached, "an unreached limit is not a throttle event")
	_, hasBalance := out["dash0.gen_ai.credits.balance"]
	assert.False(t, hasBalance, "an unreported balance is not a balance of zero")
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
