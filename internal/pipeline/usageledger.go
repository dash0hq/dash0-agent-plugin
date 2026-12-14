// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dash0hq/dash0-agent-plugin/internal/otlp"
	"github.com/dash0hq/dash0-agent-plugin/internal/transcript"
)

// The usage ledger records which transcript usage a session has already put on
// a span (see transcript.ReadUnreportedUsage). It lives in the session directory
// because every hook is a new process, and it is locked for the whole
// read-report-write because Stop and SubagentStop can flush at the same moment.
const (
	usageLedgerFile     = "reported_usage.json"
	usageLedgerLockFile = "reported_usage.lock"
)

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

// updateUsageLedger loads the ledger, applies fn and saves the result, under the
// ledger lock. existed tells fn whether the session had a ledger before.
func updateUsageLedger(sessionDir string, fn func(reported transcript.Reported, existed bool)) error {
	release := otlp.AcquireLock(filepath.Join(sessionDir, usageLedgerLockFile))
	defer release()

	path := filepath.Join(sessionDir, usageLedgerFile)
	reported := transcript.Reported{}
	existed := false
	if data, err := os.ReadFile(path); err == nil {
		existed = true
		var records map[string]ledgerRecord
		if err := json.Unmarshal(data, &records); err == nil {
			for key, r := range records {
				reported[key] = fromRecord(r)
			}
		}
	}

	fn(reported, existed)

	records := make(map[string]ledgerRecord, len(reported))
	for key, u := range reported {
		records[key] = toRecord(u)
	}
	data, err := json.Marshal(records)
	if err != nil {
		return err
	}
	return otlp.WriteFileAtomically(path, data)
}

// seedUsageLedger creates the session's ledger at SessionStart, marking every
// call already in the transcript as reported. A new session's transcript is
// empty; a resumed one holds history that earlier spans already carry (and
// SessionEnd removed the old ledger with the session directory). An existing
// ledger — SessionStart after a compaction or /clear in the same session — is
// left alone.
func seedUsageLedger(sessionDir, transcriptPath string) {
	err := updateUsageLedger(sessionDir, func(reported transcript.Reported, existed bool) {
		if existed || transcriptPath == "" {
			return
		}
		_, _ = transcript.ReadUnreportedUsage(transcriptPath, reported)
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "on-event: seeding usage ledger: %v\n", err)
	}
}

// readUnreportedUsage returns the transcript usage this session has not
// reported yet and records it as reported.
//
// A session without a ledger started under a plugin version that had none, so
// its earlier turns were reported by turn boundary and the ledger cannot tell
// which calls they covered. That one flush keeps the old rule (the current
// turn's calls) and marks every call in the file as reported, so the session
// switches to the ledger without billing its history twice.
func readUnreportedUsage(sessionDir, transcriptPath string) (*transcript.Usage, error) {
	var usage *transcript.Usage
	var readErr error
	err := updateUsageLedger(sessionDir, func(reported transcript.Reported, existed bool) {
		if existed {
			usage, readErr = transcript.ReadUnreportedUsage(transcriptPath, reported)
			return
		}
		usage, readErr = transcript.ReadTurnUsage(transcriptPath)
		_, _ = transcript.ReadUnreportedUsage(transcriptPath, reported)
	})
	if readErr != nil {
		return usage, readErr
	}
	return usage, err
}
