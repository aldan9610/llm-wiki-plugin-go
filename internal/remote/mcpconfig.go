package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// MCPClients lists the supported agent client identifiers.
var MCPClients = []string{"claude-code", "codex", "cursor", "gemini", "opencode", "omp", "pi", "generic"}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// MCPConfig is the generated client configuration snippet.
type MCPConfig struct {
	Target  string   `json:"target"`
	Format  string   `json:"format"`
	Snippet string   `json:"snippet"`
	Notes   []string `json:"notes"`
}

// shellQuote mirrors shlex.quote.
func shellQuote(s string) string {
	safe := regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
	if safe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// BuildMCPConfig returns {target, format, snippet, notes} for one MCP
// client. Without a token the snippet references LLM_WIKI_TOKEN in the
// syntax of the client, so the token never shows in the output
// (build_mcp_config).
func BuildMCPConfig(client, serverURL, name, token, wiki string) *MCPConfig {
	mcpURL := strings.TrimRight(serverURL, "/") + "/mcp"
	extra := map[string]string{}
	if wiki != "" {
		extra["X-LLM-Wiki"] = wiki
	}
	notes := []string{}
	bearer := func(placeholder string) string {
		if token != "" {
			return "Bearer " + token
		}
		return "Bearer " + placeholder
	}
	jsonSnippet := func(obj any) string {
		encoded, err := json.MarshalIndent(obj, "", "  ")
		if err != nil {
			return ""
		}
		return string(encoded) + "\n"
	}

	switch client {
	case "claude-code":
		parts := []string{"claude", "mcp", "add", "--transport", "http", name, mcpURL}
		cmd := strings.Join(parts, " ")
		if token != "" {
			cmd += " --header " + shellQuote(fmt.Sprintf("Authorization: Bearer %s", token))
		} else {
			cmd += ` --header "Authorization: Bearer ${` + TokenEnv + `}"`
			notes = append(notes, fmt.Sprintf("Set %s in your shell first. The shell puts its value into the Claude Code config.", TokenEnv))
		}
		for key, value := range extra {
			cmd += " --header " + shellQuote(fmt.Sprintf("%s: %s", key, value))
		}
		notes = append(notes, "Add --scope user to use the wiki in all projects.")
		return &MCPConfig{Target: "claude mcp add (shell command)", Format: "shell", Snippet: cmd + "\n", Notes: notes}

	case "codex":
		lines := []string{fmt.Sprintf("[mcp_servers.%s]", name), fmt.Sprintf("url = %s", jsonString(mcpURL))}
		headers := map[string]string{}
		for key, value := range extra {
			headers[key] = value
		}
		if token != "" {
			headers["Authorization"] = "Bearer " + token
		} else {
			lines = append(lines, fmt.Sprintf("bearer_token_env_var = %s", jsonString(TokenEnv)))
			notes = append(notes, fmt.Sprintf("Set %s in the environment that starts Codex.", TokenEnv))
		}
		if len(headers) > 0 {
			pairs := make([]string, 0, len(headers))
			for key, value := range headers {
				pairs = append(pairs, fmt.Sprintf("%s = %s", jsonString(key), jsonString(value)))
			}
			lines = append(lines, fmt.Sprintf("http_headers = { %s }", strings.Join(pairs, ", ")))
		}
		return &MCPConfig{Target: "~/.codex/config.toml", Format: "toml", Snippet: strings.Join(lines, "\n") + "\n", Notes: notes}

	case "cursor":
		server := map[string]any{
			"url":     mcpURL,
			"headers": map[string]any{"Authorization": bearer("${env:" + TokenEnv + "}")},
		}
		for key, value := range extra {
			server["headers"].(map[string]any)[key] = value
		}
		if token == "" {
			notes = append(notes, fmt.Sprintf("Set %s in the environment that starts Cursor.", TokenEnv))
		}
		return &MCPConfig{Target: "~/.cursor/mcp.json or .cursor/mcp.json", Format: "json",
			Snippet: jsonSnippet(map[string]any{"mcpServers": map[string]any{name: server}}), Notes: notes}

	case "gemini":
		headers := map[string]any{"Authorization": bearer("${" + TokenEnv + "}")}
		for key, value := range extra {
			headers[key] = value
		}
		server := map[string]any{"httpUrl": mcpURL, "headers": headers}
		if token == "" {
			notes = append(notes, fmt.Sprintf("Set %s in the environment that starts Gemini CLI.", TokenEnv))
		}
		return &MCPConfig{Target: "~/.gemini/settings.json or .gemini/settings.json", Format: "json",
			Snippet: jsonSnippet(map[string]any{"mcpServers": map[string]any{name: server}}), Notes: notes}

	case "opencode":
		headers := map[string]any{"Authorization": bearer("{env:" + TokenEnv + "}")}
		for key, value := range extra {
			headers[key] = value
		}
		server := map[string]any{
			"type":    "remote",
			"url":     mcpURL,
			"enabled": true,
			"headers": headers,
		}
		if token == "" {
			notes = append(notes, fmt.Sprintf("Set %s in the environment that starts OpenCode.", TokenEnv))
		}
		return &MCPConfig{Target: "opencode.json (project) or ~/.config/opencode/opencode.json", Format: "json",
			Snippet: jsonSnippet(map[string]any{"$schema": "https://opencode.ai/config.json", "mcp": map[string]any{name: server}}), Notes: notes}

	case "omp", "pi":
		headers := map[string]any{"Authorization": bearer("${" + TokenEnv + "}")}
		for key, value := range extra {
			headers[key] = value
		}
		server := map[string]any{"type": "http", "url": mcpURL, "headers": headers}
		var target string
		if client == "pi" {
			target = "~/.pi/agent/mcp.json (all projects) or .pi/mcp.json (one project)"
			notes = append(notes, "Run /reload in a Pi session after you change the file.")
		} else {
			target = "~/.omp/agent/mcp.json (all projects) or .omp/mcp.json (one project)"
		}
		if token == "" {
			notes = append(notes, fmt.Sprintf("Set %s in the environment that starts the agent.", TokenEnv))
		}
		return &MCPConfig{Target: target, Format: "json",
			Snippet: jsonSnippet(map[string]any{"mcpServers": map[string]any{name: server}}), Notes: notes}

	default: // generic
		headers := map[string]any{"Authorization": bearer("${" + TokenEnv + "}")}
		for key, value := range extra {
			headers[key] = value
		}
		server := map[string]any{"type": "http", "url": mcpURL, "headers": headers}
		if token == "" {
			notes = append(notes, fmt.Sprintf("Replace ${%s} with the token if your client does not read environment variables.", TokenEnv))
		}
		return &MCPConfig{Target: "MCP client config (Streamable HTTP)", Format: "json",
			Snippet: jsonSnippet(map[string]any{"mcpServers": map[string]any{name: server}}), Notes: notes}
	}
}

func jsonString(s string) string {
	encoded, _ := json.Marshal(s)
	return string(encoded)
}

// MCPConfigOptions carries the mcp-config flags.
type MCPConfigOptions struct {
	Global    GlobalOptions
	Client    string
	Name      string
	ShowToken bool
	JSON      bool
}

// MCPConfigCommand prints MCP configuration for an agent client
// (cmd_mcp_config). The token stays hidden unless --show-token is given.
func MCPConfigCommand(ctx context.Context, opts MCPConfigOptions, out, errOut io.Writer) error {
	if !nameRe.MatchString(opts.Name) {
		return usageError("--name may use only letters, digits, '-' and '_'.")
	}
	conn, err := ResolveConnection(opts.Global.Profile, opts.Global.Wiki, opts.Global.URL, opts.ShowToken, errOut)
	if err != nil {
		return err
	}
	token := ""
	if opts.ShowToken {
		token = conn.Token
	}
	config := BuildMCPConfig(opts.Client, conn.URL, opts.Name, token, conn.Wiki)
	if opts.JSON {
		PrintJSON(out, map[string]any{"client": opts.Client, "target": config.Target, "format": config.Format, "snippet": config.Snippet, "notes": config.Notes})
		return nil
	}
	Note(errOut, fmt.Sprintf("Add this to %s:", config.Target))
	for _, note := range config.Notes {
		Note(errOut, note)
	}
	fmt.Fprint(out, config.Snippet)
	return nil
}
