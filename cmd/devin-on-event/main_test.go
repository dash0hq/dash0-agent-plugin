// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dash0hq/dash0-agent-plugin/internal/otlp"
	"github.com/dash0hq/dash0-agent-plugin/internal/source/devin"
)

func TestInterleavedTurns(t *testing.T) {
	var mu sync.Mutex
	var spans []otlp.Span
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req otlp.ExportTracesRequest
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &req); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		for _, resource := range req.ResourceSpans {
			for _, scope := range resource.ScopeSpans {
				spans = append(spans, scope.Spans...)
			}
		}
	}))
	defer server.Close()
	cfg := otlp.Config{OTLPUrl: server.URL, HarnessName: "devin", AgentName: "devin", OmitIO: true}
	dir := t.TempDir()
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	send := func(hook, prompt string, seconds int) {
		t.Helper()
		event := devin.Normalize(map[string]any{
			"hook_event_name": hook, "session_id": "session-1", "prompt_id": prompt,
			"prompt": "private prompt", "tool_name": "exec", "tool_input": map[string]any{"command": "echo private"},
			"tool_response":          map[string]any{"success": true, "output": "private result"},
			"last_assistant_message": "private response",
		}, true)
		require.NoError(t, process(event, cfg, dir, start.Add(time.Duration(seconds)*time.Second)))
	}
	send("UserPromptSubmit", "one", 0)
	send("UserPromptSubmit", "two", 1)
	send("PostToolUse", "one", 2)
	send("Stop", "one", 3)
	send("PostToolUse", "two", 4)
	send("Stop", "two", 7)
	send("Stop", "one", 8)
	send("PostToolUse", "missing", 9)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, spans, 4)
	assert.Equal(t, spans[0].TraceID, spans[1].TraceID)
	assert.Equal(t, spans[0].ParentSpanID, spans[1].SpanID)
	assert.Equal(t, spans[2].TraceID, spans[3].TraceID)
	assert.Equal(t, spans[2].ParentSpanID, spans[3].SpanID)
	assert.NotEqual(t, spans[1].TraceID, spans[3].TraceID)
	assert.Equal(t, start.UnixNano(), mustNano(t, spans[1].StartTimeUnixNano))
	assert.Equal(t, start.Add(time.Second).UnixNano(), mustNano(t, spans[3].StartTimeUnixNano))
	assert.Equal(t, spans[0].StartTimeUnixNano, spans[0].EndTimeUnixNano)
	encoded, err := json.Marshal(spans)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "private")
	assert.NotContains(t, string(encoded), "gen_ai.usage.")
	assert.NotContains(t, string(encoded), "gen_ai.request.model")
	assert.NotContains(t, string(encoded), "gen_ai.provider.name")
	assert.Contains(t, string(encoded), "gen_ai.conversation.id")

	// Cloud emits no SessionEnd. Completed turns must remove their scratch logs.
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		require.NoError(t, err)
		assert.False(t, strings.HasSuffix(path, ".jsonl"))
		return nil
	}))
}

func mustNano(t *testing.T, value string) int64 {
	t.Helper()
	var result int64
	require.NoError(t, json.Unmarshal([]byte(value), &result))
	return result
}
