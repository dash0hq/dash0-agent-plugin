// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dash0hq/dash0-agent-plugin/internal/otlp"
)

// usageTotals are the token counts a cost view prices, summed over spans or
// over a transcript's distinct API calls.
type usageTotals struct {
	Input, Output, CacheWrite, CacheRead, CacheWrite5m, CacheWrite1h, Reasoning int64
}

var usageAttrKeys = map[string]func(*usageTotals) *int64{
	"gen_ai.usage.input_tokens":                                   func(u *usageTotals) *int64 { return &u.Input },
	"gen_ai.usage.output_tokens":                                  func(u *usageTotals) *int64 { return &u.Output },
	"gen_ai.usage.cache_creation.input_tokens":                    func(u *usageTotals) *int64 { return &u.CacheWrite },
	"gen_ai.usage.cache_read.input_tokens":                        func(u *usageTotals) *int64 { return &u.CacheRead },
	"dash0.gen_ai.usage.cache_creation.ephemeral_5m.input_tokens": func(u *usageTotals) *int64 { return &u.CacheWrite5m },
	"dash0.gen_ai.usage.cache_creation.ephemeral_1h.input_tokens": func(u *usageTotals) *int64 { return &u.CacheWrite1h },
	"gen_ai.usage.reasoning.output_tokens":                        func(u *usageTotals) *int64 { return &u.Reasoning },
}

func sumSpanUsage(t *testing.T, spans []otlp.Span) usageTotals {
	t.Helper()
	var total usageTotals
	for _, span := range spans {
		for _, a := range span.Attributes {
			field, ok := usageAttrKeys[a.Key]
			if !ok || a.Value.IntValue == nil {
				continue
			}
			n, err := strconv.ParseInt(*a.Value.IntValue, 10, 64)
			require.NoError(t, err)
			*field(&total) += n
		}
	}
	return total
}

// transcriptCallUsage sums a transcript's usage the way the bill does: once per
// message id, with the call's last entry winning. It is written independently
// of internal/transcript so the expectation does not share the code under test.
func transcriptCallUsage(t *testing.T, path string) usageTotals {
	t.Helper()
	type usage struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreation            struct {
			FiveMin int64 `json:"ephemeral_5m_input_tokens"`
			OneHour int64 `json:"ephemeral_1h_input_tokens"`
		} `json:"cache_creation"`
		OutputTokensDetails struct {
			Thinking int64 `json:"thinking_tokens"`
		} `json:"output_tokens_details"`
	}
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	last := map[string]usage{}
	var order []string
	for _, line := range splitLines(data) {
		var entry struct {
			Type    string `json:"type"`
			Message *struct {
				ID    string `json:"id"`
				Usage *usage `json:"usage"`
			} `json:"message"`
		}
		require.NoError(t, json.Unmarshal(line, &entry))
		if entry.Type != "assistant" || entry.Message == nil || entry.Message.Usage == nil {
			continue
		}
		if _, seen := last[entry.Message.ID]; !seen {
			order = append(order, entry.Message.ID)
		}
		last[entry.Message.ID] = *entry.Message.Usage
	}
	var total usageTotals
	for _, id := range order {
		u := last[id]
		total.Input += u.InputTokens
		total.Output += u.OutputTokens
		total.CacheWrite += u.CacheCreationInputTokens
		total.CacheRead += u.CacheReadInputTokens
		total.CacheWrite5m += u.CacheCreation.FiveMin
		total.CacheWrite1h += u.CacheCreation.OneHour
		total.Reasoning += u.OutputTokensDetails.Thinking
	}
	return total
}

func splitLines(data []byte) [][]byte {
	var lines [][]byte
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if len(sc.Bytes()) > 0 {
			lines = append(lines, append([]byte(nil), sc.Bytes()...))
		}
	}
	return lines
}

// replayFixture plays a session from testdata/usage. Each line is either a
// transcript entry, appended to the transcript, or a {"hook": ...} marker, fed
// to Process at that point with the transcript as it stands. The fixtures are
// synthetic, using the entry shapes Claude Code writes (compact_boundary,
// isCompactSummary, "Stop hook feedback", "[Request interrupted by user]").
//
// It returns the transcript it wrote, for the expected totals.
func replayFixture(t *testing.T, s *setup, fixture, sessionID string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "usage", fixture))
	require.NoError(t, err)

	tp := filepath.Join(t.TempDir(), "transcript.jsonl")
	require.NoError(t, os.WriteFile(tp, nil, 0o644))
	s.feed(t, map[string]any{"hook_event_name": "SessionStart", "session_id": sessionID, "transcript_path": tp})

	f, err := os.OpenFile(tp, os.O_APPEND|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()

	for _, line := range splitLines(data) {
		var marker map[string]any
		require.NoError(t, json.Unmarshal(line, &marker))
		name, isHook := marker["hook"].(string)
		if !isHook {
			_, err := f.Write(append(line, '\n'))
			require.NoError(t, err)
			continue
		}
		event := map[string]any{"hook_event_name": name, "session_id": sessionID, "transcript_path": tp}
		for k, v := range marker {
			if k != "hook" {
				event[k] = v
			}
		}
		s.feed(t, event)
	}
	return tp
}

// Each fixture reproduces one way the turn-boundary reader lost usage. Every one of them failed before the usage ledger: the sum
// over all emitted chat spans fell short of the transcript's distinct calls.
func TestProcess_ReportsEveryBilledCallOnce(t *testing.T) {
	cases := []struct {
		fixture string
		spans   int
		why     string
	}{
		{"compaction.jsonl", 1,
			"an auto-compaction summary is a string user entry, so the Stop read only the calls after it"},
		{"goal_continuation.jsonl", 3,
			"a /goal Stop hook continues the turn without UserPromptSubmit, and the continuation's Stop found no trace context"},
		{"midturn_message.jsonl", 1,
			"a message typed while Claude works is a string user entry, so the calls before it were reset"},
		{"interrupt.jsonl", 1,
			"Esc fires no Stop, so the next prompt reset the interrupted turn's calls"},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			url, spans, mu := mockOTLPServer(t)
			s := newSetup(t, url)

			tp := replayFixture(t, s, tc.fixture, "sess-1")

			mu.Lock()
			defer mu.Unlock()
			assert.Len(t, *spans, tc.spans)
			assert.Equal(t, transcriptCallUsage(t, tp), sumSpanUsage(t, *spans), tc.why)
		})
	}
}

// The continuation span opens its own trace, starting at the Stop it continued
// from, so it neither overlaps the reported turn nor gets that turn's prompt.
func TestProcess_GoalContinuationGetsItsOwnTrace(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)

	replayFixture(t, s, "goal_continuation.jsonl", "sess-1")

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 3)
	first, second, third := (*spans)[0], (*spans)[1], (*spans)[2]
	assert.NotEqual(t, first.TraceID, second.TraceID)
	assert.NotEqual(t, second.TraceID, third.TraceID)
	assert.Equal(t, first.EndTimeUnixNano, second.StartTimeUnixNano,
		"the continuation starts where the stopped turn ended")
	assert.Equal(t, second.EndTimeUnixNano, third.StartTimeUnixNano)
	assert.Equal(t, "1200", intAttr(t, second, "gen_ai.usage.output_tokens"), "g2 + g3")
	assert.Equal(t, "200", intAttr(t, third, "gen_ai.usage.output_tokens"), "g4")
}

// A Stop with no turn open and nothing new in the transcript still sends
// nothing — the continuation path must not invent empty spans.
func TestProcess_ContextlessStopWithNothingNewSendsNothing(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)

	tp := replayFixture(t, s, "compaction.jsonl", "sess-1")
	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})
	s.feed(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": "sess-1", "transcript_path": tp})

	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, *spans, 1)
}

// A continuation that never reaches its Stop (the session ends first) is
// flushed at SessionEnd rather than lost.
func TestProcess_SessionEndFlushesUnreportedUsage(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)

	tp := replayFixture(t, s, "compaction.jsonl", "sess-1")
	late := `{"type":"assistant","message":{"id":"msg_late","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"x"}],"usage":{"input_tokens":1,"output_tokens":77,"cache_creation_input_tokens":0,"cache_read_input_tokens":0}}}`
	f, err := os.OpenFile(tp, os.O_APPEND|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	_, err = f.WriteString(late + "\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	s.feed(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": "sess-1", "transcript_path": tp})

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 2)
	assert.Equal(t, "77", intAttr(t, (*spans)[1], "gen_ai.usage.output_tokens"))
	assert.Equal(t, transcriptCallUsage(t, tp), sumSpanUsage(t, *spans))
}

// Resuming a session after SessionEnd removed its directory must not bill the
// history the earlier spans already carry: SessionStart seeds the ledger with
// everything already in the transcript.
func TestProcess_ResumedSessionDoesNotReportHistoryAgain(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)

	tp := replayFixture(t, s, "compaction.jsonl", "sess-1")
	s.feed(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": "sess-1", "transcript_path": tp})

	s.feed(t, map[string]any{"hook_event_name": "SessionStart", "session_id": "sess-1", "source": "resume", "transcript_path": tp})
	s.feed(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "sess-1", "prompt": "next"})
	appendLines(t, tp,
		`{"type":"user","message":{"role":"user","content":"next"}}`,
		`{"type":"assistant","message":{"id":"msg_resumed","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":2,"output_tokens":20,"cache_creation_input_tokens":0,"cache_read_input_tokens":0}}}`,
	)
	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 2)
	assert.Equal(t, "20", intAttr(t, (*spans)[1], "gen_ai.usage.output_tokens"))
}

// A session that started under a plugin version without the ledger has no
// ledger file. Its first flush keeps the turn-boundary rule, so the earlier
// turns' spans are not repeated, and every later flush uses the ledger.
func TestProcess_SessionWithoutLedgerSwitchesWithoutDoubleCounting(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)

	tp := filepath.Join(t.TempDir(), "transcript.jsonl")
	appendLines(t, tp,
		`{"type":"user","message":{"role":"user","content":"first"}}`,
		`{"type":"assistant","message":{"id":"msg_1","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"a"}],"usage":{"input_tokens":1,"output_tokens":1000,"cache_creation_input_tokens":0,"cache_read_input_tokens":0}}}`,
		`{"type":"user","message":{"role":"user","content":"second"}}`,
		`{"type":"assistant","message":{"id":"msg_2","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"b"}],"usage":{"input_tokens":1,"output_tokens":30,"cache_creation_input_tokens":0,"cache_read_input_tokens":0}}}`,
	)
	// No SessionStart: the session predates the ledger.
	s.feed(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "sess-1", "prompt": "second"})
	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})

	s.feed(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "sess-1", "prompt": "third"})
	appendLines(t, tp,
		`{"type":"user","message":{"role":"user","content":"third"}}`,
		`{"type":"assistant","message":{"id":"msg_3","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"c"}],"usage":{"input_tokens":1,"output_tokens":5,"cache_creation_input_tokens":0,"cache_read_input_tokens":0}}}`,
	)
	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 2)
	assert.Equal(t, "30", intAttr(t, (*spans)[0], "gen_ai.usage.output_tokens"), "first flush: the current turn only")
	assert.Equal(t, "5", intAttr(t, (*spans)[1], "gen_ai.usage.output_tokens"), "then: only what is new")
}

func appendLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	for _, l := range lines {
		_, err := f.WriteString(l + "\n")
		require.NoError(t, err)
	}
}

func assistantLine(id string, output int) string {
	return `{"type":"assistant","message":{"id":"` + id + `","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"x"}],"usage":{"input_tokens":1,"output_tokens":` + strconv.Itoa(output) + `,"cache_creation_input_tokens":0,"cache_read_input_tokens":0}}}`
}

func promptLine(text string) string {
	return `{"type":"user","message":{"role":"user","content":"` + text + `"}}`
}

// legacyTranscript writes a main transcript whose first turn an older plugin
// version already reported, and opens the second turn.
func legacyTranscript(t *testing.T, s *setup) string {
	t.Helper()
	tp := filepath.Join(t.TempDir(), "sess-1.jsonl")
	appendLines(t, tp, promptLine("first"), assistantLine("msg_1", 1000), promptLine("second"), assistantLine("msg_2", 30))
	s.feed(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "sess-1", "prompt": "second"})
	return tp
}

// In a session that predates the ledger, a SubagentStop can flush first and
// create the ledger. The main transcript must still switch over by the turn
// rule at its own first flush, not look brand new.
func TestProcess_LegacySessionWhoseSubagentFlushesFirst(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)
	tp := legacyTranscript(t, s)

	s.feed(t, map[string]any{"hook_event_name": "SubagentStart", "session_id": "sess-1", "agent_id": "a1"})
	agentTp := filepath.Join(t.TempDir(), "agent-a1.jsonl")
	appendLines(t, agentTp, promptLine("task"), assistantLine("msg_a", 7))
	s.feed(t, map[string]any{"hook_event_name": "SubagentStop", "session_id": "sess-1", "agent_id": "a1",
		"transcript_path": tp, "agent_transcript_path": agentTp})
	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 2)
	assert.Equal(t, "7", intAttr(t, (*spans)[0], "gen_ai.usage.output_tokens"))
	assert.Equal(t, "30", intAttr(t, (*spans)[1], "gen_ai.usage.output_tokens"), "the open turn only, not msg_1 again")
}

// In a session that predates the ledger, the old version reported the last
// completed turn at its Stop. A first flush with no turn open reports nothing.
func TestProcess_LegacySessionFirstFlushWithNoOpenTurnReportsNothing(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)
	tp := legacyTranscript(t, s)
	otlp.ClearTraceContext(s.sessionDir("sess-1"))

	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})
	appendLines(t, tp, assistantLine("msg_3", 5))
	s.feed(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": "sess-1", "transcript_path": tp})

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 1, "the continuation Stop has nothing the old version did not report")
	assert.Equal(t, "5", intAttr(t, (*spans)[0], "gen_ai.usage.output_tokens"))
}

// A ledger that does not decode cannot say what was reported. It is treated
// like a session that predates the ledger, not like an empty one.
func TestProcess_CorruptLedgerDoesNotReportTheSessionAgain(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)
	tp := legacyTranscript(t, s)
	require.NoError(t, os.WriteFile(filepath.Join(s.sessionDir("sess-1"), usageLedgerFile), []byte("{not json"), 0o644))

	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 1)
	assert.Equal(t, "30", intAttr(t, (*spans)[0], "gen_ai.usage.output_tokens"))
}

// A resumed session can continue a sub-agent. Its transcript's earlier calls
// were reported before the session ended, so only its new calls count.
func TestProcess_ResumedSessionDoesNotReportASubagentsHistoryAgain(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)

	dir := t.TempDir()
	tp := filepath.Join(dir, "sess-1.jsonl")
	agentTp := filepath.Join(dir, "sess-1", "subagents", "agent-a1.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(agentTp), 0o755))
	appendLines(t, tp, promptLine("first"), assistantLine("msg_1", 10))
	appendLines(t, agentTp, promptLine("task"), assistantLine("msg_a1", 500))

	s.feed(t, map[string]any{"hook_event_name": "SessionStart", "session_id": "sess-1", "source": "resume", "transcript_path": tp})
	s.feed(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "sess-1", "prompt": "continue the agent"})
	s.feed(t, map[string]any{"hook_event_name": "SubagentStart", "session_id": "sess-1", "agent_id": "a1"})
	appendLines(t, agentTp, promptLine("more"), assistantLine("msg_a2", 8))
	s.feed(t, map[string]any{"hook_event_name": "SubagentStop", "session_id": "sess-1", "agent_id": "a1",
		"transcript_path": tp, "agent_transcript_path": agentTp})

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 1)
	assert.Equal(t, "8", intAttr(t, (*spans)[0], "gen_ai.usage.output_tokens"))
}

// A foreground fork stops before its parent. The parent call copied into the
// fork's transcript stays on the parent's chat span.
func TestProcess_ForkDoesNotCarryItsParentsCall(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)

	dir := t.TempDir()
	tp := filepath.Join(dir, "sess-1.jsonl")
	require.NoError(t, os.WriteFile(tp, nil, 0o644))
	s.feed(t, map[string]any{"hook_event_name": "SessionStart", "session_id": "sess-1", "transcript_path": tp})
	s.feed(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "sess-1", "prompt": "fork it"})
	appendLines(t, tp, promptLine("fork it"), assistantLine("msg_launch", 460))

	s.feed(t, map[string]any{"hook_event_name": "SubagentStart", "session_id": "sess-1", "agent_id": "f1"})
	forkTp := filepath.Join(dir, "sess-1", "subagents", "agent-f1.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(forkTp), 0o755))
	appendLines(t, forkTp,
		`{"type":"fork-context-ref","agentId":"f1","parentSessionId":"sess-1"}`,
		assistantLine("msg_launch", 460),
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"Fork started"},{"type":"text","text":"<fork-boilerplate>…</fork-boilerplate>\nYour directive: count"}]}}`,
		assistantLine("msg_fork", 9),
	)
	s.feed(t, map[string]any{"hook_event_name": "SubagentStop", "session_id": "sess-1", "agent_id": "f1",
		"transcript_path": tp, "agent_transcript_path": forkTp})
	appendLines(t, tp, assistantLine("msg_after", 3))
	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 2)
	assert.Equal(t, "9", intAttr(t, (*spans)[0], "gen_ai.usage.output_tokens"), "the fork's own call")
	assert.Equal(t, "463", intAttr(t, (*spans)[1], "gen_ai.usage.output_tokens"), "the launch call and the one after it")
}

// A span that was not exported takes its usage back, so the next flush
// carries it instead of the calls being recorded as reported and never sent.
func TestProcess_UnexportedUsageGoesOnTheNextSpan(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)

	tp := filepath.Join(t.TempDir(), "sess-1.jsonl")
	require.NoError(t, os.WriteFile(tp, nil, 0o644))
	s.feed(t, map[string]any{"hook_event_name": "SessionStart", "session_id": "sess-1", "transcript_path": tp})
	s.feed(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "sess-1", "prompt": "go"})
	appendLines(t, tp, promptLine("go"), assistantLine("msg_1", 40))

	s.cfg.OTLPUrl = unreachableURL(t)
	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})
	s.cfg.OTLPUrl = url
	s.feed(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "sess-1", "prompt": "again"})
	appendLines(t, tp, promptLine("again"), assistantLine("msg_2", 2))
	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 1)
	assert.Equal(t, "42", intAttr(t, (*spans)[0], "gen_ai.usage.output_tokens"))
}

// A flush that cannot take the ledger lock reports nothing rather than writing
// unlocked; the calls go on the next flush.
func TestProcess_BusyLedgerLeavesUsageForTheNextFlush(t *testing.T) {
	url, spans, mu := mockOTLPServer(t)
	s := newSetup(t, url)

	tp := filepath.Join(t.TempDir(), "sess-1.jsonl")
	require.NoError(t, os.WriteFile(tp, nil, 0o644))
	s.feed(t, map[string]any{"hook_event_name": "SessionStart", "session_id": "sess-1", "transcript_path": tp})
	s.feed(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "sess-1", "prompt": "go"})
	appendLines(t, tp, promptLine("go"), assistantLine("msg_1", 40))

	lock := filepath.Join(s.sessionDir("sess-1"), usageLedgerLockFile)
	require.NoError(t, os.WriteFile(lock, nil, 0o644))
	s.feed(t, map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tp})
	require.NoError(t, os.Remove(lock))
	s.feed(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": "sess-1", "transcript_path": tp})

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, *spans, 2)
	assert.False(t, hasIntAttr((*spans)[0], "gen_ai.usage.output_tokens"))
	assert.Equal(t, "40", intAttr(t, (*spans)[1], "gen_ai.usage.output_tokens"))
}

func hasIntAttr(span otlp.Span, key string) bool {
	for _, a := range span.Attributes {
		if a.Key == key {
			return true
		}
	}
	return false
}
