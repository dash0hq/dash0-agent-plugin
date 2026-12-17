// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package devin

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalize(t *testing.T) {
	for _, omit := range []bool{true, false} {
		event := Normalize(map[string]any{
			"hook_event_name": "PostToolUse", "session_id": "session-1", "prompt_id": "prompt-2",
			"tool_name": "mcp__github__create_issue", "tool_input": map[string]any{"title": "private input"},
			"tool_response":      map[string]any{"success": false, "output": "private output", "error": "private error"},
			"new_upstream_field": "must not leak", "model": "unverified-model", "transcript_path": "/not-a-claude-transcript",
		}, omit)
		require.NotNil(t, event)
		assert.Equal(t, "PostToolUseFailure", event["hook_event_name"])
		assert.Equal(t, "create_issue", event["tool_name"])
		assert.Equal(t, "github", event["mcp_server"])
		assert.Equal(t, "prompt-2", event["dash0.devin.prompt.id"])
		assert.Equal(t, "observation", event["dash0.devin.tool.timing"])
		for _, key := range []string{"new_upstream_field", "model", "transcript_path", "tool_use_id", "duration_ms"} {
			assert.NotContains(t, event, key)
		}
		if omit {
			assert.Equal(t, "<REDACTED>", event["error"])
			assert.Equal(t, "<REDACTED>", event["tool_input"])
			assert.Equal(t, "<REDACTED>", event["tool_response"])
		} else {
			assert.Equal(t, "private error", event["error"])
			assert.Equal(t, "private output", event["tool_response"])
		}
	}
	for _, hook := range []string{"PreToolUse", "PermissionRequest", "SessionTitle", "PostCompaction", "unknown"} {
		assert.Nil(t, Normalize(map[string]any{"hook_event_name": hook}, true))
	}
	assert.Nil(t, Normalize(map[string]any{"hook_event_name": "PostToolUse", "tool_name": "exec"}, true), "no success flag is not proof of success")
}
