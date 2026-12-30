// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package transcript

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Usage holds aggregated token usage for a turn.
type Usage struct {
	InputTokens              int64
	OutputTokens             int64
	CacheCreationInputTokens int64
	CacheReadInputTokens     int64
	// CacheCreation5mInputTokens and CacheCreation1hInputTokens decompose
	// CacheCreationInputTokens by cache TTL. Anthropic prices 1h cache writes
	// higher than 5m writes, so the split is needed for accurate cost; there is
	// no OpenTelemetry semantic-convention attribute for it (the semconv
	// standardizes only input/output tokens), so it is emitted under dash0.gen_ai.usage.
	// A source that omits the breakdown leaves both at 0, which costs nothing.
	CacheCreation5mInputTokens int64
	CacheCreation1hInputTokens int64
	// ReasoningOutputTokens is the share of OutputTokens spent on extended
	// thinking. It is a subset, not an addition: thinking tokens are billed at
	// the output rate and are already inside OutputTokens, so cost does not
	// change — but without the split a long deliberation is indistinguishable
	// from a long answer. Named for the OTel key it is exported under
	// (gen_ai.usage.reasoning.output_tokens), which Copilot already reports, so
	// one query covers both runtimes. Zero when the turn did no thinking.
	ReasoningOutputTokens int64
}

// add folds one API call's effective usage into the aggregate. A nil
// CacheCreation (source gave no TTL split) leaves the breakdown totals at 0.
func (u *Usage) add(eff usageData) {
	u.InputTokens += eff.InputTokens
	u.OutputTokens += eff.OutputTokens
	u.CacheCreationInputTokens += eff.CacheCreationInputTokens
	u.CacheReadInputTokens += eff.CacheReadInputTokens
	if eff.CacheCreation != nil {
		u.CacheCreation5mInputTokens += eff.CacheCreation.Ephemeral5mInputTokens
		u.CacheCreation1hInputTokens += eff.CacheCreation.Ephemeral1hInputTokens
	}
	if eff.OutputTokensDetails != nil {
		u.ReasoningOutputTokens += eff.OutputTokensDetails.ThinkingTokens
	}
}

// transcriptEntry captures only the fields we need from transcript JSONL entries.
type transcriptEntry struct {
	Type      string           `json:"type"`
	RequestID string           `json:"requestId"`
	PromptID  string           `json:"promptId"`
	IsMeta    bool             `json:"isMeta"`
	Message   *messageEnvelope `json:"message"`
	// Claude Code writes an auto-generated session name as an "ai-title" entry
	// and a /rename as a "custom-title" entry.
	CustomTitle string `json:"customTitle"`
	AITitle     string `json:"aiTitle"`
}

type messageEnvelope struct {
	// ID is the API call's message id. Streaming writes one transcript entry per
	// content block, all sharing this id and each repeating the call's usage, so
	// it is the key that identifies a single billed call.
	ID         string     `json:"id"`
	Role       string     `json:"role"`
	Model      string     `json:"model"`
	StopReason string     `json:"stop_reason"`
	Usage      *usageData `json:"usage"`
	// Content is either a plain string (typed user prompts) or an array of
	// content blocks (tool results, assistant messages), so it is kept raw
	// and inspected in isRealUserMessage.
	Content json.RawMessage `json:"content"`
}

type usageData struct {
	InputTokens              int64                `json:"input_tokens"`
	OutputTokens             int64                `json:"output_tokens"`
	CacheCreationInputTokens int64                `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64                `json:"cache_read_input_tokens"`
	CacheCreation            *cacheCreation       `json:"cache_creation"`
	OutputTokensDetails      *outputTokensDetails `json:"output_tokens_details"`
	Iterations               []usageData          `json:"iterations"`
}

// cacheCreation splits cache-creation tokens by TTL.
type cacheCreation struct {
	Ephemeral5mInputTokens int64 `json:"ephemeral_5m_input_tokens"`
	Ephemeral1hInputTokens int64 `json:"ephemeral_1h_input_tokens"`
}

// outputTokensDetails breaks the output token count down by kind. Only thinking
// tokens are reported today.
type outputTokensDetails struct {
	ThinkingTokens int64 `json:"thinking_tokens"`
}

// effective returns the token counts to attribute to this API call. When a
// request is retried on a fallback model, the top-level fields mirror only the
// final iteration while usage.iterations lists every billed attempt — in that
// case the iterations are summed. With zero or one iteration the top-level
// fields already hold the full picture and are returned unchanged.
func (u *usageData) effective() usageData {
	if len(u.Iterations) <= 1 {
		return *u
	}
	var sum usageData
	var thinking int64
	for _, it := range u.Iterations {
		sum.InputTokens += it.InputTokens
		sum.OutputTokens += it.OutputTokens
		sum.CacheCreationInputTokens += it.CacheCreationInputTokens
		sum.CacheReadInputTokens += it.CacheReadInputTokens
		if it.OutputTokensDetails != nil {
			thinking += it.OutputTokensDetails.ThinkingTokens
		}
	}
	// Thinking tokens are a subset of the summed OutputTokens, so they are summed
	// from the iterations too. When no iteration reports the detail, fall back to
	// the top-level value, which mirrors the final attempt.
	switch {
	case thinking > 0:
		sum.OutputTokensDetails = &outputTokensDetails{ThinkingTokens: thinking}
	case u.OutputTokensDetails != nil:
		sum.OutputTokensDetails = u.OutputTokensDetails
	}
	// CacheCreation lives only on the top-level usage object, not on
	// individual iterations, so carry it through unchanged. On a fallback turn it
	// reflects the final iteration only, so the split may under-sum the
	// iteration-summed CacheCreationInputTokens total — the flat total stays
	// authoritative; the split is best-effort.
	sum.CacheCreation = u.CacheCreation
	return sum
}

// contentType is used to peek at a content block's type field without fully
// decoding it.
type contentType struct {
	Type string `json:"type"`
	// Text carries the body of a text block. hasVisibleText needs it because the
	// block type alone does not say whether the person saw anything: an empty or
	// whitespace-only text block is a response with no visible output, which is
	// the case the continuation nudge exists for.
	Text string `json:"text"`
}

// hasVisibleText reports whether an assistant message carried anything the
// person would see. A `text` block is visible; `thinking` and `tool_use` are
// not. Streaming writes one entry per block, so the entry this is asked about is
// the last block of that call, which is the one Claude Code judges.
func hasVisibleText(content json.RawMessage) bool {
	if len(content) == 0 {
		return false
	}
	var blocks []contentType
	if err := json.Unmarshal(content, &blocks); err != nil {
		// A string body is visible text by definition; any other shape is
		// unknown, and calling it visible keeps the old behaviour of not waiting.
		return true
	}
	for _, block := range blocks {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			return true
		}
	}
	return false
}

// terminalStopReasons are the stop_reason values that mark an assistant message
// as the last one of its turn. "tool_use" is excluded: it is emitted mid-turn,
// before the model sees the tool result and continues.
var terminalStopReasons = map[string]bool{
	"end_turn":      true,
	"stop_sequence": true,
	"max_tokens":    true,
}

// commandNamePattern matches the command tag Claude Code writes into the user
// entry when it expands a slash command, e.g.
// <command-name>/writing:unslop</command-name>.
var commandNamePattern = regexp.MustCompile(`<command-name>\s*/([^<\s]+)\s*</command-name>`)

// skillBaseDirPattern matches the preamble of the skill-instructions relay that
// Claude Code injects as an isMeta user entry when a skill loads. The captured
// path ends in the skill's own directory, which names the skill.
//
// The match runs on the raw JSON bytes, where the path ends at the backslash of
// the following "\n\n" or at the closing quote. Whitespace is not a terminator:
// a real newline cannot appear inside a JSON string, so the only whitespace here
// is a space belonging to the path — a home directory is enough to produce one.
var skillBaseDirPattern = regexp.MustCompile(`Base directory for this skill: ([^"\\]+)`)

// SubagentPath returns the transcript Claude Code writes for one sub-agent:
//
//	<dir of the session transcript>/<session id>/subagents/agent-<agent id>.jsonl
//
// It is derived because only SubagentStop reports agent_transcript_path — every
// other sub-agent event carries the main session's path instead.
// claude/tools/claude-code-usage-audit.py builds the same path from the same
// parts. Empty when a part is missing or the file does not exist yet.
func SubagentPath(sessionTranscriptPath, sessionID, agentID string) string {
	if sessionTranscriptPath == "" || sessionID == "" || agentID == "" {
		return ""
	}
	// Both are single path segments in the derived name, so a separator in
	// either would escape the session directory.
	if strings.ContainsAny(sessionID, `/\`) || strings.ContainsAny(agentID, `/\`) {
		return ""
	}
	candidate := filepath.Join(filepath.Dir(sessionTranscriptPath), sessionID,
		"subagents", "agent-"+agentID+".jsonl")
	if _, err := os.Stat(candidate); err != nil {
		return ""
	}
	return candidate
}

// turnBoundary finds the user entries that start a turn. Use one per transcript.
type turnBoundary struct {
	SeenPromptIDs map[string]bool
}

// startsTurn reports whether entry is a typed prompt or an isMeta prompt with
// a promptId not seen before. Claude Code gives every entry of a turn the
// turn's promptId, so /loop wake-ups start a turn and mid-turn relays do not.
func (b *turnBoundary) startsTurn(entry transcriptEntry) bool {
	if entry.Type != "user" {
		return false
	}
	isNewPrompt := entry.PromptID != "" && len(b.SeenPromptIDs) > 0 && !b.SeenPromptIDs[entry.PromptID]
	if entry.PromptID != "" {
		if b.SeenPromptIDs == nil {
			b.SeenPromptIDs = make(map[string]bool)
		}
		b.SeenPromptIDs[entry.PromptID] = true
	}
	if isRealUserMessage(entry) {
		return true
	}
	return entry.IsMeta && isNewPrompt
}

// isRealUserMessage returns true if the entry is a user message that is NOT
// a tool_result relay and NOT an injected meta message. Typed prompts carry
// content as a plain string; tool-result relays carry an array with
// content[0].type == "tool_result". An injected meta message starts a turn
// only through turnBoundary.
func isRealUserMessage(entry transcriptEntry) bool {
	if entry.Type != "user" {
		return false
	}
	if entry.IsMeta {
		return false
	}
	if entry.Message == nil || entry.Message.Role != "user" {
		return false
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(entry.Message.Content, &blocks); err != nil {
		// Not an array — string content, i.e. a typed prompt.
		return true
	}
	if len(blocks) > 0 {
		var ct contentType
		if err := json.Unmarshal(blocks[0], &ct); err == nil {
			if ct.Type == "tool_result" {
				return false
			}
		}
	}
	return true
}
