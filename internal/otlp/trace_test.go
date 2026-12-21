// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dash0hq/dash0-agent-plugin/internal/version"
)

func TestTraceIDFromSessionID(t *testing.T) {
	id := TraceIDFromSessionID("sess-123")
	assert.Len(t, id, 32, "trace ID should be 32 hex characters")

	// Deterministic: same session ID always produces the same trace ID.
	assert.Equal(t, id, TraceIDFromSessionID("sess-123"))

	// Different session IDs produce different trace IDs.
	assert.NotEqual(t, id, TraceIDFromSessionID("sess-456"))
}

func TestGenerateTraceID(t *testing.T) {
	id, err := GenerateTraceID()
	require.NoError(t, err)
	assert.Len(t, id, 32, "trace ID should be 32 hex characters")

	id2, err := GenerateTraceID()
	require.NoError(t, err)
	assert.NotEqual(t, id, id2, "trace IDs should be unique")
}

func TestSpanIDFromSessionID(t *testing.T) {
	id := SpanIDFromSessionID("sess-123")
	assert.Len(t, id, 16, "span ID should be 16 hex characters")

	// Deterministic: same session ID always produces the same span ID.
	assert.Equal(t, id, SpanIDFromSessionID("sess-123"))

	// Different session IDs produce different span IDs.
	assert.NotEqual(t, id, SpanIDFromSessionID("sess-456"))

	// Span ID does not overlap with trace ID from the same session.
	traceID := TraceIDFromSessionID("sess-123")
	assert.NotEqual(t, traceID[:16], id, "span ID should not be a prefix of the trace ID")
}

func TestSpanIDFromAgentID(t *testing.T) {
	id := SpanIDFromAgentID("agent-abc")
	assert.Len(t, id, 16, "span ID should be 16 hex characters")

	// Deterministic: same agent ID always produces the same span ID.
	assert.Equal(t, id, SpanIDFromAgentID("agent-abc"))

	// Different agent IDs produce different span IDs.
	assert.NotEqual(t, id, SpanIDFromAgentID("agent-xyz"))
}

func TestGenerateSpanID(t *testing.T) {
	id, err := GenerateSpanID()
	require.NoError(t, err)
	assert.Len(t, id, 16, "span ID should be 16 hex characters")

	id2, err := GenerateSpanID()
	require.NoError(t, err)
	assert.NotEqual(t, id, id2, "span IDs should be unique")
}

func TestNewSessionSpan(t *testing.T) {
	ts := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	event := map[string]any{
		"hook_event_name": "SessionStart",
		"session_id":      "sess-123",
		"cwd":             "/tmp/project",
	}

	span := NewSessionSpan("abc123traceabc123traceabc123tr", "span1234span1234", ts, event, Config{})

	assert.Equal(t, "abc123traceabc123traceabc123tr", span.TraceID)
	assert.Equal(t, "span1234span1234", span.SpanID)
	assert.Empty(t, span.ParentSpanID)
	assert.Equal(t, "session_start", span.Name)
	assert.Equal(t, SpanKindInternal, span.Kind)
	assert.Equal(t, "1749988800000000000", span.StartTimeUnixNano)
	assert.Equal(t, "1749988800000000000", span.EndTimeUnixNano)
	assert.Equal(t, SpanStatus{Code: 0, Message: ""}, span.Status)
	assert.NotNil(t, span.Events)
	assert.NotNil(t, span.Links)
	assert.Equal(t, "", span.TraceState)

	// Verify event attributes are included (skipping hook_event_name and timestamp).
	assertAttr(t, span.Attributes, "gen_ai.conversation.id", "sess-123")
	assertAttr(t, span.Attributes, "process.working_directory", "/tmp/project")
	assertNoAttr(t, span.Attributes, "hook_event_name")
}

func TestNewToolSpan(t *testing.T) {
	startTime := time.Date(2025, 6, 15, 12, 0, 30, 0, time.UTC)
	endTime := time.Date(2025, 6, 15, 12, 1, 0, 0, time.UTC)
	event := map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "sess-123",
		"tool_name":       "Bash",
		"tool_input":      "ls -la",
	}

	span := NewToolSpan("aabb"+"ccdd"+"eeff"+"0011"+"2233"+"4455"+"6677"+"8899", "span1234span1234", "parentidparentid", startTime, endTime, event, false, Config{})

	assert.Equal(t, "parentidparentid", span.ParentSpanID)
	assert.Equal(t, "execute_tool Bash", span.Name)
	assert.Equal(t, SpanKindInternal, span.Kind)
	assert.Equal(t, "1749988830000000000", span.StartTimeUnixNano)
	assert.Equal(t, "1749988860000000000", span.EndTimeUnixNano)
	assert.Equal(t, SpanStatus{Code: StatusCodeUnset, Message: ""}, span.Status)

	assertAttr(t, span.Attributes, "gen_ai.tool.name", "Bash")
	assertAttr(t, span.Attributes, "gen_ai.tool.call.arguments", "ls -la")
	assertAttr(t, span.Attributes, "gen_ai.operation.name", "execute_tool")
	assertAttr(t, span.Attributes, "gen_ai.tool.type", "function")
}

func TestNewToolSpanFailure(t *testing.T) {
	startTime := time.Date(2025, 6, 15, 12, 0, 30, 0, time.UTC)
	endTime := time.Date(2025, 6, 15, 12, 1, 0, 0, time.UTC)
	event := map[string]any{
		"hook_event_name": "PostToolUseFailure",
		"session_id":      "sess-123",
		"tool_name":       "Bash",
		"error":           "command not found",
	}

	span := NewToolSpan("aabb"+"ccdd"+"eeff"+"0011"+"2233"+"4455"+"6677"+"8899", "span1234span1234", "parentidparentid", startTime, endTime, event, true, Config{})

	assert.Equal(t, "execute_tool Bash", span.Name)
	assert.Equal(t, StatusCodeError, span.Status.Code)
	assert.Equal(t, "command not found", span.Status.Message)
}

func TestNewLLMSpan(t *testing.T) {
	startTime := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	endTime := time.Date(2025, 6, 15, 12, 0, 45, 0, time.UTC)
	event := map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "sess-123",
		"model":           "claude-sonnet-4-20250514",
	}

	span := NewLLMSpan("abc123traceabc123traceabc123tr", "span1234span1234", "parentidparentid", startTime, endTime, event, false, Config{})

	assert.Equal(t, "abc123traceabc123traceabc123tr", span.TraceID)
	assert.Equal(t, "span1234span1234", span.SpanID)
	assert.Equal(t, "parentidparentid", span.ParentSpanID)
	assert.Equal(t, "chat claude-sonnet-4-20250514", span.Name)
	assert.Equal(t, SpanKindInternal, span.Kind)
	assert.Equal(t, "1749988800000000000", span.StartTimeUnixNano)
	assert.Equal(t, "1749988845000000000", span.EndTimeUnixNano)
	assert.Equal(t, SpanStatus{Code: StatusCodeUnset, Message: ""}, span.Status)

	assertAttr(t, span.Attributes, "gen_ai.request.model", "claude-sonnet-4-20250514")
	assertAttr(t, span.Attributes, "gen_ai.conversation.id", "sess-123")
	assertAttr(t, span.Attributes, "gen_ai.operation.name", "chat")
}

// The span name still follows the requested model, which is what the harness
// itself calls the turn.
func TestNewLLMSpanCarriesBothModels(t *testing.T) {
	startTime := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	endTime := time.Date(2025, 6, 15, 12, 0, 45, 0, time.UTC)
	event := map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "sess-123",
		"model":           "auto",
		"response_model":  "gpt-5.6-luna",
	}

	span := NewLLMSpan("abc123traceabc123traceabc123tr", "span1234span1234", "parentidparentid", startTime, endTime, event, false, Config{})

	assertAttr(t, span.Attributes, "gen_ai.request.model", "auto")
	assertAttr(t, span.Attributes, "gen_ai.response.model", "gpt-5.6-luna")
}

func TestNewLLMSpanFailure(t *testing.T) {
	startTime := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	endTime := time.Date(2025, 6, 15, 12, 0, 45, 0, time.UTC)
	event := map[string]any{
		"hook_event_name": "StopFailure",
		"session_id":      "sess-123",
		"model":           "claude-sonnet-4-20250514",
		"error":           "context window exceeded",
	}

	span := NewLLMSpan("abc123traceabc123traceabc123tr", "span1234span1234", "parentidparentid", startTime, endTime, event, true, Config{})

	assert.Equal(t, "chat claude-sonnet-4-20250514", span.Name)
	assert.Equal(t, SpanKindInternal, span.Kind)
	assert.Equal(t, StatusCodeError, span.Status.Code)
	assert.Equal(t, "context window exceeded", span.Status.Message)
}

func TestSendTrace(t *testing.T) {
	var received ExportTracesRequest
	var reqHeaders http.Header
	var reqPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqPath = r.URL.Path
		reqHeaders = r.Header
		body, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(body, &received))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	event := map[string]any{
		"hook_event_name": "SessionStart",
		"session_id":      "sess-123",
	}
	cfg := Config{
		OTLPUrl:   srv.URL,
		AuthToken: "test-token",
		Dataset:   "test-dataset",
		Provider:  "anthropic",
	}
	ts := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	span := NewSessionSpan("aaaabbbbccccddddaaaabbbbccccdddd", "1111222233334444", ts, event, cfg)

	require.NoError(t, SendTrace(span, event, cfg))

	assert.Equal(t, "/v1/traces", reqPath)
	assert.Equal(t, "application/json", reqHeaders.Get("Content-Type"))
	assert.Equal(t, "Bearer test-token", reqHeaders.Get("Authorization"))
	assert.Equal(t, "test-dataset", reqHeaders.Get("Dash0-Dataset"))

	require.Len(t, received.ResourceSpans, 1)
	rs := received.ResourceSpans[0]

	assertAttr(t, rs.Resource.Attributes, "service.name", "claude-code")
	// gen_ai.provider.name is now a span attribute, not a resource attribute.
	assertNoAttr(t, rs.Resource.Attributes, "gen_ai.provider.name")

	require.Len(t, rs.ScopeSpans, 1)
	ss := rs.ScopeSpans[0]
	assert.Equal(t, "dash0-agent-plugin", ss.Scope.Name)
	assert.Equal(t, "dev", ss.Scope.Version)

	require.Len(t, ss.Spans, 1)
	s := ss.Spans[0]
	assert.Equal(t, "aaaabbbbccccddddaaaabbbbccccdddd", s.TraceID)
	assert.Equal(t, "1111222233334444", s.SpanID)
	assert.Equal(t, "session_start", s.Name)
	assert.Equal(t, SpanKindInternal, s.Kind)
	assertAttr(t, s.Attributes, "gen_ai.provider.name", "anthropic")
}

// TestSendTraceResolvesProviderFromModel exercises the Grok Build runtime shape:
// Config.Provider is empty so the provider is inferred from event["model"].
func TestSendTraceResolvesProviderFromModel(t *testing.T) {
	cases := []struct {
		name         string
		model        string
		wantProvider string
		wantAttr     bool
	}{
		{"openai", "gpt-5", "openai", true},
		{"anthropic-via-model", "claude-sonnet-4-5", "anthropic", true},
		{"cursor-auto", "cursor-auto", "grok-build", true},
		{"unknown-model-no-attr", "some-weird-model", "", false},
		{"no-model-no-attr", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var received ExportTracesRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &received)
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			event := map[string]any{
				"hook_event_name": "Stop",
				"session_id":      "sess-cursor",
			}
			if c.model != "" {
				event["model"] = c.model
			}
			cfg := Config{OTLPUrl: srv.URL, AuthToken: "t", Dataset: "d"} // Provider unset (Grok Build)
			start := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
			end := start.Add(time.Second)
			span := NewLLMSpan("aaaabbbbccccddddaaaabbbbccccdddd", "1111222233334444", "", start, end, event, false, cfg)
			require.NoError(t, SendTrace(span, event, cfg))
			require.Len(t, received.ResourceSpans, 1)
			// gen_ai.provider.name is now a span attribute, not a resource attribute.
			assertNoAttr(t, received.ResourceSpans[0].Resource.Attributes, "gen_ai.provider.name")
			spanAttrs := received.ResourceSpans[0].ScopeSpans[0].Spans[0].Attributes
			if c.wantAttr {
				assertAttr(t, spanAttrs, "gen_ai.provider.name", c.wantProvider)
			} else {
				assertNoAttr(t, spanAttrs, "gen_ai.provider.name")
			}
		})
	}
}

func TestNewToolSpanOmitIO(t *testing.T) {
	startTime := time.Date(2025, 6, 15, 12, 0, 30, 0, time.UTC)
	endTime := time.Date(2025, 6, 15, 12, 1, 0, 0, time.UTC)
	event := map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "sess-123",
		"tool_name":       "Bash",
		"tool_input":      "ls -la",
		"tool_response":   "file1.go",
	}

	span := NewToolSpan("aabb"+"ccdd"+"eeff"+"0011"+"2233"+"4455"+"6677"+"8899", "span1234span1234", "parentidparentid", startTime, endTime, event, false, Config{OmitIO: true})

	// Tool name is still present.
	assertAttr(t, span.Attributes, "gen_ai.tool.name", "Bash")
	// Content attributes are present but redacted.
	assertAttr(t, span.Attributes, "gen_ai.tool.call.arguments", "<REDACTED>")
	assertAttr(t, span.Attributes, "gen_ai.tool.call.result", "<REDACTED>")
}

func TestNewLLMSpanOmitIO(t *testing.T) {
	startTime := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	endTime := time.Date(2025, 6, 15, 12, 0, 45, 0, time.UTC)
	event := map[string]any{
		"hook_event_name":        "Stop",
		"session_id":             "sess-123",
		"model":                  "claude-sonnet-4-20250514",
		"prompt":                 "hello",
		"last_assistant_message": "hi there",
	}

	span := NewLLMSpan("abc123traceabc123traceabc123tr", "span1234span1234", "parentidparentid", startTime, endTime, event, false, Config{OmitIO: true})

	// Model is still present.
	assertAttr(t, span.Attributes, "gen_ai.request.model", "claude-sonnet-4-20250514")
	// Content attributes are present but redacted, preserving JSON structure for UI parsing.
	assertAttrContains(t, span.Attributes, "gen_ai.input.messages", `"role":"user"`)
	assertAttrContains(t, span.Attributes, "gen_ai.input.messages", `REDACTED`)
	assertAttrContains(t, span.Attributes, "gen_ai.output.messages", `"role":"assistant"`)
	assertAttrContains(t, span.Attributes, "gen_ai.output.messages", `REDACTED`)
}

// prompt_role overrides the input message's role (default "user"), so an
// agent-injected turn (e.g. Copilot's <system_notification>) renders as an
// assistant-role input message rather than user input — and the override key
// itself is never emitted as an attribute.
func TestNewLLMSpanPromptRole(t *testing.T) {
	start := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	end := time.Date(2025, 6, 15, 12, 0, 45, 0, time.UTC)

	event := map[string]any{
		"hook_event_name": "Stop",
		"session_id":      "sess-1",
		"prompt":          `<system_notification> agent finished`,
		"prompt_role":     "assistant",
	}
	span := NewLLMSpan("abc123traceabc123traceabc123tr", "span1234span1234", "", start, end, event, false, Config{})
	assertAttrContains(t, span.Attributes, "gen_ai.input.messages", `"role":"assistant"`)
	assertAttrContains(t, span.Attributes, "gen_ai.input.messages", "agent finished")
	for _, a := range span.Attributes {
		assert.NotEqual(t, "prompt_role", a.Key, "prompt_role must not be emitted as an attribute")
	}

	// Redaction path keeps the overridden role.
	redacted := NewLLMSpan("abc123traceabc123traceabc123tr", "span1234span1234", "", start, end, map[string]any{
		"session_id":  "sess-1",
		"prompt":      `<system_notification> secret`,
		"prompt_role": "assistant",
	}, false, Config{OmitIO: true})
	assertAttrContains(t, redacted.Attributes, "gen_ai.input.messages", `"role":"assistant"`)
	assertAttrContains(t, redacted.Attributes, "gen_ai.input.messages", "REDACTED")

	// Default (no prompt_role) is still user.
	plain := NewLLMSpan("abc123traceabc123traceabc123tr", "span1234span1234", "", start, end, map[string]any{
		"session_id": "sess-1",
		"prompt":     "hello",
	}, false, Config{})
	assertAttrContains(t, plain.Attributes, "gen_ai.input.messages", `"role":"user"`)
}

func TestNewSessionSpanOmitUserInfoRedactsCwd(t *testing.T) {
	home, _ := os.UserHomeDir()
	ts := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	event := map[string]any{
		"hook_event_name": "SessionStart",
		"session_id":      "sess-123",
		"cwd":             filepath.Join(home, "source", "dash0"),
	}

	span := NewSessionSpan("abc123traceabc123traceabc123tr", "span1234span1234", ts, event, Config{OmitUserInfo: true})

	sep := string(filepath.Separator)
	assertAttr(t, span.Attributes, "process.working_directory", "~"+sep+"source"+sep+"dash0")
	assertAttr(t, span.Attributes, "gen_ai.conversation.id", "sess-123")
}

func TestSendTraceHarnessName(t *testing.T) {
	var received ExportTracesRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(body, &received))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := Config{OTLPUrl: srv.URL, HarnessName: "grok-build"}
	ts := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	span := NewSessionSpan("aaaabbbbccccddddaaaabbbbccccdddd", "1111222233334444", ts, map[string]any{}, cfg)

	require.NoError(t, SendTrace(span, map[string]any{}, cfg))

	// gen_ai.harness.name is now a span attribute, not a resource attribute.
	assertNoAttr(t, received.ResourceSpans[0].Resource.Attributes, "gen_ai.harness.name")
	assertAttr(t, received.ResourceSpans[0].ScopeSpans[0].Spans[0].Attributes, "gen_ai.harness.name", "grok-build")
}

func TestSendTraceNoHarnessNameWhenUnset(t *testing.T) {
	var received ExportTracesRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(body, &received))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := Config{OTLPUrl: srv.URL}
	ts := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	span := NewSessionSpan("aaaabbbbccccddddaaaabbbbccccdddd", "1111222233334444", ts, map[string]any{}, cfg)

	require.NoError(t, SendTrace(span, map[string]any{}, cfg))

	assertNoAttr(t, received.ResourceSpans[0].Resource.Attributes, "gen_ai.harness.name")
	assertNoAttr(t, received.ResourceSpans[0].ScopeSpans[0].Spans[0].Attributes, "gen_ai.harness.name")
}

func TestSendTraceSkipsWhenNotConfigured(t *testing.T) {
	span := Span{Name: "test"}
	assert.NoError(t, SendTrace(span, map[string]any{}, Config{}))
}

func TestSendTraceReturnsErrorOnHTTPFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	span := Span{Name: "test"}
	cfg := Config{OTLPUrl: srv.URL}
	assert.Error(t, SendTrace(span, map[string]any{}, cfg))
}

func TestSendTraceRetries5xx(t *testing.T) {
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	span := Span{Name: "test"}
	cfg := Config{OTLPUrl: srv.URL}
	assert.NoError(t, SendTrace(span, map[string]any{}, cfg))
	assert.Equal(t, 2, attempts, "should retry once on 5xx")
}

func TestSendTraceDoesNotRetry4xx(t *testing.T) {
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	span := Span{Name: "test"}
	cfg := Config{OTLPUrl: srv.URL}
	assert.Error(t, SendTrace(span, map[string]any{}, cfg))
	assert.Equal(t, 1, attempts, "should not retry on 4xx")
}

func TestSpanTeamNameAttribute(t *testing.T) {
	ts := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	startTime := ts
	endTime := ts.Add(time.Minute)
	event := map[string]any{
		"hook_event_name": "SessionStart",
		"session_id":      "sess-123",
		"tool_name":       "Bash",
		"model":           "claude-sonnet-4-20250514",
	}
	cfg := Config{TeamName: "platform"}

	session := NewSessionSpan("abc123traceabc123traceabc123tr", "span1234span1234", ts, event, cfg)
	assertAttr(t, session.Attributes, "dash0.team.name", "platform")

	tool := NewToolSpan("aabbccddeeff00112233445566778899", "span1234span1234", "parentidparentid", startTime, endTime, event, false, cfg)
	assertAttr(t, tool.Attributes, "dash0.team.name", "platform")

	llm := NewLLMSpan("abc123traceabc123traceabc123tr", "span1234span1234", "parentidparentid", startTime, endTime, event, false, cfg)
	assertAttr(t, llm.Attributes, "dash0.team.name", "platform")
}

func TestSpanNoTeamNameAttributeWhenUnset(t *testing.T) {
	ts := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	event := map[string]any{
		"hook_event_name": "SessionStart",
		"session_id":      "sess-123",
	}

	session := NewSessionSpan("abc123traceabc123traceabc123tr", "span1234span1234", ts, event, Config{})
	assertNoAttr(t, session.Attributes, "dash0.team.name")
}

// TestChatSpanRedactsConversationName pins gen_ai.conversation.name to omit_io.
//
// It is the one content-bearing attribute that does not arrive as a hook payload
// field: pipeline.go reads the session title out of the transcript and sets it
// under its final, already-dotted name. So it reached the span through the same
// default-copy path as background_tasks did, and for the same reason: nothing
// listed it. The title is derived from the user's first prompt, so a customer who
// turns content off was shipping a summary of that prompt on every chat span.
func TestChatSpanRedactsConversationName(t *testing.T) {
	ts := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	event := map[string]any{
		"hook_event_name":          "Stop",
		"session_id":               "sess-123",
		"gen_ai.conversation.name": "Fix the OTLP exporter's cost rounding",
	}

	kept := NewLLMSpan("aaaabbbbccccddddaaaabbbbccccdddd", "1111222233334444", "",
		ts, ts, event, false, Config{})
	assertAttr(t, kept.Attributes, "gen_ai.conversation.name",
		"Fix the OTLP exporter's cost rounding")

	omitted := NewLLMSpan("aaaabbbbccccddddaaaabbbbccccdddd", "1111222233334444", "",
		ts, ts, event, false, Config{OmitIO: true})
	assertAttr(t, omitted.Attributes, "gen_ai.conversation.name", "<REDACTED>")
}

// TestSpanReportsReasoningLevel pins the effort payload field to the OTel
// attribute for it. gen_ai.request.reasoning.level is a free-form string, so a
// level outside the convention's examples is reported as sent, not mapped.
func TestSpanReportsReasoningLevel(t *testing.T) {
	ts := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name   string
		effort any
		want   string
	}{
		{name: "the level, not the object", effort: map[string]any{"level": "high"}, want: "high"},
		{name: "a level outside the examples", effort: map[string]any{"level": "xhigh"}, want: "xhigh"},
		{name: "a bare string", effort: "medium", want: "medium"},
		{name: "an unrecognized shape", effort: map[string]any{"unexpected": 1}},
		{name: "absent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := map[string]any{"hook_event_name": "Stop", "session_id": "sess-123"}
			if tc.effort != nil {
				event["effort"] = tc.effort
			}
			span := NewLLMSpan("aaaabbbbccccddddaaaabbbbccccdddd", "1111222233334444", "",
				ts, ts, event, false, Config{})
			if tc.want == "" {
				assertNoAttr(t, span.Attributes, "gen_ai.request.reasoning.level")
			} else {
				assertAttr(t, span.Attributes, "gen_ai.request.reasoning.level", tc.want)
			}
			// Never under the raw payload key, on any of these.
			assertNoAttr(t, span.Attributes, "effort")
		})
	}

	// The payload carries effort on tool events too, and the call ran under it.
	tool := NewToolSpan("aaaabbbbccccddddaaaabbbbccccdddd", "1111222233334444", "5555666677778888",
		ts, ts, map[string]any{
			"hook_event_name": "PostToolUse", "session_id": "sess-123", "tool_name": "Bash",
			"effort": map[string]any{"level": "high"},
		}, false, Config{})
	assertAttr(t, tool.Attributes, "gen_ai.request.reasoning.level", "high")
}

// TestToolSpanKeepsTheEditedFilesBranch pins the division of labour between the
// two ways a tool span learns its repository. Amp resolves a batch context from
// typed tool input the event no longer carries; every other harness has none and
// must fall through to the file named in the event. Collapsing the two — which a
// merge did once — silently puts the launch directory's branch on every Claude
// tool span.
func TestToolSpanKeepsTheEditedFilesBranch(t *testing.T) {
	main, worktree := repoForToolSpan(t)
	// The agent's own directory is the main checkout, as it is when a turn edits
	// a linked worktree by absolute path without ever changing directory.
	t.Chdir(main)

	event := map[string]any{
		"tool_name":  "Edit",
		"tool_input": map[string]any{"file_path": filepath.Join(worktree, "a.txt")},
	}
	span := NewToolSpan(strings.Repeat("a", 32), strings.Repeat("b", 16), strings.Repeat("c", 16),
		time.Unix(1, 0), time.Unix(2, 0), event, false, Config{})
	assert.Equal(t, "feat/x", attrMap(span.Attributes)["dash0.gen_ai.vcs.ref.head.name"],
		"the tool span took the branch of the directory it ran in, not of the file it edited")

	// With a batch context the caller has already chosen the directory, so the
	// file is not consulted and the context wins.
	cfg := Config{}.WithSpanContext()
	span = NewToolSpan(strings.Repeat("a", 32), strings.Repeat("b", 16), strings.Repeat("c", 16),
		time.Unix(1, 0), time.Unix(2, 0), event, false, cfg)
	assert.Equal(t, "main", attrMap(span.Attributes)["dash0.gen_ai.vcs.ref.head.name"],
		"a resolved batch context was overridden by the file the tool named")
}

// repoForToolSpan builds a repository on main with a linked worktree on feat/x.
func repoForToolSpan(t *testing.T) (main, worktree string) {
	t.Helper()
	root := t.TempDir()
	main = filepath.Join(root, "main")
	worktree = filepath.Join(root, "wt")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", main},
		{"-C", main, "remote", "add", "origin", "git@github.com:acme/widgets.git"},
		{"-C", main, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "init"},
		{"-C", main, "worktree", "add", "-q", "-b", "feat/x", worktree},
	} {
		out, err := exec.Command("git", args...).CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
	}
	require.NoError(t, os.WriteFile(filepath.Join(worktree, "a.txt"), []byte("a"), 0o644))
	return main, worktree
}

// The runtimes that build whole trace requests (Amp and Pi) share one
// resource and scope, so the service name a dashboard groups by cannot differ
// between them.
func TestNewTracesRequestWrapsSpansInThePluginResource(t *testing.T) {
	spans := []Span{{Name: "a"}, {Name: "b"}}
	req := NewTracesRequest(Config{AgentName: "pi"}, spans...)
	require.Len(t, req.ResourceSpans, 1)
	rs := req.ResourceSpans[0]
	assert.Equal(t, "service.name", rs.Resource.Attributes[0].Key)
	assert.Equal(t, "pi", *rs.Resource.Attributes[0].Value.StringValue)
	assert.Equal(t, "service.version", rs.Resource.Attributes[1].Key)
	assert.Equal(t, version.Version, *rs.Resource.Attributes[1].Value.StringValue)
	assert.Equal(t, Scope{Name: "dash0-agent-plugin", Version: version.Version}, rs.ScopeSpans[0].Scope)
	assert.Equal(t, spans, rs.ScopeSpans[0].Spans)
}

// A config without an agent name keeps the runtime's own identity. Only a
// config with no harness name either falls back to "claude-code", which is
// what SendTrace sent before the builder existed.
func TestNewTracesRequestFallsBackToTheHarnessName(t *testing.T) {
	serviceName := func(cfg Config) string {
		return *NewTracesRequest(cfg, Span{}).ResourceSpans[0].Resource.Attributes[0].Value.StringValue
	}
	assert.Equal(t, "amp", serviceName(Config{HarnessName: "amp"}))
	assert.Equal(t, "pi", serviceName(Config{HarnessName: "pi"}))
	assert.Equal(t, "my-agent", serviceName(Config{AgentName: "my-agent", HarnessName: "pi"}))
	assert.Equal(t, "claude-code", serviceName(Config{}))
}
