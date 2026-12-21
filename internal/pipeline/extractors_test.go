// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package pipeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToolResponseText(t *testing.T) {
	t.Run("string input", func(t *testing.T) {
		assert.Equal(t, "hello", ToolResponseText("hello"))
	})
	t.Run("nil input", func(t *testing.T) {
		assert.Equal(t, "", ToolResponseText(nil))
	})
	t.Run("Bash response dict", func(t *testing.T) {
		resp := map[string]any{
			"stdout":  "output line",
			"stderr":  "warning",
			"isImage": false,
		}
		text := ToolResponseText(resp)
		assert.Contains(t, text, "output line")
		assert.Contains(t, text, "warning")
	})
	t.Run("dict without stdout falls back to JSON", func(t *testing.T) {
		resp := map[string]any{"filePath": "/tmp/file.go"}
		text := ToolResponseText(resp)
		assert.Contains(t, text, "filePath")
	})
}

func TestExtractPRURL(t *testing.T) {
	tests := []struct {
		name     string
		input    any
		expected string
	}{
		{"GitHub PR URL", "https://github.com/dash0hq/dash0-agent-plugin/pull/94", "https://github.com/dash0hq/dash0-agent-plugin/pull/94"},
		{"GitHub PR in multiline output", "Creating pull request...\nhttps://github.com/org/repo/pull/123\nDone.", "https://github.com/org/repo/pull/123"},
		{"GitLab MR URL", "https://gitlab.com/org/repo/-/merge_requests/42", "https://gitlab.com/org/repo/-/merge_requests/42"},
		{"Bitbucket PR URL", "https://bitbucket.org/team/repo/pull-requests/7", "https://bitbucket.org/team/repo/pull-requests/7"},
		{"self-hosted GitHub", "https://github.company.com/team/repo/pull/99", "https://github.company.com/team/repo/pull/99"},
		{"ignores pull/new from git push", "https://github.com/org/repo/pull/new/feat-branch", ""},
		{"no PR URL", "file1.go\nfile2.go\nok", ""},
		{"nil input", nil, ""},
		{"Bash response dict with PR in stdout", map[string]any{
			"stdout": "Warning: 2 uncommitted changes\nhttps://github.com/dash0hq/dash0-agent-plugin/pull/94",
			"stderr": "",
		}, "https://github.com/dash0hq/dash0-agent-plugin/pull/94"},
		{"empty string", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, ExtractPRURL(tt.input))
		})
	}
}

func TestCreatesPullRequest(t *testing.T) {
	tests := []struct {
		name      string
		toolName  string
		toolInput any
		expected  bool
	}{
		{"gh pr create", "Bash", "gh pr create --fill", true},
		{"gh pr create after cd", "Bash", map[string]any{"command": "cd repo && gh pr create --title x"}, true},
		{"gh with repo flag", "Bash", "gh -R org/repo pr create", true},
		{"glab mr create", "Bash", "glab mr create --fill", true},
		{"command as argument list", "shell", map[string]any{"command": []any{"gh", "pr", "create"}}, true},
		{"GitHub MCP create", "mcp__github__create_pull_request", map[string]any{"title": "x"}, true},
		{"GitLab MCP create", "mcp__gitlab__create_merge_request", map[string]any{"title": "x"}, true},
		{"camelCase MCP create", "mcp__bitbucket__createPullRequest", map[string]any{"title": "x"}, true},
		{"Grok Build MCP create", "create_pull_request", map[string]any{"title": "x"}, true},
		{"path-qualified gh", "Bash", "/opt/homebrew/bin/gh pr create --fill", true},
		{"gh inside bash -c", "Bash", `bash -c "gh pr create --fill"`, true},
		{"gh.exe on Windows", "Bash", `gh.exe pr create --fill`, true},
		{"GitLab push option", "Bash", "git push -o merge_request.create origin feature", true},
		{"GitLab long push option", "Bash", "git push --push-option=merge_request.create -u origin feature", true},
		{"create after a gh flag naming pr", "Bash", "gh --repo org/pr-tools pr create --fill", true},
		{"create then checks", "Bash", "gh pr create --fill && gh pr checks --watch", true},
		{"create then auto-merge", "Bash", "gh pr create --fill && gh pr merge --auto --squash", true},
		{"glab mr new", "Bash", "glab mr new --fill", true},
		{"gh inside sh -c single quotes", "Bash", "sh -c 'gh pr create --fill'", true},
		{"gh pr new alias", "Bash", "gh pr new --fill", true},
		// Accepted: the regex does not parse shell quoting, and agents rarely write this.
		{"create inside quoted text", "Bash", "echo 'gh pr create' && gh pr view 5", true},
		{"view or create", "Bash", "gh pr view --json url || gh pr create --fill", false},
		{"glab view or create", "Bash", "glab mr view || glab mr create --fill", false},
		{"other push option", "Bash", "git push -o ci.skip origin feature", false},
		{"GitHub MCP review", "mcp__github__create_pull_request_review", map[string]any{"pull_number": 1}, false},
		{"GitLab MCP note", "mcp__gitlab__create_merge_request_note", map[string]any{"merge_request_iid": 1}, false},
		{"gh pr view", "Bash", "gh pr view 94", false},
		{"gh pr checks", "Bash", "gh pr checks 94 --watch", false},
		{"gh pr list", "Bash", map[string]any{"command": "gh pr list"}, false},
		{"glab mr view", "Bash", "glab mr view 42", false},
		{"another binary named gh-pr", "Bash", "git push | gh-pr create", false},
		{"GitHub MCP get", "mcp__github__get_pull_request", map[string]any{"number": 1}, false},
		{"no input", "Bash", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, CreatesPullRequest(tt.toolName, tt.toolInput))
		})
	}
}

func TestEnrichToolEventPRURLOnlyFromCreate(t *testing.T) {
	resp := map[string]any{"stdout": "https://github.com/org/repo/pull/7\n"}

	created := map[string]any{"tool_name": "Bash", "tool_input": "gh pr create --fill", "tool_response": resp}
	EnrichToolEvent(created)
	assert.Equal(t, "https://github.com/org/repo/pull/7", created["pr_url"])

	viewed := map[string]any{"tool_name": "Bash", "tool_input": "gh pr view 7", "tool_response": resp}
	EnrichToolEvent(viewed)
	assert.NotContains(t, viewed, "pr_url")
}

func TestExtractIssueURL(t *testing.T) {
	tests := []struct {
		name     string
		input    any
		expected string
	}{
		{"GitHub issue", "https://github.com/dash0hq/dash0-agent-plugin/issues/91", "https://github.com/dash0hq/dash0-agent-plugin/issues/91"},
		{"GitLab issue", "https://gitlab.com/org/repo/issues/42", "https://gitlab.com/org/repo/issues/42"},
		{"issue in Bash stdout", map[string]any{
			"stdout": "Created issue https://github.com/org/repo/issues/5\n",
		}, "https://github.com/org/repo/issues/5"},
		{"no issue URL", "file1.go\nfile2.go", ""},
		{"nil", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, ExtractIssueURL(tt.input))
		})
	}
}

func TestExtractCommitSHA(t *testing.T) {
	tests := []struct {
		name     string
		input    any
		expected string
	}{
		{"git commit output", "[feat/my-branch 82717dc] feat: add new feature\n 4 files changed", "82717dc"},
		{"full SHA", "[main abcdef1234567890abcdef1234567890abcdef12] fix: bug", "abcdef1234567890abcdef1234567890abcdef12"},
		{"Bash response dict", map[string]any{
			"stdout": "[feat/extract-pr-urls a1b2c3d] feat: extract PR URLs\n 3 files changed",
		}, "a1b2c3d"},
		{"no commit", "file1.go\nfile2.go", ""},
		{"nil", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, ExtractCommitSHA(tt.input))
		})
	}
}

func TestExtractLinesCounts(t *testing.T) {
	tests := []struct {
		name        string
		input       any
		wantAdded   int
		wantRemoved int
	}{
		{
			"Edit with additions and removals",
			map[string]any{
				"structuredPatch": []any{
					map[string]any{
						"filePath": "main.go",
						"lines": []any{
							" unchanged line",
							"-old line 1",
							"-old line 2",
							"+new line 1",
							"+new line 2",
							"+new line 3",
							" another unchanged",
						},
					},
				},
			},
			3, 2,
		},
		{
			"Write (new file, no patches)",
			map[string]any{
				"structuredPatch": []any{},
			},
			0, 0,
		},
		{
			"nil input",
			nil,
			0, 0,
		},
		{
			"string input (not a map)",
			"some text response",
			0, 0,
		},
		{
			"map without structuredPatch",
			map[string]any{"filePath": "/tmp/file.go"},
			0, 0,
		},
		{
			"multiple patches across files",
			map[string]any{
				"structuredPatch": []any{
					map[string]any{
						"filePath": "a.go",
						"lines":    []any{"+added1", "+added2", "-removed1"},
					},
					map[string]any{
						"filePath": "b.go",
						"lines":    []any{"+added3", "-removed2", "-removed3"},
					},
				},
			},
			3, 3,
		},
		{
			"patch with missing lines field",
			map[string]any{
				"structuredPatch": []any{
					map[string]any{"filePath": "c.go"},
				},
			},
			0, 0,
		},
		{
			"empty line strings are skipped",
			map[string]any{
				"structuredPatch": []any{
					map[string]any{
						"lines": []any{"", "+added", ""},
					},
				},
			},
			1, 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			added, removed := ExtractLinesCounts(tt.input)
			assert.Equal(t, tt.wantAdded, added, "lines added")
			assert.Equal(t, tt.wantRemoved, removed, "lines removed")
		})
	}
}

func TestExtractBashCommandFamily(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  string
	}{
		{"simple command", "git status", "git"},
		{"command with args", "npm install express", "npm"},
		{"env var prefix", "FOO=bar git push", "git"},
		{"multiple env vars", "A=1 B=2 docker build .", "docker"},
		{"chained commands", "cd /tmp && make build", "cd"},
		{"absolute path", "/usr/bin/git log", "git"},
		{"empty input", "", ""},
		{"only env vars", "FOO=bar", ""},
		{"command with flags", "ls -la /tmp", "ls"},
		{"map with command field", map[string]any{"command": "git log --oneline -3", "description": "Show log"}, "git"},
		{"map with env var prefix", map[string]any{"command": "DASH0_DEBUG=true claude --debug"}, "claude"},
		{"map without command field", map[string]any{"description": "no command"}, ""},
		{"nil input", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ExtractBashCommandFamily(tt.input))
		})
	}
}

func TestExtractSkillName(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  string
	}{
		{"valid skill JSON string", `{"skill":"translation-updater","args":"Add translations"}`, "translation-updater"},
		{"skill only JSON string", `{"skill":"reviewer"}`, "reviewer"},
		{"empty input", "", ""},
		{"invalid JSON", "not json", ""},
		{"missing skill field string", `{"args":"something"}`, ""},
		{"null skill string", `{"skill":null}`, ""},
		{"map with skill field", map[string]any{"skill": "keybindings-help"}, "keybindings-help"},
		{"map without skill field", map[string]any{"args": "something"}, ""},
		{"nil input", nil, ""},
		// Amp's skill tool names the field "name". Measured verbatim off the
		// wire: {"event":"tool.call","payload":{"tool":"skill",
		// "input":{"name":"qa-echo"}}}.
		{"amp name field string", `{"name":"qa-echo"}`, "qa-echo"},
		{"amp name field map", map[string]any{"name": "qa-echo"}, "qa-echo"},
		// "skill" wins, so a harness sending both keeps its old answer.
		{"skill beats name", map[string]any{"skill": "chosen", "name": "ignored"}, "chosen"},
		{"empty skill falls back to name", map[string]any{"skill": "", "name": "qa-echo"}, "qa-echo"},
		{"null name string", `{"name":null}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ExtractSkillName(tt.input))
		})
	}
}

func TestExtractMCPServer(t *testing.T) {
	tests := []struct {
		name     string
		toolName string
		want     string
	}{
		{"linear server", "mcp__linear-server__list_issues", "linear-server"},
		{"github", "mcp__github__create_pull_request", "github"},
		{"slack", "mcp__slack__send_message", "slack"},
		{"claude_ai namespace", "mcp__claude_ai_Linear__list_projects", "claude_ai_Linear"},
		{"dash0", "mcp__dash0__query_metrics", "dash0"},
		{"not MCP", "Bash", ""},
		{"partial MCP prefix", "mcp__", ""},
		{"no tool part", "mcp__server", "server"},
		{"empty", "", ""},
		{"UUID server", "mcp__1a66ca22-a5b4-4d91-b577-b64d7f7bc86c__read_thread", ""},
		{"uppercase UUID", "mcp__1A66CA22-A5B4-4D91-B577-B64D7F7BC86C__read_thread", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ExtractMCPServer(tt.toolName))
		})
	}
}

func TestEnrichToolEventMCPServer(t *testing.T) {
	desktopHookServer := map[string]any{"name": "b47efb4c-8952-4746-9962-e2b441b291ba", "source": "sdk"}
	tests := []struct {
		name     string
		toolName string
		reported any
		want     any
	}{
		{"CLI connector keeps the tool-name server", "mcp__claude_ai_Linear__whoami", map[string]any{"name": "claude.ai Linear", "source": "claudeai"}, "claude_ai_Linear"},
		{"Desktop connector with hook object", "mcp__b47efb4c-8952-4746-9962-e2b441b291ba__whoami", desktopHookServer, "claude.ai connector"},
		{"UUID server without hook object stays unnamed", "mcp__b47efb4c-8952-4746-9962-e2b441b291ba__whoami", nil, nil},
		{"hook object on a non-MCP tool name", "whoami", map[string]any{"name": "linear", "source": "plugin"}, "linear"},
		{"source-set placeholder survives", "run_terminal_cmd", "grok-build", "grok-build"},
		{"unusable hook object is dropped", "Bash", map[string]any{"source": "sdk"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			event := map[string]any{"tool_name": tt.toolName}
			if tt.reported != nil {
				event["mcp_server"] = tt.reported
			}
			EnrichToolEvent(event)
			assert.Equal(t, tt.want, event["mcp_server"])
		})
	}
}

func TestNormalizeMCPToolName(t *testing.T) {
	tests := []struct {
		name     string
		toolName string
		want     string
	}{
		{"strips server", "mcp__slack__send_message", "send_message"},
		{"strips UUID server", "mcp__1a66ca22-a5b4-4d91-b577-b64d7f7bc86c__read_thread", "read_thread"},
		{"strips namespace", "mcp__claude_ai_Linear__list_projects", "list_projects"},
		{"non-MCP unchanged", "Bash", "Bash"},
		{"partial prefix unchanged", "mcp__server", "mcp__server"},
		{"empty tool part unchanged", "mcp__server__", "mcp__server__"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, NormalizeMCPToolName(tt.toolName))
		})
	}
}

func TestExtractAgentIDFromResponse(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  string
	}{
		{"JSON string with agentId", `{"agentId":"a13ff1c4e70c41cd1","agentType":"general-purpose","content":[]}`, "a13ff1c4e70c41cd1"},
		{"map with agentId", map[string]any{"agentId": "abc123", "agentType": "general-purpose"}, "abc123"},
		{"missing agentId in JSON", `{"no_agent":"here"}`, ""},
		{"invalid JSON", "not json", ""},
		{"nil input", nil, ""},
		{"non-string non-map", 42, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ExtractAgentIDFromResponse(tt.input))
		})
	}
}

// Copilot ships no arguments for its skill tool and names the skill in a vendor
// attribute, so its source sets skill_name before this runs. The route still has
// to be labelled, or Copilot skills land without a skill_source and drop out of
// any query that splits the two routes.
func TestEnrichToolEvent_skillSource(t *testing.T) {
	t.Run("name from the tool arguments", func(t *testing.T) {
		event := map[string]any{
			"tool_name":  "Skill",
			"tool_input": map[string]any{"skill": "code-review"},
		}
		EnrichToolEvent(event)
		assert.Equal(t, "code-review", event["skill_name"])
		assert.Equal(t, skillSourceModel, event["skill_source"])
	})

	t.Run("name pre-set by the source, no arguments", func(t *testing.T) {
		event := map[string]any{
			"tool_name":  "skill",
			"skill_name": "dash0-e2e-probe",
		}
		EnrichToolEvent(event)
		assert.Equal(t, "dash0-e2e-probe", event["skill_name"])
		assert.Equal(t, skillSourceModel, event["skill_source"])
	})

	// OpenCode V2 reaches both: it sets skill_name from the event metadata and
	// passes the tool's arguments through. The metadata is the resolved name,
	// so an argument that disagrees must not rename the skill — without this
	// the "name" key ExtractSkillName learned for Amp silently renames every
	// OpenCode V2 skill span whose arguments spell it differently.
	t.Run("the source's name beats a disagreeing argument", func(t *testing.T) {
		event := map[string]any{
			"tool_name":  "skill",
			"skill_name": "from-metadata",
			"tool_input": map[string]any{"name": "from-args"},
		}
		EnrichToolEvent(event)
		assert.Equal(t, "from-metadata", event["skill_name"])
		assert.Equal(t, skillSourceModel, event["skill_source"])
	})

	t.Run("no skill name anywhere", func(t *testing.T) {
		event := map[string]any{"tool_name": "skill"}
		EnrichToolEvent(event)
		assert.NotContains(t, event, "skill_name")
		assert.NotContains(t, event, "skill_source")
	})
}
