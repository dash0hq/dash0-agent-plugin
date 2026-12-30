// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Claude Code waits for its hooks, so a turn must not get slower with the
// history earlier turns left in the transcript. The history is made unreadable
// after the first turn: a hook that reads the transcript from the start again
// stops there and reports neither the second turn's model nor its usage.
func TestProcess_HooksReadOnlyWhatWasAddedToTheTranscript(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)
	path := filepath.Join(t.TempDir(), "transcript.jsonl")

	turn := func(n int) string {
		return fmt.Sprintf(`{"type":"user","promptId":"p%[1]d","message":{"role":"user","content":"prompt %[1]d"}}
{"type":"assistant","message":{"id":"m%[1]d","role":"assistant","model":"model-%[1]d","stop_reason":"end_turn","content":[{"type":"text","text":"done"}],"usage":{"input_tokens":1,"output_tokens":%[1]d00}}}
`, n)
	}
	runTurn := func(transcript string) {
		require.NoError(t, os.WriteFile(path, []byte(transcript), 0o644))
		for _, name := range []string{"UserPromptSubmit", "PostToolUse", "Stop"} {
			s.feed(t, map[string]any{"hook_event_name": name, "session_id": "s1", "transcript_path": path, "prompt": "p", "tool_name": "Bash", "tool_use_id": "t"})
		}
	}

	// Rewriting the end of what was read would make the reader start over.
	unchanged := strings.Repeat("\n", 5000) + turn(1)
	runTurn(strings.Repeat("\n", 1000) + unchanged)
	runTurn(strings.Repeat("#", 1000) + unchanged + turn(2))

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 4)
	assert.Equal(t, "100", intAttr(t, (*spans)[1], "gen_ai.usage.output_tokens"))
	assert.True(t, hasStringAttr((*spans)[2].Attributes, "gen_ai.request.model", "model-2"), "the tool span names the second turn's model")
	assert.Equal(t, "200", intAttr(t, (*spans)[3], "gen_ai.usage.output_tokens"))
}
