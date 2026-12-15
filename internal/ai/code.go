package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Code is Claude through Claude Code (the claude command) on this computer, signed in with the user's own Claude
// subscription: no API key is needed. Each question is one "claude -p" run with no tools but web search, no MCP
// servers and no settings, saved nowhere.
type Code struct {
	Path, Model string
}

// FindCode is the claude command, if Claude Code is installed; "" when it isn't. The app is often started without
// the user's PATH, so the usual places are tried too.
func FindCode() string {
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, p := range []string{".local/bin/claude", ".claude/local/claude", ".npm-global/bin/claude", "bin/claude"} {
		if st, err := os.Stat(filepath.Join(home, p)); err == nil && !st.IsDir() {
			return filepath.Join(home, p)
		}
	}
	return ""
}

func (c *Code) run(system, user string, args ...string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	all := append([]string{"-p", "--output-format", "json", "--system-prompt", system, "--no-session-persistence",
		"--strict-mcp-config", "--setting-sources", "", "--model", c.Model}, args...)
	cmd := exec.CommandContext(ctx, c.Path, all...)
	// Somewhere with no project of its own.
	cmd.Dir = os.TempDir()
	cmd.Stdin = strings.NewReader(user)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	var r map[string]any
	if json.Unmarshal(out.Bytes(), &r) != nil {
		if err == nil {
			err = fmt.Errorf("nieczytelna odpowiedź")
		}
		msg := strings.TrimSpace(errs.String() + " " + out.String())
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, &Error{WhyOther, fmt.Errorf("Claude Code: %v %s", err, msg)}
	}
	if isErr, _ := r["is_error"].(bool); isErr {
		text, _ := r["result"].(string)
		why := WhyOther
		low := strings.ToLower(text)
		switch {
		case strings.Contains(low, "login") || strings.Contains(low, "log in") || strings.Contains(low, "auth"):
			why = WhyKey
		case strings.Contains(low, "limit") || strings.Contains(low, "overloaded"):
			why = WhyBusy
		}
		return nil, &Error{why, fmt.Errorf("Claude Code: %s", text)}
	}
	return r, nil
}

func (c *Code) Answer(system, user string, schema map[string]any) (string, error) {
	s, _ := json.Marshal(schema)
	r, err := c.run(system, user, "--tools", "", "--json-schema", string(s))
	if err != nil {
		return "", err
	}
	if so, ok := r["structured_output"]; ok && so != nil {
		data, _ := json.Marshal(so)
		return string(data), nil
	}
	text, _ := r["result"].(string)
	return text, nil
}

func (c *Code) Research(system, user string, searches int) (string, error) {
	r, err := c.run(system, user, "--tools", "WebSearch", "--allowed-tools", "WebSearch")
	if err != nil {
		return "", err
	}
	text, _ := r["result"].(string)
	return text, nil
}
