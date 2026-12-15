// SPDX-FileCopyrightText: Copyright 2026 Dash0 Inc.
// SPDX-License-Identifier: Apache-2.0

package codex

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
)

// Codex writes the session catalogue near the start of the rollout. Only a
// candidate read reaches here. Stop at that catalogue, and cap the search even
// when absent so its cost doesn't grow with a long conversation.
const catalogueSearchLimit = 1 << 20

func catalogueSkill(transcript, want string) string {
	if transcript == "" || strings.HasSuffix(transcript, ".zst") || want == "" {
		return ""
	}
	f, err := os.Open(transcript)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	var name string
	forEachRecord(io.LimitReader(f, catalogueSearchLimit), func(line rolloutLine) bool {
		if line.Type != "response_item" || line.Payload.Type != "message" || line.Payload.Role != "developer" {
			return true
		}
		// The message can also contain unrelated permission and tool instructions.
		var parts []struct{ Type, Text string }
		if json.Unmarshal(line.Payload.Content, &parts) != nil {
			return true
		}
		var catalogue string
		for _, part := range parts {
			body, ok := strings.CutPrefix(strings.TrimSpace(part.Text), "<skills_instructions>")
			if part.Type != "input_text" || !ok {
				continue
			}
			body, closed := strings.CutSuffix(body, "</skills_instructions>")
			if !closed || catalogue != "" {
				return false
			}
			catalogue = body
		}
		if catalogue == "" {
			return true
		}
		name = listedSkill(catalogue, want)
		return false
	})
	return name
}

var (
	skillRoot  = regexp.MustCompile("^- `(r[0-9]+)` = `([^`]+)`$")
	skillFile  = regexp.MustCompile(`^- ([^ ]+): .*\(file: ([^)]+)\)$`)
	skillShort = regexp.MustCompile(`^- ([^ ]+) \[(r[0-9]+)\](?:: .*)?$`)
	drivePath  = regexp.MustCompile(`^[A-Za-z]:/`)
)

// Look up just the requested path. The catalogue supplies the plugin prefix
// even when the file's own frontmatter contains only the bare name.
func listedSkill(body, want string) string {
	roots := make(map[string]string)
	var heading, found string
	for line := range strings.Lines(body) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			heading = line
			continue
		}
		switch heading {
		case "### Skill roots":
			if m := skillRoot.FindStringSubmatch(line); m != nil {
				if prev, exists := roots[m[1]]; exists && prev != m[2] {
					return ""
				}
				roots[m[1]] = m[2]
			}
		case "### Available skills":
			var name, file string
			if m := skillFile.FindStringSubmatch(line); m != nil {
				name, file = m[1], strings.ReplaceAll(m[2], `\`, "/")
				if alias, rest, ok := strings.Cut(file, "/"); ok && roots[alias] != "" {
					file = joinSkillPath(roots[alias], rest)
				}
			} else if m := skillShort.FindStringSubmatch(line); m != nil {
				bare := m[1][strings.LastIndexByte(m[1], ':')+1:]
				name, file = m[1], skillPath(bare+"/SKILL.md", roots[m[2]])
			}
			if file == "" || skillPath(file, "") != want {
				continue
			}
			if !skillFileName.MatchString(name) || (found != "" && found != name) {
				return ""
			}
			found = name
		}
	}
	return found
}

// Leave parent segments visible for skillPath to reject before cleaning.
func joinSkillPath(root, relative string) string {
	return strings.TrimSuffix(strings.ReplaceAll(root, `\`, "/"), "/") + "/" + relative
}

// Resolve lexically on any host. No filesystem probes or symlink guesses.
func skillPath(file, cwd string) string {
	file = strings.ReplaceAll(file, `\`, "/")
	if !path.IsAbs(file) && !drivePath.MatchString(file) {
		cwd = strings.ReplaceAll(cwd, `\`, "/")
		if !path.IsAbs(cwd) && !drivePath.MatchString(cwd) {
			return ""
		}
		file = joinSkillPath(cwd, file)
	}
	if strings.HasPrefix(file, "//") || strings.Contains(file+"/", "/../") {
		return ""
	}
	return path.Clean(file)
}
