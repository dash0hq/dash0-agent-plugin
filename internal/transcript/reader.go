// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package transcript

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/dash0hq/dash0-agent-plugin/internal/otlp"
	"github.com/dash0hq/dash0-agent-plugin/internal/version"
)

// Reader answers what the hooks ask of a transcript: the current turn's usage,
// model, skill command and completeness, and the session title.
//
// Claude Code waits for its hooks, and a long session's transcript reaches
// hundreds of megabytes. So a Reader stores how far it has read, with the
// answers up to that point, and the next hook process reads only what was
// appended since.
//
// The stored state needs no lock. It depends only on the transcript's bytes up
// to Offset, so when concurrent hooks overwrite each other, whichever state
// survives is correct and at worst makes the next hook read a little more.
type Reader struct {
	transcriptPath string
	statePath      string
	state          readState
}

// readState is everything a Reader keeps between hook processes.
type readState struct {
	// PluginVersion discards state written by another version, which may have
	// interpreted entries differently.
	PluginVersion string
	// Offset is the end of the last entry read.
	Offset int64
	// Tail is a hash of the bytes just before Offset. It detects a transcript
	// that was rewritten rather than appended to.
	Tail     string
	Boundary turnBoundary
	// Counted holds the call keys of every earlier turn, so replayed history is
	// not counted again (see TurnUsage).
	Counted map[string]bool
	// UsageEntries seeds a synthetic key for entries carrying neither id, so
	// distinct calls are still counted separately rather than merged.
	UsageEntries int
	CustomTitle  string
	AITitle      string
	Turn         turnState
}

// turnState covers the entries since the last turn start (see turnBoundary).
type turnState struct {
	// Calls holds the last usage seen per API call. Streaming splits a call into
	// several entries, each repeating its usage; the last one carries the final
	// output_tokens count.
	Calls                   map[string]*usageData
	HasAssistant            bool
	Model                   string
	LastStopReason          string
	LastAssistantWasVisible bool
	ContinuationPending     bool
	Command                 string
	SkillDir                string
}

// OpenReader returns a Reader for the transcript that continues from the state
// an earlier hook stored in stateDir. Call Refresh before asking it anything.
func OpenReader(transcriptPath, stateDir string) *Reader {
	name := sha256.Sum256([]byte(transcriptPath))
	r := &Reader{
		transcriptPath: transcriptPath,
		statePath:      filepath.Join(stateDir, "transcript_state_"+hex.EncodeToString(name[:8])+".json"),
	}
	var stored readState
	if data, err := os.ReadFile(r.statePath); err == nil &&
		json.Unmarshal(data, &stored) == nil && stored.PluginVersion == version.Version {
		r.state = stored
	}
	return r
}

// Refresh reads the entries appended since the last read and stores the new
// state. It starts over when the transcript was rewritten. When the file cannot
// be opened it returns an error and the Reader has no answers, rather than those
// of an earlier turn.
//
// Entries are decoded from the stream rather than read line by line, because
// Claude Code has written pretty-printed entries spanning several lines and a
// line-based reader silently drops those.
//
// A decoder recovers from a type mismatch: it has consumed the value, so that
// one entry is skipped. It does not advance past a syntax error, so that ends
// the read. A half-written final entry is the normal case, because Claude Code
// is still appending; Offset stays before it, and the next Refresh reads it
// whole.
func (r *Reader) Refresh() error {
	f, err := os.Open(r.transcriptPath)
	if err != nil {
		r.state = readState{}
		return fmt.Errorf("opening transcript: %w", err)
	}
	defer func() { _ = f.Close() }()

	if tail, ok := tailHash(f, r.state.Offset); !ok || tail != r.state.Tail {
		r.state = readState{}
	}
	start := r.state.Offset
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return fmt.Errorf("seeking transcript: %w", err)
	}

	dec := json.NewDecoder(f)
	for dec.More() {
		var entry transcriptEntry
		err := dec.Decode(&entry)
		var typeErr *json.UnmarshalTypeError
		if err != nil && !errors.As(err, &typeErr) {
			break
		}
		r.state.Offset = start + dec.InputOffset()
		if err == nil {
			r.state.apply(entry)
		}
	}
	if r.state.Offset == start {
		return nil
	}
	tail, ok := tailHash(f, r.state.Offset)
	if !ok {
		// The transcript was shortened during this read. Storing nothing leaves
		// the previous state, whose Tail the next Refresh checks again.
		return nil
	}
	r.state.Tail = tail
	r.save()
	return nil
}

// save is best-effort: without stored state the next hook reads the transcript
// from the start, which is slower but gives the same answers.
func (r *Reader) save() {
	r.state.PluginVersion = version.Version
	if data, err := json.Marshal(r.state); err == nil {
		_ = otlp.WriteFileAtomically(r.statePath, data)
	}
}

// tailHash hashes up to 4096 bytes before offset, and reports false when the
// file is shorter than offset. A short window is not enough: entries can end in
// fields that never change, such as the working directory and session ID.
func tailHash(f io.ReaderAt, offset int64) (hash string, ok bool) {
	if offset == 0 {
		return "", true
	}
	tail := make([]byte, min(offset, 4096))
	if _, err := io.ReadFull(io.NewSectionReader(f, offset-int64(len(tail)), int64(len(tail))), tail); err != nil {
		return "", false
	}
	sum := sha256.Sum256(tail)
	return hex.EncodeToString(sum[:]), true
}

func (s *readState) apply(entry transcriptEntry) {
	if s.Boundary.startsTurn(entry) {
		// The calls so far belong to the turn that just ended, so a replay of
		// them later in the file must not count again.
		if s.Counted == nil {
			s.Counted = make(map[string]bool)
		}
		for key := range s.Turn.Calls {
			s.Counted[key] = true
		}
		s.Turn = turnState{}
		// The entry that carries the command tag IS the turn's user message.
		if entry.Message != nil {
			if m := commandNamePattern.FindSubmatch(entry.Message.Content); len(m) > 1 {
				s.Turn.Command = string(m[1])
			}
		}
		return
	}

	switch entry.Type {
	case "custom-title":
		if entry.CustomTitle != "" {
			s.CustomTitle = entry.CustomTitle
		}
	case "ai-title":
		if entry.AITitle != "" {
			s.AITitle = entry.AITitle
		}
	case "user":
		if entry.IsMeta {
			s.applyMeta(entry)
		}
	case "assistant":
		if entry.Message != nil {
			s.applyAssistant(entry)
		}
	}
}

func (s *readState) applyMeta(entry transcriptEntry) {
	// A meta user entry after an assistant entry that produced no visible
	// output is Claude Code prompting itself to carry on. Another API call
	// follows, so the turn is not written out yet even though the assistant
	// entry above says end_turn.
	//
	// The visible-output test is what keeps this narrow. Claude Code injects
	// meta entries for other reasons too (hook output, a skill-already-loaded
	// relay), and treating any of them as a pending continuation made every
	// transcript that happened to end on one wait out the whole budget for
	// nothing. Those follow an assistant entry that did produce text; this one
	// follows an entry whose only block was `thinking`, measured on
	// qa/runs/spec-subagent.
	s.Turn.ContinuationPending = s.Turn.HasAssistant && !s.Turn.LastAssistantWasVisible

	if s.Turn.Command == "" || s.Turn.SkillDir != "" || entry.Message == nil {
		return
	}
	if m := skillBaseDirPattern.FindSubmatch(entry.Message.Content); len(m) > 1 {
		s.Turn.SkillDir = path.Base(strings.TrimSpace(string(m[1])))
	}
}

func (s *readState) applyAssistant(entry transcriptEntry) {
	s.Turn.HasAssistant = true
	s.Turn.LastStopReason = entry.Message.StopReason
	s.Turn.ContinuationPending = false
	s.Turn.LastAssistantWasVisible = hasVisibleText(entry.Message.Content)
	if entry.Message.Model != "" {
		s.Turn.Model = entry.Message.Model
	}

	if entry.Message.Usage == nil {
		return
	}
	s.UsageEntries++
	// Prefer the message id: some sessions write no requestId at all, and
	// without a per-call key each streamed entry's usage would be counted
	// again. Falling back to a per-entry key keeps distinct calls separate.
	key := entry.Message.ID
	if key == "" {
		key = entry.RequestID
	}
	if key == "" {
		key = fmt.Sprintf("entry-%d", s.UsageEntries)
	}
	if s.Counted[key] {
		return
	}
	if s.Turn.Calls == nil {
		s.Turn.Calls = make(map[string]*usageData)
	}
	s.Turn.Calls[key] = entry.Message.Usage
}

// TurnUsage returns aggregated token usage for the most recent turn (all
// assistant messages since the last turn start, see turnBoundary), or nil when
// there is none.
//
// Each API call counts once, however many entries streaming wrote for it. When
// a call was retried on a fallback model, all billed iterations are summed (see
// usageData.effective).
//
// A call already counted in an EARLIER turn of the same file is skipped. On
// continuation/compaction, Claude Code re-appends conversation history it has
// re-materialized — byte-identical entries, original timestamps, original
// usage — after the current turn's prompt. The replayed user entries are
// tool_result relays, which do not close the turn, so a purely position-based
// scan counts that history a second time and reports a session's cumulative
// usage on a single turn.
//
// The rule only matches a replay whose original occurs earlier in the same
// file, which covers the layouts Claude Code writes: resuming appends to the
// same transcript without replaying anything, and forking copies the parent
// history AHEAD of the fork's first prompt, so the turn boundary already
// excludes it. A replay whose original never appeared earlier in the file is
// out of scope here.
//
// Entries that predate the current turn but were never counted before are still
// attributed to it. They are the tail of a turn whose flush lost the race with
// the next prompt (see TurnComplete), and billing them one turn late keeps the
// session total whole — the lesser error for a cost view than dropping them.
func (r *Reader) TurnUsage() *Usage {
	if len(r.state.Turn.Calls) == 0 {
		return nil
	}
	var usage Usage
	for _, call := range r.state.Turn.Calls {
		usage.add(call.effective())
	}
	return &usage
}

// TurnComplete reports whether the most recent assistant message of the current
// turn is terminal — i.e. the turn has been fully written to the transcript.
//
// Claude Code flushes the transcript asynchronously and may lag the in-memory
// conversation, so when a Stop hook fires the file can still end at a mid-turn
// tool_use entry, with the final (often largest, cache-heavy) API call's usage
// not yet on disk. Callers poll this before reading usage so the last call is
// not dropped. Returns false when the current turn has no assistant entry yet.
func (r *Reader) TurnComplete() bool {
	turn := r.state.Turn
	return turn.HasAssistant && !turn.ContinuationPending && terminalStopReasons[turn.LastStopReason]
}

// SessionTitle returns the session name, preferring the most recent user-set
// title (/rename) and falling back to the most recent auto-generated one. This
// mirrors the precedence Claude Code uses in the UI (/status).
func (r *Reader) SessionTitle() string {
	if r.state.CustomTitle != "" {
		return r.state.CustomTitle
	}
	return r.state.AITitle
}

// TurnModel returns the current turn's latest model and whether the turn holds
// an assistant entry. The second answer separates "the model has not answered
// this turn yet" from "this transcript does not record models", which is the
// difference between a wait that will pay off and one that will time out.
func (r *Reader) TurnModel() (model string, hasAssistant bool) {
	return r.state.Turn.Model, r.state.Turn.HasAssistant
}

// TurnSkillCommand returns the skill invoked by a slash command in the most
// recent turn, as the plugin-qualified name the user typed (e.g.
// "writing:unslop"), or empty string when the turn began no such invocation.
//
// A slash command is expanded client-side, before any tool runs, so it fires no
// PreToolUse/PostToolUse pair and produces no tool span. The transcript is the
// only place the invocation is recorded, in two parts: the turn's user entry
// carries a <command-name> tag, and a skill load appends an isMeta entry naming
// the skill's base directory.
//
// Both parts are required, and the command's last colon-separated segment must
// match the skill directory's name. That conjunction is what keeps a built-in
// command out of the count: /compact writes a <command-name> tag too, but loads
// no skill. A prompt that merely mentions a slash command is likewise ignored,
// because the tag is written by the expansion, not by the user's text.
func (r *Reader) TurnSkillCommand() string {
	command, skillDir := r.state.Turn.Command, r.state.Turn.SkillDir
	if skillDir == "" || command[strings.LastIndex(command, ":")+1:] != skillDir {
		return ""
	}
	return command
}
