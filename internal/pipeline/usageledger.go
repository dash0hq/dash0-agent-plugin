// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/dash0hq/dash0-agent-plugin/internal/otlp"
	"github.com/dash0hq/dash0-agent-plugin/internal/transcript"
)

// The usage ledger records which transcript usage a session has already put on
// a span (see transcript.ReadCallUsage). It lives in the session directory
// because every hook is a new process. Transcripts are parsed before the lock
// is taken; the lock covers only the ledger's read-merge-write, because Stop and
// parallel SubagentStops can flush at the same moment.
const (
	usageLedgerFile     = "reported_usage.json"
	usageLedgerLockFile = "reported_usage.lock"
)

// errUsageLedgerBusy reports a flush that could not take the ledger lock. It
// reports nothing and writes nothing: the calls stay unreported and the next
// flush carries them, where an unlocked write could drop another flush's
// records and bill those calls twice.
var errUsageLedgerBusy = errors.New("usage ledger is locked by another hook")

// ledgerRecord is one call's reported usage, stored as a fixed-order array to
// keep the file small: a long session holds thousands of calls and the file is
// rewritten on every flush.
type ledgerRecord [7]int64

func toRecord(u transcript.Usage) ledgerRecord {
	return ledgerRecord{
		u.InputTokens, u.OutputTokens, u.CacheCreationInputTokens, u.CacheReadInputTokens,
		u.CacheCreation5mInputTokens, u.CacheCreation1hInputTokens, u.ReasoningOutputTokens,
	}
}

func fromRecord(r ledgerRecord) transcript.Usage {
	return transcript.Usage{
		InputTokens: r[0], OutputTokens: r[1], CacheCreationInputTokens: r[2], CacheReadInputTokens: r[3],
		CacheCreation5mInputTokens: r[4], CacheCreation1hInputTokens: r[5], ReasoningOutputTokens: r[6],
	}
}

// usageLedgerFileFormat is the ledger as stored.
type usageLedgerFileFormat struct {
	Legacy   bool                    `json:"legacy,omitempty"`
	Migrated []string                `json:"migrated,omitempty"`
	Calls    map[string]ledgerRecord `json:"calls"`
}

// usageLedger is a session's ledger.
//
// A legacy ledger belongs to a session that started under a plugin version
// without one, so its earlier spans were reported by turn boundary and the
// ledger cannot tell which calls they covered. Each of its transcripts switches
// to the ledger at its first flush (see readUnreportedUsage); migrated holds,
// by file name, the ones that have.
type usageLedger struct {
	legacy   bool
	migrated map[string]bool
	reported transcript.Reported
}

// updateUsageLedger loads the ledger, applies fn and, when fn returns true,
// saves the result, all under the ledger lock. found tells fn whether the
// session had a ledger before.
//
// A ledger that does not decode is loaded as legacy with nothing migrated: the
// calls it recorded are unknown, and the migration rule reports each transcript
// by turn boundary once instead of billing the whole session again.
func updateUsageLedger(sessionDir string, fn func(l *usageLedger, found bool) bool) error {
	release, ok := otlp.AcquireLock(filepath.Join(sessionDir, usageLedgerLockFile))
	if !ok {
		return errUsageLedgerBusy
	}
	defer release()

	path := filepath.Join(sessionDir, usageLedgerFile)
	l := usageLedger{migrated: map[string]bool{}, reported: transcript.Reported{}}
	found := false
	if data, err := os.ReadFile(path); err == nil {
		found = true
		var stored usageLedgerFileFormat
		if err := json.Unmarshal(data, &stored); err != nil {
			l.legacy = true
		} else {
			l.legacy = stored.Legacy
			for _, name := range stored.Migrated {
				l.migrated[name] = true
			}
			for key, r := range stored.Calls {
				l.reported[key] = fromRecord(r)
			}
		}
	}

	if !fn(&l, found) {
		return nil
	}

	stored := usageLedgerFileFormat{Legacy: l.legacy, Calls: make(map[string]ledgerRecord, len(l.reported))}
	if l.legacy {
		for name := range l.migrated {
			stored.Migrated = append(stored.Migrated, name)
		}
	}
	for key, u := range l.reported {
		stored.Calls[key] = toRecord(u)
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return otlp.WriteFileAtomically(path, data)
}

// seedUsageLedger creates the ledger when a session starts or resumes, marking
// every call already in its transcripts as reported. A new session's
// transcripts are empty; a resumed one holds history that earlier spans already
// carry (SessionEnd removed the old ledger with the session directory). That
// includes its sub-agents' transcripts, because a resumed session can continue
// one of them.
func seedUsageLedger(sessionDir, transcriptPath, sessionID string) {
	if transcriptPath == "" {
		return
	}
	paths := []string{transcriptPath}
	agents, _ := filepath.Glob(filepath.Join(filepath.Dir(transcriptPath), sessionID, "subagents", "agent-*.jsonl"))
	paths = append(paths, agents...)

	var parsed []*transcript.CallUsage
	for _, p := range paths {
		if calls, err := transcript.ReadCallUsage(p); err == nil {
			parsed = append(parsed, calls)
		}
	}

	err := updateUsageLedger(sessionDir, func(l *usageLedger, found bool) bool {
		if found {
			return false
		}
		for _, calls := range parsed {
			calls.Unreported(l.reported)
		}
		return true
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "on-event: seeding usage ledger: %v\n", err)
	}
}

// readUnreportedUsage returns the usage in transcriptPath this session has not
// reported yet, and records it as reported. undo takes the record back, for a
// span that was not exported; it is nil when there is no usage to send.
//
// In a legacy session (see usageLedger) a transcript's first flush keeps the
// old rule, so its earlier turns are not billed twice: the open turn's calls,
// or nothing when no turn is open, since the old version already reported the
// last completed turn at its Stop. Every call in the file is then marked as
// reported. A session with no ledger at all started before this version: it
// never ran this version's SessionStart, which seeds one.
func readUnreportedUsage(sessionDir, transcriptPath string, turnOpen bool) (usage *transcript.Usage, undo func(), err error) {
	calls, err := transcript.ReadCallUsage(transcriptPath)
	if err != nil {
		return nil, nil, err
	}
	file := filepath.Base(transcriptPath)

	var before, written transcript.Reported
	migrated := false
	var readErr error
	err = updateUsageLedger(sessionDir, func(l *usageLedger, found bool) bool {
		if !found {
			l.legacy = true
		}
		before = maps.Clone(l.reported)
		if l.legacy && !l.migrated[file] {
			if turnOpen {
				usage, readErr = transcript.ReadTurnUsage(transcriptPath)
			}
			calls.Unreported(l.reported)
			l.migrated[file] = true
			migrated = true
		} else {
			usage = calls.Unreported(l.reported)
		}
		written = l.reported
		return true
	})
	if err != nil || usage == nil {
		return nil, nil, errors.Join(err, readErr)
	}

	undo = func() {
		err := updateUsageLedger(sessionDir, func(l *usageLedger, found bool) bool {
			if !found {
				return false
			}
			for key, w := range written {
				prev, had := before[key]
				if (had && prev == w) || l.reported[key] != w {
					continue
				}
				if had {
					l.reported[key] = prev
				} else {
					delete(l.reported, key)
				}
			}
			if migrated {
				delete(l.migrated, file)
			}
			return true
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "on-event: taking back unexported usage: %v\n", err)
		}
	}
	return usage, undo, readErr
}
