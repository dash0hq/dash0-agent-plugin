// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

// Package devin translates Devin's documented command-hook payloads.
package devin

import "github.com/dash0hq/dash0-agent-plugin/internal/pipeline"

// Normalize copies only supported fields. Devin's transcript is not Claude's,
// and new upstream fields must not bypass the exporter's content controls.
// Content is redacted before it can reach the pipeline's on-disk event log.
func Normalize(raw map[string]any, omitIO bool) map[string]any {
	hook, _ := raw["hook_event_name"].(string)
	switch hook {
	case "SessionStart", "UserPromptSubmit", "PostToolUse", "Stop":
	default:
		return nil
	}
	event := map[string]any{"hook_event_name": hook, "session_id": raw["session_id"]}
	if promptID, ok := raw["prompt_id"].(string); ok && promptID != "" {
		event["dash0.devin.prompt.id"] = promptID
	}
	switch hook {
	case "UserPromptSubmit":
		if prompt, ok := raw["prompt"].(string); ok {
			event["prompt"] = prompt
		}
	case "Stop":
		if response, ok := raw["last_assistant_message"].(string); ok {
			event["last_assistant_message"] = response
		}
	case "PostToolUse":
		name, _ := raw["tool_name"].(string)
		response, _ := raw["tool_response"].(map[string]any)
		success, known := response["success"].(bool)
		if name == "" || !known {
			return nil
		}
		event["tool_name"] = name
		event["tool_input"] = raw["tool_input"]
		if output, ok := response["output"].(string); ok {
			event["tool_response"] = output
		}
		if !success {
			event["hook_event_name"] = "PostToolUseFailure"
			event["error"] = response["error"]
		}
		// Observe completions without pairing them. Tool-call IDs are not
		// consumed, and hooks do not report duration; names and arguments
		// cannot distinguish parallel or identical calls.
		event["dash0.devin.tool.timing"] = "observation"
		if name == "exec" {
			event["bash_command_family"] = pipeline.ExtractBashCommandFamily(raw["tool_input"])
		}
		pipeline.EnrichToolEvent(event)
	}
	if omitIO {
		for _, key := range []string{"prompt", "last_assistant_message", "tool_input", "tool_response", "error"} {
			if _, exists := event[key]; exists {
				event[key] = "<REDACTED>"
			}
		}
	}
	return event
}
