// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package consistency

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// claudeTemplateVar matches a ${NAME} or ${user_config.KEY} reference.
var claudeTemplateVar = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_.]*)\}`)

// claudeAllowedContentVars are the ${...} names the Claude plugin directory
// accepts in a command or skill from an organization it has not verified. Any
// other name is a blocking finding (LOCAL_CODE_MACHINE_VARIABLE), and most of
// them would not be filled in anyway: the Bash tool's environment carries no
// CLAUDE_PLUGIN_OPTION_* value, so the binary must find its configuration
// itself.
var claudeAllowedContentVars = map[string]bool{
	"CLAUDE_PLUGIN_ROOT": true,
	"CLAUDE_PLUGIN_DATA": true,
	"CLAUDE_PROJECT_DIR": true,
	"CLAUDE_SKILL_DIR":   true,
	"CLAUDE_SESSION_ID":  true,
	"CLAUDE_EFFORT":      true,
	"CLAUDE_CONFIG_DIR":  true,
	"CLAUDE_ENV_FILE":    true,
}

// TestClaudeCommandsUseOnlyDirectoryVariables keeps the Claude commands and
// skills to the variables the plugin directory accepts.
func TestClaudeCommandsUseOnlyDirectoryVariables(t *testing.T) {
	root := repoRoot(t)

	// ${user_config.KEY} is accepted only for an option the manifest declares.
	raw, err := os.ReadFile(filepath.Join(root, "claude", ".claude-plugin", "plugin.json"))
	require.NoError(t, err)
	var manifest struct {
		UserConfig map[string]json.RawMessage `json:"userConfig"`
	}
	require.NoError(t, json.Unmarshal(raw, &manifest))

	for _, dir := range []string{"commands", "skills"} {
		base := filepath.Join(root, "claude", dir)
		err = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			for _, m := range claudeTemplateVar.FindAllStringSubmatch(string(raw), -1) {
				name := m[1]
				key, isOption := strings.CutPrefix(name, "user_config.")
				_, declared := manifest.UserConfig[key]
				allowed := claudeAllowedContentVars[name] ||
					strings.HasPrefix(name, "CLAUDE_CODE_") ||
					(isOption && declared)
				assert.Truef(t, allowed,
					"%s references ${%s}; the Claude plugin directory refuses it. "+
						"Let the binary read the value from its configuration instead.", rel, name)
			}
			return nil
		})
		require.NoError(t, err)
	}
}
