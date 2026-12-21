// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dash0hq/dash0-agent-plugin/internal/identity"
	"github.com/dash0hq/dash0-agent-plugin/internal/vcs"
)

func TestSendLog(t *testing.T) {
	var received ExportLogsRequest
	var reqHeaders http.Header

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/logs", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		reqHeaders = r.Header
		body, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(body, &received))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name":        "PostToolUse",
		"session_id":             "sess-123",
		"cwd":                    "/tmp/project",
		"tool_name":              "Bash",
		"tool_use_id":            "tu-456",
		"tool_input":             map[string]any{"command": "ls"},
		"tool_response":          "file1.go\nfile2.go",
		"timestamp":              "2025-06-15T12:00:00Z",
		"last_assistant_message": "Here are the files.",
	}
	cfg := Config{
		OTLPUrl:   srv.URL,
		AuthToken: "test-token",
		Dataset:   "test-dataset",
	}

	require.NoError(t, SendLog(event, cfg))

	// Verify headers.
	assert.Equal(t, "Bearer test-token", reqHeaders.Get("Authorization"))
	assert.Equal(t, "test-dataset", reqHeaders.Get("Dash0-Dataset"))

	// Verify OTLP structure.
	require.Len(t, received.ResourceLogs, 1)
	rl := received.ResourceLogs[0]

	assertAttr(t, rl.Resource.Attributes, "service.name", "claude-code")

	require.Len(t, rl.ScopeLogs, 1)
	sl := rl.ScopeLogs[0]
	assert.Equal(t, "dash0-agent-plugin", sl.Scope.Name)

	require.Len(t, sl.LogRecords, 1)
	lr := sl.LogRecords[0]

	assert.Equal(t, "INFO", lr.SeverityText)
	assert.Equal(t, 9, lr.SeverityNumber)
	assert.Equal(t, "1749988800000000000", lr.TimeUnixNano)

	// Log body is the hook event name.
	require.NotNil(t, lr.Body.StringValue)
	assert.Equal(t, "PostToolUse", *lr.Body.StringValue)

	// Log record is correlated with the session trace.
	assert.Equal(t, TraceIDFromSessionID("sess-123"), lr.TraceID)
	assert.Equal(t, SpanIDFromSessionID("sess-123"), lr.SpanID)

	// Skipped fields should not appear as attributes.
	assertNoAttr(t, lr.Attributes, "hook_event_name")
	assertNoAttr(t, lr.Attributes, "timestamp")
	assertAttr(t, lr.Attributes, "gen_ai.conversation.id", "sess-123")
	assertAttr(t, lr.Attributes, "process.working_directory", "/tmp/project")
	assertAttr(t, lr.Attributes, "gen_ai.tool.name", "Bash")
	assertAttr(t, lr.Attributes, "gen_ai.tool.call.id", "tu-456")
	assertAttr(t, lr.Attributes, "gen_ai.tool.call.arguments", `{"command":"ls"}`)
	assertAttr(t, lr.Attributes, "gen_ai.tool.call.result", "file1.go\nfile2.go")

	// Transformed fields.
	assertNoAttr(t, lr.Attributes, "last_assistant_message")
	assertAttr(t, lr.Attributes, "gen_ai.output.messages",
		`[{"parts":[{"content":"Here are the files.","type":"text"}],"role":"assistant"}]`)
}

func TestSendLogNoSessionIDOmitsTraceCorrelation(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name": "Notification",
		"message":         "hello",
	}
	cfg := Config{OTLPUrl: srv.URL}

	require.NoError(t, SendLog(event, cfg))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assert.Empty(t, lr.TraceID)
	assert.Empty(t, lr.SpanID)
}

func TestSendLogWithAgentName(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := Config{
		OTLPUrl:   srv.URL,
		AgentName: "my-agent",
	}
	require.NoError(t, SendLog(map[string]any{"event": "test"}, cfg))

	assertAttr(t, received.ResourceLogs[0].Resource.Attributes, "service.name", "my-agent")
	recordAttrs := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0].Attributes
	assertAttr(t, recordAttrs, "gen_ai.agent.name", "my-agent")
}

func TestSendLogHarnessName(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := Config{OTLPUrl: srv.URL, HarnessName: "claude-code"}
	require.NoError(t, SendLog(map[string]any{"event": "test"}, cfg))

	attrs := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0].Attributes
	assertAttr(t, attrs, "gen_ai.harness.name", "claude-code")
}

func TestSendLogNoHarnessNameWhenUnset(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := Config{OTLPUrl: srv.URL}
	require.NoError(t, SendLog(map[string]any{"event": "test"}, cfg))

	assertNoAttr(t, received.ResourceLogs[0].Resource.Attributes, "gen_ai.harness.name")
	assertNoAttr(t, received.ResourceLogs[0].ScopeLogs[0].LogRecords[0].Attributes, "gen_ai.harness.name")
}

func TestSendLogSkipsWhenNotConfigured(t *testing.T) {
	assert.NoError(t, SendLog(map[string]any{"event": "test"}, Config{}))
}

func TestSendLogNoAuthHeaders(t *testing.T) {
	var reqHeaders http.Header

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqHeaders = r.Header
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := Config{OTLPUrl: srv.URL}
	require.NoError(t, SendLog(map[string]any{"event": "test"}, cfg))

	assert.Empty(t, reqHeaders.Get("Authorization"))
	assert.Empty(t, reqHeaders.Get("Dash0-Dataset"))
}

func TestSendLogReturnsErrorOnHTTPFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	cfg := Config{OTLPUrl: srv.URL}
	assert.Error(t, SendLog(map[string]any{"event": "test"}, cfg))
}

func TestIntValAttribute(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name":            "Stop",
		"gen_ai.usage.input_tokens":  int64(100),
		"gen_ai.usage.output_tokens": int64(50),
	}
	cfg := Config{OTLPUrl: srv.URL}

	require.NoError(t, SendLog(event, cfg))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertIntAttr(t, lr.Attributes, "gen_ai.usage.input_tokens", 100)
	assertIntAttr(t, lr.Attributes, "gen_ai.usage.output_tokens", 50)
}

func TestSendLogMinimalEvent(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := Config{OTLPUrl: srv.URL}
	require.NoError(t, SendLog(map[string]any{"foo": "bar"}, cfg))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertAttr(t, lr.Attributes, "foo", "bar")
}

func TestSendLogOmitIO(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name":        "PostToolUse",
		"session_id":             "sess-123",
		"tool_name":              "Bash",
		"tool_input":             map[string]any{"command": "ls"},
		"tool_response":          "file1.go\nfile2.go",
		"last_assistant_message": "Here are the files.",
		"prompt":                 "list files",
	}
	cfg := Config{OTLPUrl: srv.URL, OmitIO: true}

	require.NoError(t, SendLog(event, cfg))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]

	// Non-content attributes are still present.
	assertAttr(t, lr.Attributes, "gen_ai.conversation.id", "sess-123")
	assertAttr(t, lr.Attributes, "gen_ai.tool.name", "Bash")

	// Content attributes are present but redacted.
	// Tool I/O uses plain redaction.
	assertAttr(t, lr.Attributes, "gen_ai.tool.call.arguments", "<REDACTED>")
	assertAttr(t, lr.Attributes, "gen_ai.tool.call.result", "<REDACTED>")
	// Message attributes preserve JSON structure for UI parsing.
	assertAttrContains(t, lr.Attributes, "gen_ai.output.messages", `"role":"assistant"`)
	assertAttrContains(t, lr.Attributes, "gen_ai.output.messages", `REDACTED`)
	assertAttrContains(t, lr.Attributes, "gen_ai.input.messages", `"role":"user"`)
	assertAttrContains(t, lr.Attributes, "gen_ai.input.messages", `REDACTED`)
}

// TestSendLogDropsSessionBookkeeping pins the fields that reached production
// spans because eventAttributes exports anything it does not recognize. The
// payload below is a real Stop event from qa/runs, trimmed to the fields at
// issue: background_tasks carries the Task tool's description, so it also leaked
// content on a key omit_io does not cover.
func TestSendLogDropsSessionBookkeeping(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "sess-123",
		"prompt_id":       "1cfb5631-fc7b-4362-baab-be39d2e6b800",
		"session_crons":   "[]",
		"background_tasks": `[{"agent_type":"general-purpose",` +
			`"description":"Run three sequential bash commands",` +
			`"id":"acf70f365e7ac82ca","status":"running","type":"subagent"}]`,
	}
	require.NoError(t, SendLog(event, Config{OTLPUrl: srv.URL}))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertAttr(t, lr.Attributes, "gen_ai.conversation.id", "sess-123")
	for _, key := range []string{"prompt_id", "session_crons", "background_tasks"} {
		assertNoAttr(t, lr.Attributes, key)
	}
}

// TestSendLogDropsCodexTurnID pins the Codex equivalent of prompt_id. Codex puts
// turn_id on nearly every hook payload, so it reached every chat and
// execute_tool span the plugin produced for a Codex session. The payload below
// is a real Stop event from qa/runs/setup-probe-codex, trimmed to the fields at
// issue. Found by qa/tools/qa-attrs.py on the first Codex QA run, which is the
// check the Claude-side leak of the same shape also came from.
func TestSendLogDropsCodexTurnID(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "01a03954-9276-76e1-b3d9-897ba092f275",
		"turn_id":         "01a03954-92c6-71b2-8f49-c464e52dff27",
	}
	require.NoError(t, SendLog(event, Config{OTLPUrl: srv.URL}))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertAttr(t, lr.Attributes, "gen_ai.conversation.id", "01a03954-9276-76e1-b3d9-897ba092f275")
	assertNoAttr(t, lr.Attributes, "turn_id")
}

// TestSendLogDropsCopilotStopReason pins the Copilot equivalent. Every agentStop
// payload carries stopReason, and it is camelCase, so it reached every Copilot
// chat span unnamespaced. The span's own status already says whether the turn
// ended well. The payload below is a real agentStop event from
// qa/runs/setup-probe-copilot, trimmed to the fields at issue; found by
// qa/tools/qa-attrs.py on the first Copilot QA run, as the Codex leak above was.
func TestSendLogDropsCopilotStopReason(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name":  "Stop",
		"session_id":       "ad6ab0d8-093f-4a85-9fa7-87e0e5480a92",
		"stopReason":       "end_turn",
		"stop_hook_active": false,
		// Interactive sessions add this one. It is a propagation header, and on a
		// span it names a different trace than the span belongs to.
		"traceparent": "00-558ca38a5fd1be05a94cf7002271be76-adc5bef1061afc70-01",
	}
	require.NoError(t, SendLog(event, Config{OTLPUrl: srv.URL}))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertAttr(t, lr.Attributes, "gen_ai.conversation.id", "ad6ab0d8-093f-4a85-9fa7-87e0e5480a92")
	assertNoAttr(t, lr.Attributes, "stopReason")
	assertNoAttr(t, lr.Attributes, "stop_hook_active")
	assertNoAttr(t, lr.Attributes, "traceparent")
}

// TestSendLogDropsGrokBuildBookkeeping pins the Grok Build equivalent. Grok Build puts
// conversation_id, generation_id, cursor_version and workspace_roots on every
// hook payload, and failure_type on postToolUseFailure only, so all five reached
// the spans unnamespaced. Note that conversation_id is not the field the plugin
// reads for the conversation id: session_id is, and the assertion below pins
// that the denial does not take the mapped attribute with it. The payload is a
// real postToolUseFailure event from qa/runs/probe-cursor-tool-failure2, trimmed
// to the fields at issue; found by qa/tools/qa-attrs.py on the first two Grok Build
// QA runs, as the Codex and Copilot leaks above were.
func TestSendLogDropsGrokBuildBookkeeping(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name": "PostToolUseFailure",
		"session_id":      "0ae0d1a2-3b1e-4c8d-9f77-6c2b0f4a5d31",
		"conversation_id": "0ae0d1a2-3b1e-4c8d-9f77-6c2b0f4a5d31",
		"generation_id":   "2f4c8a91-77b3-4e0a-8d15-9b6e3c1f0a24",
		"cursor_version":  "2026.08.31-4057e58",
		"workspace_roots": []any{"/tmp/qa-project"},
		"failure_type":    "toolCallError",
	}
	require.NoError(t, SendLog(event, Config{OTLPUrl: srv.URL}))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertAttr(t, lr.Attributes, "gen_ai.conversation.id", "0ae0d1a2-3b1e-4c8d-9f77-6c2b0f4a5d31")
	for _, key := range []string{
		"conversation_id", "generation_id", "cursor_version", "workspace_roots", "failure_type",
	} {
		assertNoAttr(t, lr.Attributes, key)
	}
}

// TestSendLogDropsUnmappedBookkeeping covers the fields that do not reach a span
// today because InstructionsLoaded maps to no span. Denying them is only useful
// if it holds when that changes, which is what this asserts. "reason" is in the
// same list but was not in the same position: SessionEnd does produce a chat span
// when a trace context is open, so that one was live.
func TestSendLogDropsUnmappedBookkeeping(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name": "InstructionsLoaded",
		"session_id":      "sess-123",
		"file_path":       "/Users/someone/.claude/CLAUDE.md",
		"load_reason":     "startup",
		"memory_type":     "user",
		"reason":          "other",
	}
	require.NoError(t, SendLog(event, Config{OTLPUrl: srv.URL}))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertAttr(t, lr.Attributes, "gen_ai.conversation.id", "sess-123")
	for _, key := range []string{"file_path", "load_reason", "memory_type", "reason"} {
		assertNoAttr(t, lr.Attributes, key)
	}
}

// TestSendLogDropsPromptBookkeeping is the same argument for UserPromptSubmit:
// no span today, so what this pins is the day one appears. prompt is asserted
// present because it is the one field on the event that is meant to travel, and
// sendLLMTrace lifting it is why the others must not come along.
func TestSendLogDropsPromptBookkeeping(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name": "UserPromptSubmit",
		"session_id":      "aed69ea7-1f2c-4b60-9d8e-3a7c05b41e92",
		"prompt":          "summarize the attached file",
		"attachments":     []any{map[string]any{"type": "file", "path": "/Users/someone/notes.md"}},
		"chat_span_id":    "9b6e3c1f0a24d158",
	}
	require.NoError(t, SendLog(event, Config{OTLPUrl: srv.URL}))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertAttr(t, lr.Attributes, "gen_ai.conversation.id", "aed69ea7-1f2c-4b60-9d8e-3a7c05b41e92")
	assertAttr(t, lr.Attributes, "gen_ai.input.messages",
		`[{"parts":[{"content":"summarize the attached file","type":"text"}],"role":"user"}]`)
	for _, key := range []string{"attachments", "chat_span_id"} {
		assertNoAttr(t, lr.Attributes, key)
	}
}

func TestTruncateContent(t *testing.T) {
	t.Run("short content is not truncated", func(t *testing.T) {
		result := truncateContent("hello world")
		assert.Equal(t, "hello world", result)
	})

	t.Run("content at exactly max size is not truncated", func(t *testing.T) {
		exact := strings.Repeat("x", MaxContentBytes)
		result := truncateContent(exact)
		assert.Equal(t, exact, result)
	})

	t.Run("content over max size is truncated with marker", func(t *testing.T) {
		large := strings.Repeat("a", MaxContentBytes+5000)
		result := truncateContent(large)
		assert.True(t, len(result) < len(large), "result should be smaller than input")
		assert.Contains(t, result, "... [truncated,")
		assert.Contains(t, result, "total]")
	})

	t.Run("truncation preserves the beginning of the content", func(t *testing.T) {
		large := "IMPORTANT_PREFIX_" + strings.Repeat("x", MaxContentBytes+1000)
		result := truncateContent(large)
		assert.True(t, strings.HasPrefix(result, "IMPORTANT_PREFIX_"))
	})

	t.Run("empty string is unchanged", func(t *testing.T) {
		assert.Equal(t, "", truncateContent(""))
	})
}

func TestToolIOTruncatedInSpan(t *testing.T) {
	largeOutput := strings.Repeat("Z", MaxContentBytes+5000)

	event := map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "sess-trunc",
		"tool_name":       "Bash",
		"tool_input":      largeOutput,
		"tool_response":   largeOutput,
	}

	cfg := Config{OmitIO: false}
	span := NewToolSpan("aabbccdd"+"eeff0011"+"22334455"+"66778899", "span1234span1234", "parentidparentid",
		time.Now().Add(-100*time.Millisecond), time.Now(), event, false, cfg)

	for _, a := range span.Attributes {
		if a.Key == "gen_ai.tool.call.arguments" || a.Key == "gen_ai.tool.call.result" {
			assert.LessOrEqual(t, len(*a.Value.StringValue), MaxContentBytes+100,
				"attribute %s should be truncated", a.Key)
			assert.Contains(t, *a.Value.StringValue, "... [truncated,")
		}
	}
}

func assertNoAttr(t *testing.T, attrs []Attribute, key string) {
	t.Helper()
	for _, a := range attrs {
		if a.Key == key {
			t.Errorf("attribute %s should not be present", key)
			return
		}
	}
}

func assertAttr(t *testing.T, attrs []Attribute, key, want string) {
	t.Helper()
	for _, a := range attrs {
		if a.Key == key {
			require.NotNil(t, a.Value.StringValue, "attribute %s: stringValue is nil", key)
			assert.Equal(t, want, *a.Value.StringValue, "attribute %s", key)
			return
		}
	}
	t.Errorf("attribute %s not found", key)
}

func assertAttrContains(t *testing.T, attrs []Attribute, key, substr string) {
	t.Helper()
	for _, a := range attrs {
		if a.Key == key {
			require.NotNil(t, a.Value.StringValue, "attribute %s: stringValue is nil", key)
			assert.Contains(t, *a.Value.StringValue, substr, "attribute %s should contain %q", key, substr)
			return
		}
	}
	t.Errorf("attribute %s not found", key)
}

func assertIntAttr(t *testing.T, attrs []Attribute, key string, want int64) {
	t.Helper()
	for _, a := range attrs {
		if a.Key == key {
			require.NotNil(t, a.Value.IntValue, "attribute %s: intValue is nil", key)
			assert.Equal(t, strconv.FormatInt(want, 10), *a.Value.IntValue, "attribute %s", key)
			return
		}
	}
	t.Errorf("attribute %s not found", key)
}

func TestSendLogOmitUserInfoRedactsCwd(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	home, _ := os.UserHomeDir()

	event := map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "sess-123",
		"cwd":             filepath.Join(home, "source", "my-project"),
		"tool_name":       "Bash",
	}
	cfg := Config{OTLPUrl: srv.URL, OmitUserInfo: true}

	require.NoError(t, SendLog(event, cfg))

	sep := string(filepath.Separator)
	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertAttr(t, lr.Attributes, "process.working_directory", "~"+sep+"source"+sep+"my-project")
	assertAttr(t, lr.Attributes, "gen_ai.tool.name", "Bash")
}

func TestSendLogOmitUserInfoCwdOutsideHome(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	outside := filepath.Join(string(filepath.Separator), "opt", "ci", "workspace")
	event := map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "sess-123",
		"cwd":             outside,
		"tool_name":       "Bash",
	}
	cfg := Config{OTLPUrl: srv.URL, OmitUserInfo: true}

	require.NoError(t, SendLog(event, cfg))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertAttr(t, lr.Attributes, "process.working_directory", outside)
}

func TestSendLogMapsUserEmailAttribute(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name": "SessionStart",
		"session_id":      "sess-456",
		"user_email":      "alice@example.com",
	}
	cfg := Config{OTLPUrl: srv.URL}

	require.NoError(t, SendLog(event, cfg))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	assertAttr(t, lr.Attributes, "user.email", "alice@example.com")
	for _, a := range lr.Attributes {
		assert.NotEqual(t, "user_email", a.Key, "raw user_email key should not appear")
	}
}

func TestSendLogOmitUserInfoDropsUserEmail(t *testing.T) {
	var received ExportLogsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &received)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name": "SessionStart",
		"session_id":      "sess-456",
		"user_email":      "alice@example.com",
	}
	cfg := Config{OTLPUrl: srv.URL, OmitUserInfo: true}

	require.NoError(t, SendLog(event, cfg))

	lr := received.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	for _, a := range lr.Attributes {
		assert.NotEqual(t, "user.email", a.Key)
		assert.NotEqual(t, "user_email", a.Key)
	}
}

func TestSessionSpanOmitUserInfoDropsGrokBuildUserEmail(t *testing.T) {
	pinIdentity(t, identity.Info{})
	event := map[string]any{
		"hook_event_name": "SessionStart",
		"session_id":      "sess-456",
		"user_email":      "alice@example.com",
	}

	span := NewSessionSpan("trace", "span", time.Now(), event, Config{OmitUserInfo: true})

	assert.NotContains(t, attrMap(span.Attributes), "user.email")
}

// redactHomeDir runs filepath.Clean, so its output uses the platform separator.
// These cases build both input and expectation from filepath so they hold on
// Windows, where a hardcoded "/" would not survive the Clean.
func TestRedactHomeDir(t *testing.T) {
	home, _ := os.UserHomeDir()
	sep := string(filepath.Separator)

	t.Run("replaces home prefix with tilde", func(t *testing.T) {
		result := redactHomeDir(filepath.Join(home, "projects", "myapp"))
		assert.Equal(t, "~"+sep+"projects"+sep+"myapp", result)
	})

	t.Run("exact home dir becomes tilde", func(t *testing.T) {
		result := redactHomeDir(home)
		assert.Equal(t, "~", result)
	})

	t.Run("path outside home is unchanged", func(t *testing.T) {
		outside := filepath.Join(sep, "opt", "ci", "workspace")
		result := redactHomeDir(outside)
		assert.Equal(t, outside, result)
	})

	t.Run("partial prefix match is not redacted", func(t *testing.T) {
		sibling := filepath.Join(home+"-extra", "projects")
		result := redactHomeDir(sibling)
		assert.Equal(t, sibling, result)
	})
}

func TestRedactHomeDirUsesPlatformCaseRules(t *testing.T) {
	home := filepath.Join(t.TempDir(), "Alice")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	differentCase := strings.ToUpper(home)
	for _, suffix := range []string{"", "workspace"} {
		path := filepath.Join(differentCase, suffix)
		want := path
		if runtime.GOOS == "windows" {
			want = filepath.Join("~", suffix)
		}
		require.Equal(t, want, redactHomeDir(path))
	}
	sibling := filepath.Join(differentCase+"-other", "workspace")
	require.Equal(t, sibling, redactHomeDir(sibling))
}

func TestHashIdentity(t *testing.T) {
	t.Run("produces stable 16-char hex output", func(t *testing.T) {
		result := hashIdentity("Guy Moses")
		assert.Len(t, result, 16)
		assert.Equal(t, result, hashIdentity("Guy Moses"))
	})

	t.Run("different inputs produce different hashes", func(t *testing.T) {
		assert.NotEqual(t, hashIdentity("Alice"), hashIdentity("Bob"))
	})

	t.Run("empty string still produces a hash", func(t *testing.T) {
		result := hashIdentity("")
		assert.Len(t, result, 16)
	})
}

func TestConfigValidateURL(t *testing.T) {
	for _, tc := range []struct {
		name    string
		url     string
		want    bool
		wantURL string // the value left in the Config afterwards
	}{
		{"valid https host", "https://ingress.eu-west-1.aws.dash0.com", true, "https://ingress.eu-west-1.aws.dash0.com"},
		{"valid with port and path", "http://localhost:4318/v1/traces", true, "http://localhost:4318/v1/traces"},
		{"empty stays empty", "", false, ""},
		{"no scheme is cleared", "ingress.dash0.com:4318", false, ""},
		{"no host is cleared", "https://", false, ""},
		{"malformed is cleared", "http://%zz", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{OTLPUrl: tc.url}
			assert.Equal(t, tc.want, cfg.ValidateURL())
			// Clearing is the mechanism that disables export, so the resulting
			// value matters as much as the bool.
			assert.Equal(t, tc.wantURL, cfg.OTLPUrl)
		})
	}
}

// A cleared URL must actually stop the exporters, which is the whole point of
// clearing it rather than only reporting false.
func TestConfigValidateURLClearingStopsExport(t *testing.T) {
	var got int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	good := Config{OTLPUrl: srv.URL, AuthToken: "t"}
	require.True(t, good.ValidateURL())
	require.NoError(t, SendLog(map[string]any{"hook_event_name": "SessionStart"}, good))
	require.Equal(t, 1, got, "a valid URL must reach the endpoint")

	bad := Config{OTLPUrl: "not a url", AuthToken: "t"}
	require.False(t, bad.ValidateURL())
	require.NoError(t, SendLog(map[string]any{"hook_event_name": "SessionStart"}, bad))
	assert.Equal(t, 1, got, "a cleared URL must send nothing")
}

func TestOTLPDebugReportsHTTPOutcomeWithoutCredentials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("PRIVATE response"))
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "debug.log")
	cfg := Config{OTLPUrl: srv.URL, AuthToken: "PRIVATE token", Debug: true, DebugFile: file}
	require.Error(t, sendOTLP(cfg, "/v1/traces", []byte("PRIVATE payload")))
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Contains(t, string(data), `"phase":"start"`)
	require.Contains(t, string(data), `"phase":"finish","status":401`)
	require.Contains(t, string(data), `"elapsed_ms":`)
	require.NotContains(t, string(data), "PRIVATE")
}

// WithVCSDir reads a memoized slice, so appending identity onto it directly
// would write into that slice's spare capacity and hand every later span
// resolving the same directory the same slots to overwrite. Harmless only for
// as long as identity is identical on every span, which is not a property
// anything here guarantees.
func TestWithVCSDirDoesNotShareTheMemoizedSlice(t *testing.T) {
	ResetVCSDirCache()
	// Six attributes, which is what a repository on a host parseProvider does
	// not classify produces, so the memoized slice lands at len 6 of cap 8.
	// With OmitUserInfo the two identity attributes then fit exactly in that
	// spare capacity, which is the case where appending onto the cached slice
	// writes into memory a later span is also handed. Seven attributes leave
	// one spare slot, too few to fit, and the bug hides behind a reallocation.
	detectVCSAt = func(string) *vcs.Info {
		return &vcs.Info{
			RepositoryURLFull: "https://custom-git.example.com/team/x",
			RepositoryName:    "x",
			OwnerName:         "team",
			RefHeadName:       "main",
			RefHeadRevision:   "abc123",
			RefHeadType:       "branch",
		}
	}
	t.Cleanup(func() { detectVCSAt = vcs.DetectAt })
	// Pinned, not read from the host: a CI runner has no git identity and no
	// resolvable account, so the real resolver returns nothing there and the
	// spare-capacity arrangement this test depends on never arises.
	pinIdentity(t, identity.Info{Name: "Guy Moses", Source: identity.SourceGit})
	cfg := Config{OmitUserInfo: true}
	require.Len(t, vcsSpanAttributesAt("/repo"), 6, "precondition: the memoized slice has spare capacity")
	require.Len(t, identitySpanAttributes(cfg), 2, "precondition: identity fits in it")

	first := cfg.WithVCSDir("/repo")
	second := cfg.WithVCSDir("/repo")
	require.Equal(t, *first.spanContext, *second.spanContext)

	// Same contents, and they must not be the same memory: one span's
	// attributes are not another's to overwrite.
	before := append([]Attribute(nil), *second.spanContext...)
	(*first.spanContext)[len(*first.spanContext)-1] = strAttr("clobbered", "yes")
	require.Equal(t, before, *second.spanContext, "writing one span's attributes changed another's")
}
