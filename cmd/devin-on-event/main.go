// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

// devin-on-event handles one command hook, never writing a decision to stdout.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/dash0hq/dash0-agent-plugin/internal/harness"
	"github.com/dash0hq/dash0-agent-plugin/internal/otlp"
	"github.com/dash0hq/dash0-agent-plugin/internal/pipeline"
	"github.com/dash0hq/dash0-agent-plugin/internal/source/devin"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "devin-on-event: %v\n", err)
	}
}

func run() error {
	// Plugin hooks can start in the plugin directory. Resolve project options
	// before the first harness lookup memoizes the configuration file.
	if project := os.Getenv("DEVIN_PROJECT_DIR"); project != "" {
		if err := os.Chdir(project); err != nil {
			return fmt.Errorf("opening Devin project directory: %w", err)
		}
	}
	hn := harness.Devin
	if !hn.Enabled() {
		return nil
	}
	cfg := hn.Config()
	if cfg.OTLPUrl == "" && !cfg.Debug {
		return nil
	}
	raw, err := pipeline.ReadEvent(os.Stdin)
	if err != nil {
		return err
	}
	event := devin.Normalize(raw, cfg.OmitIO)
	if event == nil {
		return nil
	}
	dataDir, err := hn.DataDir()
	if err != nil {
		return err
	}
	return process(event, cfg, dataDir, time.Now().UTC())
}

func process(event map[string]any, cfg otlp.Config, dataDir string, now time.Time) error {
	hook, _ := event["hook_event_name"].(string)
	if hook == "SessionStart" {
		// Cloud starts this hook asynchronously, including on wake. It must
		// not reset a turn that has already begun or leave session scratch.
		if cfg.OTLPUrl != "" {
			return otlp.CheckConnectivity(cfg)
		}
		return nil
	}
	sessionID, _ := event["session_id"].(string)
	promptID, _ := event["dash0.devin.prompt.id"].(string)
	if !pipeline.IsSafeSessionID(sessionID) || len(sessionID) > 128 || promptID == "" {
		return fmt.Errorf("missing or invalid Devin session_id or prompt_id")
	}
	// Isolate overlapping prompts without changing gen_ai.conversation.id.
	// Hash both IDs for a fixed-length, filesystem-safe turn directory.
	key := otlp.TraceIDFromSessionID(sessionID + "\x00" + promptID)
	turnRoot := filepath.Join(dataDir, "turns", key)
	lockDir := filepath.Join(dataDir, "locks")
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		return fmt.Errorf("creating hook lock directory: %w", err)
	}
	lock := filepath.Join(lockDir, key)
	// A preceding hook can spend 10.5s exporting (two 5s attempts and a
	// 500ms retry delay). Leave room for it to finish before dropping Stop,
	// while keeping this hook below Devin's 60s registration timeout.
	deadline := time.Now().Add(15 * time.Second)
	for {
		file, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_ = file.Close()
			defer os.Remove(lock) //nolint:errcheck // Best-effort release of an observational hook lock.
			break
		}
		if !os.IsExist(err) || time.Now().After(deadline) {
			return fmt.Errorf("acquiring turn lock: %w", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	ctx, err := otlp.LoadTraceContext(pipeline.SessionDir(turnRoot, sessionID))
	if err != nil {
		return fmt.Errorf("reading Devin turn: %w", err)
	}
	if hook == "UserPromptSubmit" {
		if ctx != nil && ctx.TraceID != "" {
			return nil
		}
	} else if ctx == nil || ctx.TraceID == "" {
		// No fabricated root for a missed prompt, duplicate Stop, or late tool.
		return nil
	}
	if err := os.MkdirAll(turnRoot, 0o700); err != nil {
		return fmt.Errorf("creating Devin turn: %w", err)
	}
	_, err = pipeline.Process(event, cfg, turnRoot, now)
	if err != nil {
		return err
	}
	if hook == "Stop" {
		// Cloud never sends SessionEnd. Only this prompt's state can be removed.
		return os.RemoveAll(turnRoot)
	}
	return nil
}
