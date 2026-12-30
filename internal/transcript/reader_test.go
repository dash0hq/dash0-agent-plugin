// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package transcript

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readTranscript reads path the way a single hook does, then again the way a
// session does: the file grows a few bytes at a time, and after each step a new
// Reader continues from the state the previous one stored. Both must end in the
// same state, so every test that uses the helpers below also covers resuming at
// arbitrary points, including in the middle of an entry.
func readTranscript(path string) (*Reader, error) {
	dir, err := os.MkdirTemp("", "transcript-reader")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	whole := OpenReader(path, dir)
	if err := whole.Refresh(); err != nil {
		return whole, err
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	growing := filepath.Join(dir, "growing.jsonl")
	const step = 41
	for end := 0; ; end += step {
		end = min(end, len(content))
		if err := os.WriteFile(growing, content[:end], 0o644); err != nil {
			return nil, err
		}
		resumed := OpenReader(growing, dir)
		if err := resumed.Refresh(); err != nil {
			return nil, err
		}
		if end < len(content) {
			continue
		}
		want, _ := json.Marshal(whole.state)
		got, _ := json.Marshal(resumed.state)
		if !bytes.Equal(want, got) {
			panic(fmt.Sprintf("resumed reads differ from one full read\nfull:    %s\nresumed: %s", want, got))
		}
		return whole, nil
	}
}

// The functions from here to HasAssistantEntry exist only in tests. They keep the
// names of the package's former exported functions, so the tests written for
// those run unchanged against Reader.

func ReadTurnUsage(path string) (*Usage, error) {
	r, err := readTranscript(path)
	return r.TurnUsage(), err
}

func TurnComplete(path string) (bool, error) {
	r, err := readTranscript(path)
	return r.TurnComplete(), err
}

func ReadSessionTitle(path string) string {
	r, _ := readTranscript(path)
	return r.SessionTitle()
}

func ReadTurnSkillCommand(path string) string {
	r, _ := readTranscript(path)
	return r.TurnSkillCommand()
}

func ReadCurrentTurnModel(path string) (string, bool) {
	r, _ := readTranscript(path)
	return r.TurnModel()
}

func ReadModel(path string) string {
	model, _ := ReadCurrentTurnModel(path)
	return model
}

func HasAssistantEntry(path string) bool {
	_, has := ReadCurrentTurnModel(path)
	return has
}

func usageTurn(n, outputTokens int) string {
	return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":"prompt %[1]d"}}
{"type":"assistant","message":{"id":"m%[1]d","role":"assistant","model":"model-%[1]d","stop_reason":"end_turn","content":[{"type":"text","text":"done"}],"usage":{"output_tokens":%[2]d}}}
`, n, outputTokens)
}

func TestRefreshStartsOverWhenTheTranscriptWasRewritten(t *testing.T) {
	original := usageTurn(1, 10) + usageTurn(2, 20)
	// Fields that repeat on every entry can end it with the same bytes.
	sameEnding := func(n, outputTokens int) string {
		return strings.TrimSuffix(usageTurn(n, outputTokens), "}\n") + `,"cwd":"/` + strings.Repeat("d", 300) + "\"}\n"
	}

	for name, tc := range map[string]struct{ original, rewritten string }{
		"shorter":                     {original, usageTurn(3, 30)},
		"longer":                      {original, usageTurn(3, 30) + usageTurn(4, 40) + usageTurn(5, 50)},
		"same length and same ending": {sameEnding(1, 10), sameEnding(3, 30)},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "transcript.jsonl")
			require.NoError(t, os.WriteFile(path, []byte(tc.original), 0o644))
			require.NoError(t, OpenReader(path, dir).Refresh())

			require.NoError(t, os.WriteFile(path, []byte(tc.rewritten), 0o644))
			resumed := OpenReader(path, dir)
			require.NoError(t, resumed.Refresh())
			fresh := OpenReader(path, t.TempDir())
			require.NoError(t, fresh.Refresh())

			assert.Equal(t, fresh.TurnUsage(), resumed.TurnUsage())
			assert.False(t, resumed.state.Counted["m1"], "nothing from the old content is kept")
		})
	}
}

func TestRefreshOnAMissingTranscriptDropsEarlierAnswers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(usageTurn(1, 10)), 0o644))
	require.NoError(t, OpenReader(path, dir).Refresh())
	require.NoError(t, os.Remove(path))

	r := OpenReader(path, dir)
	require.Error(t, r.Refresh())
	assert.Nil(t, r.TurnUsage(), "the last turn's usage must not be reported again")
}

func TestUnusableStoredStateReadsFromTheStart(t *testing.T) {
	for name, damage := range map[string]func(string) string{
		"torn": func(s string) string { return s[:len(s)/2] },
		"another plugin version": func(s string) string {
			return strings.Replace(s, `"PluginVersion":"dev"`, `"PluginVersion":"0.0.1"`, 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "transcript.jsonl")
			require.NoError(t, os.WriteFile(path, []byte(usageTurn(1, 10)), 0o644))
			first := OpenReader(path, dir)
			require.NoError(t, first.Refresh())

			stored, err := os.ReadFile(first.statePath)
			require.NoError(t, err)
			damaged := damage(string(stored))
			require.NotEqual(t, string(stored), damaged)
			require.NoError(t, os.WriteFile(first.statePath, []byte(damaged), 0o644))

			r := OpenReader(path, dir)
			assert.Zero(t, r.state.Offset)
			require.NoError(t, r.Refresh())
			assert.Equal(t, int64(10), r.TurnUsage().OutputTokens)
		})
	}
}
