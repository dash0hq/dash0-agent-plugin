// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dash0hq/dash0-agent-plugin/internal/otlp"
)

// This exercises the shipped registration and bootstrap, with a locally built
// helper in its release cache. The hook inputs follow the public Devin docs;
// this is not a live Devin session and does not prove upstream delivery.
func TestE2EDevinPluginHooks(t *testing.T) {
	root := repoRootDir(t)
	var manifest struct{ Version string }
	data, err := os.ReadFile(filepath.Join(root, "devin", ".devin-plugin", "plugin.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &manifest))
	var hooks map[string][]struct {
		Hooks []struct{ Type, Command string }
	}
	data, err = os.ReadFile(filepath.Join(root, "devin", "hooks.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &hooks))
	require.Len(t, hooks, 4)
	cache := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	bin := filepath.Join(cache, "bin", fmt.Sprintf("devin-on-event-%s-%s-%s%s", manifest.Version, runtime.GOOS, runtime.GOARCH, ext))
	build := exec.Command("go", "build", "-o", bin, "./cmd/devin-on-event")
	build.Dir = root
	out, err := build.CombinedOutput()
	require.NoError(t, err, "%s", out)

	for _, mode := range []string{"default-private", "include-content", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			capture, server := newOTLPCapture(t)
			defer server.Close()
			home, project := t.TempDir(), t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(project, ".devin"), 0o700))
			options := ""
			if mode == "include-content" {
				options = "omit_io: false\n"
			} else if mode == "disabled" {
				options = "enabled: false\n"
			}
			require.NoError(t, os.WriteFile(filepath.Join(project, ".devin", "dash0-agent-plugin.local.md"), []byte(fmt.Sprintf(
				"---\notlp_url: %s\nauth_token: fixture-file-token\ndataset: devin-test\nteam_name: devin-team\n%s---\n", server.URL, options)), 0o600))
			endpointOverride := ""
			run := func(hook, payload string) {
				t.Helper()
				require.Len(t, hooks[hook], 1)
				require.Len(t, hooks[hook][0].Hooks, 1)
				registration := hooks[hook][0].Hooks[0]
				require.Equal(t, "command", registration.Type)
				cmd := exec.Command("bash", "-c", registration.Command)
				cmd.Dir = home // Config and VCS must resolve from DEVIN_PROJECT_DIR.
				cmd.Env = append(os.Environ(),
					"HOME="+home, "USERPROFILE="+home,
					"DEVIN_PLUGIN_ROOT="+filepath.Join(root, "devin"),
					"DEVIN_PROJECT_DIR="+project, "DEVIN_PLUGIN_DATA="+cache,
					"DASH0_PLUGIN_DATA="+t.TempDir(), "DASH0_VERSION=",
					"DEVIN_PLUGIN_OPTION_OTLP_URL="+endpointOverride, "DEVIN_PLUGIN_OPTION_OMIT_IO=",
					"DEVIN_PLUGIN_OPTION_AUTH_TOKEN=fixture-env-token",
					"DEVIN_PLUGIN_OPTION_AUTH_TOKEN_KEYCHAIN_SERVICE=", "DASH0_AUTH_TOKEN_KEYCHAIN_SERVICE=",
					"DEVIN_PLUGIN_OPTION_DEBUG=false", "DEVIN_PLUGIN_OPTION_DEBUG_FILE=",
				)
				cmd.Stdin = strings.NewReader(payload)
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				assert.NoError(t, err, "%s", stderr.String())
				assert.Empty(t, stdout.String(), "observational hooks must never return decisions or context")
			}
			run("SessionStart", `{"hook_event_name":"SessionStart","session_id":"e2e-devin","source":"startup"}`)
			run("UserPromptSubmit", `{"hook_event_name":"UserPromptSubmit","session_id":"e2e-devin","prompt_id":"turn-one","prompt":"private prompt Grüße"}`)
			var wg sync.WaitGroup
			for i := 0; i < 3; i++ {
				wg.Go(func() {
					run("PostToolUse", `{"hook_event_name":"PostToolUse","session_id":"e2e-devin","prompt_id":"turn-one","tool_name":"mcp__github__create_issue","tool_input":{"title":"private input"},"tool_response":{"success":false,"output":"private output","error":"private failure"},"unexpected":"private future field"}`)
				})
			}
			wg.Wait()
			run("Stop", `{"hook_event_name":"Stop","session_id":"e2e-devin","prompt_id":"turn-one","last_assistant_message":"private response Grüße","stop_hook_active":false}`)
			run("Stop", `{"hook_event_name":"Stop","session_id":"e2e-devin","prompt_id":"turn-one"}`)
			run("Stop", `{"hook_event_name":"Stop","session_id":"../bin","prompt_id":"turn-one"}`)
			run("Stop", `null`)
			run("Stop", `{broken`)
			spans := collectSpansQuiet(t, capture)
			if mode == "disabled" {
				assert.Empty(t, spans)
				bodies, _ := capture.snapshot()
				assert.Empty(t, bodies)
				return
			}
			require.Len(t, spans, 4)
			turn := spans[3]
			assert.Equal(t, "chat", turn.Name)
			ids := map[string]bool{}
			for _, tool := range spans[:3] {
				assert.Equal(t, "execute_tool create_issue", tool.Name)
				assert.Equal(t, turn.TraceID, tool.TraceID)
				assert.Equal(t, turn.SpanID, tool.ParentSpanID)
				assert.Equal(t, otlp.StatusCodeError, tool.Status.Code)
				assert.Equal(t, tool.StartTimeUnixNano, tool.EndTimeUnixNano)
				ids[tool.SpanID] = true
			}
			assert.Len(t, ids, 3, "identical concurrent calls must not be collapsed")
			for _, span := range spans {
				attrs := attributesOfSpan(span)
				assert.Equal(t, "e2e-devin", attrs["gen_ai.conversation.id"])
				assert.Equal(t, "devin", attrs["gen_ai.harness.name"])
				assert.Equal(t, "devin-team", attrs["dash0.team.name"])
				assert.Equal(t, "turn-one", attrs["dash0.devin.prompt.id"])
				assert.NotContains(t, attrs, "unexpected")
				assert.NotContains(t, attrs, "gen_ai.usage.input_tokens")
			}
			bodies, auths := capture.snapshot()
			combined := string(bytes.Join(bodies, nil))
			assert.NotContains(t, combined, "private future field")
			if mode == "default-private" {
				assert.NotContains(t, combined, "private")
			} else {
				for _, text := range []string{"private prompt Grüße", "private response Grüße", "private input", "private output", "private failure"} {
					assert.Contains(t, combined, text)
				}
			}
			for _, auth := range auths {
				assert.Equal(t, "Bearer fixture-env-token", auth)
			}
			if mode == "default-private" {
				// Hold a successful tool export past the old two-second lock budget.
				toolReceived := make(chan struct{})
				release := make(chan struct{})
				received := make(chan otlp.Span, 2)
				var releaseOnce sync.Once
				unblock := func() { releaseOnce.Do(func() { close(release) }) }
				slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var req otlp.ExportTracesRequest
					if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&req)) {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					for _, resource := range req.ResourceSpans {
						for _, scope := range resource.ScopeSpans {
							for _, span := range scope.Spans {
								received <- span
								if span.Name == "execute_tool exec" {
									close(toolReceived)
									select {
									case <-release:
									case <-r.Context().Done():
									}
								}
							}
						}
					}
				}))
				defer slow.Close()
				defer unblock()
				endpointOverride = slow.URL
				run("UserPromptSubmit", `{"hook_event_name":"UserPromptSubmit","session_id":"e2e-devin","prompt_id":"slow"}`)
				wg.Go(func() {
					run("PostToolUse", `{"hook_event_name":"PostToolUse","session_id":"e2e-devin","prompt_id":"slow","tool_name":"exec","tool_input":{"command":"true"},"tool_response":{"success":true,"output":""}}`)
				})
				select {
				case <-toolReceived:
				case <-time.After(10 * time.Second):
					t.Fatal("tool export did not reach the receiver")
				}
				timer := time.AfterFunc(3*time.Second, unblock)
				defer timer.Stop()
				run("Stop", `{"hook_event_name":"Stop","session_id":"e2e-devin","prompt_id":"slow"}`)
				wg.Wait()
				require.Len(t, received, 2, "Stop must survive an overlapping slow tool export")
				tool, root := <-received, <-received
				assert.Equal(t, "chat", root.Name)
				assert.Equal(t, tool.TraceID, root.TraceID)
				assert.Equal(t, tool.ParentSpanID, root.SpanID)
				turns, err := os.ReadDir(filepath.Join(cache, "turns"))
				require.NoError(t, err)
				assert.Empty(t, turns, "completed turns must clean up their state")
				endpointOverride = ""
			}
			// Export refusal is fail-open too, even with content enabled.
			server.Close()
			run("UserPromptSubmit", `{"hook_event_name":"UserPromptSubmit","session_id":"e2e-devin","prompt_id":"offline"}`)
			run("Stop", `{"hook_event_name":"Stop","session_id":"e2e-devin","prompt_id":"offline"}`)
		})
	}
}
