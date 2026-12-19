package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// GlobalOptions are the connection flags shared by every subcommand.
type GlobalOptions struct {
	Profile string
	Wiki    string
	URL     string
}

// makeClient resolves the connection and builds a client.
func (g *GlobalOptions) makeClient(ctx context.Context, needToken bool, out, errOut io.Writer) (*Client, error) {
	conn, err := ResolveConnection(g.Profile, g.Wiki, g.URL, needToken, errOut)
	if err != nil {
		return nil, err
	}
	return NewClient(conn), nil
}

// ---- small JSON accessors ----

func getMap(data any) map[string]any {
	m, _ := data.(map[string]any)
	return m
}

func getStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func getNum(m map[string]any, key string) any {
	if m == nil {
		return nil
	}
	return m[key]
}

func getBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

func getList(data any) []any {
	l, _ := data.([]any)
	return l
}

// LoginOptions carries the login flags.
type LoginOptions struct {
	Global   GlobalOptions
	LoginURL string
	Token    string
	JSON     bool
}

// LoginCommand saves a server URL and token after checking them
// (cmd_login).
func LoginCommand(ctx context.Context, opts LoginOptions, stdin io.Reader, out, errOut io.Writer) error {
	rawURL := opts.LoginURL
	if rawURL == "" {
		rawURL = opts.Global.URL
	}
	if rawURL == "" {
		rawURL = os.Getenv(URLEnv)
	}
	if rawURL == "" {
		return usageError("Give the server URL with --url.")
	}
	serverURL, err := NormalizeURL(rawURL)
	if err != nil {
		return err
	}
	token := opts.Token
	if token == "-" {
		reader := bufio.NewReader(stdin)
		line, _ := reader.ReadString('\n')
		token = strings.TrimSpace(line)
	} else if token == "" {
		token = os.Getenv(TokenEnv)
		if token == "" {
			fmt.Fprint(errOut, "Token: ")
			reader := bufio.NewReader(stdin)
			line, _ := reader.ReadString('\n')
			token = strings.TrimSpace(line)
		}
	}
	if token == "" {
		return usageError("No token was given.")
	}
	client := &Client{Base: serverURL, Token: token, Wiki: opts.Global.Wiki, HTTP: httpClient()}
	who, err := client.Get(ctx, "/api/v1/whoami", nil)
	if err != nil {
		return err
	}
	cfg := LoadConfig(errOut)
	name := opts.Global.Profile
	if name == "" && cfg.Default != nil {
		name = *cfg.Default
	}
	if name == "" {
		name = "default"
	}
	profile := &Profile{URL: serverURL, Token: token}
	if opts.Global.Wiki != "" {
		profile.Wiki = opts.Global.Wiki
	}
	cfg.Profiles[name] = profile
	if cfg.Default == nil || *cfg.Default == "" {
		empty := name
		cfg.Default = &empty
	}
	path, err := SaveConfig(cfg)
	if err != nil {
		return err
	}
	if opts.JSON {
		PrintJSON(out, map[string]any{"profile": name, "url": serverURL, "config": path, "whoami": who})
		return nil
	}
	whoMap := getMap(who)
	scopes := getList(whoMap["scopes"])
	scopeList := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		scopeList = append(scopeList, fmt.Sprint(scope))
	}
	admin := ""
	if getBool(whoMap, "admin") {
		admin = "yes"
	} else {
		admin = "no"
	}
	fmt.Fprintf(out, "Signed in to %s as '%s' on wiki '%s'.\n", serverURL, getStr(whoMap, "label"), getStr(whoMap, "wiki"))
	fmt.Fprintf(out, "Scopes: %s. Admin: %s.\n", strings.Join(scopeList, ", "), admin)
	fmt.Fprintf(out, "Profile '%s' is saved in %s.\n", name, path)
	return nil
}

// StatusCommand shows the server, the wiki, and your access (cmd_status).
func StatusCommand(ctx context.Context, global GlobalOptions, jsonOut bool, out, errOut io.Writer) error {
	conn, err := ResolveConnection(global.Profile, global.Wiki, global.URL, true, errOut)
	if err != nil {
		return err
	}
	client := NewClient(conn)
	who, err := client.Get(ctx, "/api/v1/whoami", nil)
	if err != nil {
		return err
	}
	overview, err := client.Get(ctx, "/api/v1/overview", nil)
	if err != nil {
		return err
	}
	if jsonOut {
		PrintJSON(out, map[string]any{"profile": conn.Profile, "url": conn.URL, "whoami": who, "overview": overview})
		return nil
	}
	whoMap := getMap(who)
	ovMap := getMap(overview)
	profileName := conn.Profile
	if profileName == "" {
		profileName = "(environment)"
	}
	scopes := getList(whoMap["scopes"])
	scopeList := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		scopeList = append(scopeList, fmt.Sprint(scope))
	}
	fmt.Fprintf(out, "Server:   %s\n", conn.URL)
	fmt.Fprintf(out, "Profile:  %s\n", profileName)
	fmt.Fprintf(out, "Wiki:     %s\n", getStr(whoMap, "wiki"))
	fmt.Fprintf(out, "Identity: %s (scopes: %s)\n", getStr(whoMap, "label"), strings.Join(scopeList, ", "))
	if ovMap != nil {
		fmt.Fprintf(out, "Version:  %s\n", getStr(ovMap, "server_version"))
		fmt.Fprintf(out, "Seq:      %v\n", getNum(ovMap, "seq"))
		fmt.Fprintf(out, "Pages:    %v (%v sections, %v bytes)\n", getNum(ovMap, "pages"), getNum(ovMap, "sections"), getNum(ovMap, "bytes"))
		vectors := "off"
		if getBool(ovMap, "vectors_enabled") {
			vectors = "on"
		}
		fmt.Fprintf(out, "Vectors:  %s (lag %v)\n", vectors, getNum(ovMap, "vector_lag"))
		raw := "off"
		if getBool(ovMap, "raw_enabled") {
			raw = "on"
		}
		fmt.Fprintf(out, "Raw:      %s\n", raw)
		decisions := getMap(ovMap["decisions"])
		decState := "off"
		if getBool(decisions, "enabled") {
			decState = "on"
		}
		fmt.Fprintf(out, "Decisions: %s (%s, %s)\n", decState, getStr(decisions, "backend"), getStr(decisions, "model"))
		fmt.Fprintf(out, "Open review flags: %v\n", getNum(ovMap, "open_review_flags"))
	}
	return nil
}

// WikiCommand creates or lists wikis (cmd_wiki).
func WikiCommand(ctx context.Context, global GlobalOptions, action, id string, jsonOut bool, out, errOut io.Writer) error {
	client, err := global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	if action == "create" {
		result, err := client.Post(ctx, "/api/v1/admin/wikis", map[string]any{"id": id}, false)
		if err != nil {
			return err
		}
		if jsonOut {
			PrintJSON(out, result)
			return nil
		}
		created := ""
		if m := getMap(result); m != nil {
			if c, ok := m["created"].(bool); ok && c {
				created = "is created"
			}
		}
		if created == "" {
			created = "exists"
		}
		fmt.Fprintf(out, "Wiki '%s' %s.\n", id, created)
		return nil
	}
	result, err := client.Get(ctx, "/api/v1/admin/wikis", nil)
	if err != nil {
		return err
	}
	if jsonOut {
		PrintJSON(out, result)
		return nil
	}
	for _, item := range getList(result) {
		m := getMap(item)
		fmt.Fprintf(out, "%s\tcreated %s by %s\n", getStr(m, "id"), getStr(m, "created_at"), getStr(m, "created_by"))
	}
	return nil
}

func parseScopes(value string) ([]string, error) {
	var scopes []string
	for _, scope := range strings.Split(value, ",") {
		scope = strings.TrimSpace(scope)
		if scope != "" {
			scopes = append(scopes, scope)
		}
	}
	allowed := map[string]bool{"read": true, "write": true, "raw:write": true, "admin": true}
	for _, scope := range scopes {
		if !allowed[scope] {
			return nil, usageError("Scopes must be a comma list of admin, raw:write, read, write.")
		}
	}
	if len(scopes) == 0 {
		return nil, usageError("Scopes must be a comma list of admin, raw:write, read, write.")
	}
	return scopes, nil
}

// TokenCommand creates, lists, or revokes agent tokens (cmd_token).
func TokenCommand(ctx context.Context, global GlobalOptions, action, id, label, scopesArg string, jsonOut bool, out, errOut io.Writer) error {
	client, err := global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	switch action {
	case "create":
		scopes, err := parseScopes(scopesArg)
		if err != nil {
			return err
		}
		body := map[string]any{"label": label, "scopes": scopes}
		if global.Wiki != "" {
			body["wiki"] = global.Wiki
		}
		result, err := client.Post(ctx, "/api/v1/admin/tokens", body, false)
		if err != nil {
			return err
		}
		if jsonOut {
			PrintJSON(out, result)
			return nil
		}
		m := getMap(result)
		fmt.Fprintln(out, getStr(m, "token"))
		info := getMap(m["info"])
		scopeList := getList(info["scopes"])
		scopeTexts := make([]string, 0, len(scopeList))
		for _, scope := range scopeList {
			scopeTexts = append(scopeTexts, fmt.Sprint(scope))
		}
		Note(errOut, fmt.Sprintf("Token '%s' (%s) has scopes %s.", getStr(info, "label"), getStr(info, "id"), strings.Join(scopeTexts, ", ")))
		Note(errOut, "Keep this token secret. The server does not show it again.")
		return nil
	case "list":
		query := url.Values{}
		if global.Wiki != "" {
			query.Set("wiki", global.Wiki)
		}
		result, err := client.Get(ctx, "/api/v1/admin/tokens", query)
		if err != nil {
			return err
		}
		if jsonOut {
			PrintJSON(out, result)
			return nil
		}
		for _, item := range getList(result) {
			m := getMap(item)
			state := "active"
			if getStr(m, "revoked_at") != "" {
				state = "revoked"
			}
			lastUsed := getStr(m, "last_used_at")
			if lastUsed == "" {
				lastUsed = "never"
			}
			scopeList := getList(m["scopes"])
			scopeTexts := make([]string, 0, len(scopeList))
			for _, scope := range scopeList {
				scopeTexts = append(scopeTexts, fmt.Sprint(scope))
			}
			fmt.Fprintf(out, "%s\t%s\t%s\t%s\tlast used %s\n", getStr(m, "id"), getStr(m, "label"), strings.Join(scopeTexts, ","), state, lastUsed)
		}
		return nil
	default: // revoke
		path := "/api/v1/admin/tokens/" + url.PathEscape(id)
		query := url.Values{}
		if global.Wiki != "" {
			query.Set("wiki", global.Wiki)
		}
		idem := true
		result, err := client.Call(ctx, "DELETE", path, query, nil, &idem)
		if err != nil {
			return err
		}
		if jsonOut {
			if result == nil {
				result = map[string]any{"revoked": id}
			}
			PrintJSON(out, result)
			return nil
		}
		fmt.Fprintf(out, "Token %s is revoked.\n", id)
		return nil
	}
}

// PairCommand creates a one-time pairing code (cmd_pair).
func PairCommand(ctx context.Context, global GlobalOptions, label, scopesArg string, jsonOut bool, out, errOut io.Writer) error {
	client, err := global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	scopes, err := parseScopes(scopesArg)
	if err != nil {
		return err
	}
	body := map[string]any{"label": label, "scopes": scopes}
	if global.Wiki != "" {
		body["wiki"] = global.Wiki
	}
	result, err := client.Post(ctx, "/api/v1/admin/pairing-codes", body, false)
	if err != nil {
		return err
	}
	if jsonOut {
		PrintJSON(out, result)
		return nil
	}
	fmt.Fprintln(out, getStr(getMap(result), "code"))
	Note(errOut, fmt.Sprintf("The code expires at %s. Enter it on the server sign-in page.", getStr(getMap(result), "expires_at")))
	return nil
}

// SearchOptions carries the remote search flags.
type SearchOptions struct {
	Global      GlobalOptions
	Query       string
	Top         *int
	Type        string
	Tag         string
	Since       string
	Granularity string
	PerPage     *int
	Lexical     bool
	JSON        bool
}

// SearchRemoteCommand searches the hosted wiki (cmd_search).
func SearchRemoteCommand(ctx context.Context, opts SearchOptions, out, errOut io.Writer) error {
	client, err := opts.Global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	body := map[string]any{"query": opts.Query}
	if opts.Top != nil {
		body["top"] = *opts.Top
	}
	if opts.Type != "" {
		body["type"] = opts.Type
	}
	if opts.Tag != "" {
		body["tag"] = opts.Tag
	}
	if opts.Since != "" {
		body["since"] = opts.Since
	}
	if opts.Granularity != "" {
		body["granularity"] = opts.Granularity
	}
	if opts.PerPage != nil {
		body["per_page"] = *opts.PerPage
	}
	if opts.Lexical {
		body["mode"] = "lexical"
	}
	result, err := client.Post(ctx, "/api/v1/search", body, true)
	if err != nil {
		return err
	}
	if opts.JSON {
		PrintJSON(out, result)
		return nil
	}
	m := getMap(result)
	rows := getList(m["results"])
	if len(rows) == 0 {
		fmt.Fprintln(out, "No results.")
	}
	for i, row := range rows {
		r := getMap(row)
		heading := ""
		var headings []string
		for _, part := range getList(r["heading_path"]) {
			headings = append(headings, fmt.Sprint(part))
		}
		if len(headings) > 0 {
			heading = " # " + strings.Join(headings, " > ")
		}
		retrievers := make([]string, 0, 4)
		for _, retr := range getList(r["retrievers"]) {
			retrievers = append(retrievers, fmt.Sprint(retr))
		}
		score := 0.0
		if s, ok := r["score"].(float64); ok {
			score = s
		}
		fmt.Fprintf(out, "%d. %s%s  (%.4f, %s)\n", i+1, getStr(r, "rel_path"), heading, score, strings.Join(retrievers, "+"))
		snippet := strings.ReplaceAll(strings.TrimSpace(getStr(r, "snippet")), "\n", " ")
		if snippet != "" {
			fmt.Fprintf(out, "   %s\n", snippet)
		}
	}
	meta := []string{fmt.Sprintf("mode %s", getStr(m, "mode"))}
	if v := getNum(m, "vector_lag"); v != nil {
		meta = append(meta, fmt.Sprintf("vector lag %v", v))
	}
	Note(errOut, strings.Join(meta, "; "))
	return nil
}

// ReadOptions carries the remote read flags.
type ReadOptions struct {
	Global    GlobalOptions
	Paths     []string
	Heading   string
	StartLine *int
	EndLine   *int
	JSON      bool
}

// ReadCommand prints one or more hosted pages (cmd_read).
func ReadCommand(ctx context.Context, opts ReadOptions, out, errOut io.Writer) error {
	client, err := opts.Global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	body := map[string]any{"paths": opts.Paths}
	if opts.Heading != "" {
		body["heading"] = opts.Heading
	}
	if opts.StartLine != nil {
		body["start_line"] = *opts.StartLine
	}
	if opts.EndLine != nil {
		body["end_line"] = *opts.EndLine
	}
	result, err := client.Post(ctx, "/api/v1/read", body, true)
	if err != nil {
		return err
	}
	m := getMap(result)
	if opts.JSON {
		PrintJSON(out, result)
	} else {
		pages := getList(m["pages"])
		for _, page := range pages {
			p := getMap(page)
			if len(pages) > 1 {
				fmt.Fprintf(out, "==> %s (rev %v) <==\n", getStr(p, "path"), getNum(p, "rev"))
			}
			content := getStr(p, "content")
			if content != "" && !strings.HasSuffix(content, "\n") {
				content += "\n"
			}
			fmt.Fprint(out, content)
		}
	}
	missing := getList(m["missing"])
	for _, path := range missing {
		Note(errOut, fmt.Sprintf("Missing: %v", path))
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing pages")
	}
	return nil
}

// CommitOptions carries the remote commit flags.
type CommitOptions struct {
	Global  GlobalOptions
	Ops     string // file path or "-" for stdin
	Message string
	Log     string
	JSON    bool
}

// CommitCommand sends a commit from a JSON file (cmd_commit).
func CommitCommand(ctx context.Context, opts CommitOptions, stdin io.Reader, out, errOut io.Writer) error {
	var text []byte
	var err error
	if opts.Ops == "-" {
		text, err = io.ReadAll(stdin)
	} else {
		path := opts.Ops
		if strings.HasPrefix(path, "~") {
			home, _ := os.UserHomeDir()
			path = filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
		text, err = os.ReadFile(path)
		if err != nil {
			return usageError("Cannot read %s: %v", opts.Ops, err)
		}
	}
	var decoded any
	if err := json.Unmarshal(text, &decoded); err != nil {
		return usageError("The ops file is not valid JSON: %v", err)
	}
	var body map[string]any
	switch value := decoded.(type) {
	case []any:
		body = map[string]any{"ops": value}
	case map[string]any:
		if _, ok := value["ops"].([]any); !ok {
			return usageError("The ops file must be a list of ops or an object with an 'ops' list.")
		}
		body = value
	default:
		return usageError("The ops file must be a list of ops or an object with an 'ops' list.")
	}
	if opts.Message != "" {
		body["message"] = opts.Message
	}
	if opts.Log != "" {
		body["log"] = opts.Log
	}
	if msg, _ := body["message"].(string); msg == "" {
		return usageError("A commit needs a message. Use --message or put 'message' in the file.")
	}
	client, err := opts.Global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	result, err := client.Post(ctx, "/api/v1/commit", body, false)
	if err != nil {
		return err
	}
	if opts.JSON {
		PrintJSON(out, result)
		return nil
	}
	m := getMap(result)
	fmt.Fprintf(out, "Commit %s at seq %v.\n", getStr(m, "commit_id"), getNum(m, "seq"))
	for _, changed := range getList(m["changed"]) {
		ch := getMap(changed)
		state := fmt.Sprintf("rev %v", getNum(ch, "rev"))
		if getBool(ch, "deleted") {
			state = "deleted"
		}
		fmt.Fprintf(out, "  %s (%s)\n", getStr(ch, "path"), state)
	}
	if flags := getNum(m, "review_flags"); flags != nil {
		fmt.Fprintf(out, "Review flags: %v\n", flags)
	}
	return nil
}

// HistoryOptions carries the remote history flags.
type HistoryOptions struct {
	Global    GlobalOptions
	Path      string
	Limit     *int
	BeforeSeq *int
	Diff      []int
	Rev       *int
	Revert    string
	JSON      bool
}

// HistoryCommand shows commits, a diff, an old revision, or reverts
// (cmd_history).
func HistoryCommand(ctx context.Context, opts HistoryOptions, out, errOut io.Writer) error {
	client, err := opts.Global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	if opts.Revert != "" {
		result, err := client.Post(ctx, "/api/v1/revert", map[string]any{"commit_id": opts.Revert}, false)
		if err != nil {
			return err
		}
		if opts.JSON {
			PrintJSON(out, result)
			return nil
		}
		m := getMap(result)
		fmt.Fprintf(out, "Reverted with commit %s at seq %v.\n", getStr(m, "commit_id"), getNum(m, "seq"))
		return nil
	}
	if len(opts.Diff) == 2 || opts.Rev != nil {
		if opts.Path == "" {
			return usageError("Give a page path for --diff or --rev.")
		}
		if len(opts.Diff) == 2 {
			query := url.Values{}
			query.Set("path", opts.Path)
			query.Set("from", strconv.Itoa(opts.Diff[0]))
			query.Set("to", strconv.Itoa(opts.Diff[1]))
			result, err := client.Get(ctx, "/api/v1/diff", query)
			if err != nil {
				return err
			}
			if opts.JSON {
				PrintJSON(out, result)
				return nil
			}
			fmt.Fprint(out, getStr(getMap(result), "diff"))
			return nil
		}
		query := url.Values{}
		query.Set("path", opts.Path)
		query.Set("rev", strconv.Itoa(*opts.Rev))
		result, err := client.Get(ctx, "/api/v1/revision", query)
		if err != nil {
			return err
		}
		if opts.JSON {
			PrintJSON(out, result)
			return nil
		}
		fmt.Fprint(out, getStr(getMap(result), "content"))
		return nil
	}
	query := url.Values{}
	if opts.Path != "" {
		query.Set("path", opts.Path)
	}
	if opts.Limit != nil {
		query.Set("limit", strconv.Itoa(*opts.Limit))
	}
	if opts.BeforeSeq != nil {
		query.Set("before_seq", strconv.Itoa(*opts.BeforeSeq))
	}
	result, err := client.Get(ctx, "/api/v1/history", query)
	if err != nil {
		return err
	}
	if opts.JSON {
		PrintJSON(out, result)
		return nil
	}
	for _, item := range getList(result) {
		c := getMap(item)
		var paths []string
		for _, p := range getList(c["paths"]) {
			paths = append(paths, fmt.Sprint(p))
		}
		fmt.Fprintf(out, "%v\t%s\t%s\t%s\t[%s]\n", getNum(c, "seq"), getStr(c, "created_at"), getStr(c, "author"), getStr(c, "message"), strings.Join(paths, ", "))
	}
	return nil
}

// StatsCommand shows the hosted wiki stats (cmd_stats).
func StatsCommand(ctx context.Context, global GlobalOptions, jsonOut bool, out, errOut io.Writer) error {
	client, err := global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	result, err := client.Get(ctx, "/api/v1/stats", nil)
	if err != nil {
		return err
	}
	PrintJSON(out, result)
	return nil
}

// LintOptions carries the remote lint flags.
type LintOptions struct {
	Global    GlobalOptions
	StaleDays *int
	JSON      bool
}

// LintRemoteCommand checks the hosted wiki structure (cmd_lint).
func LintRemoteCommand(ctx context.Context, opts LintOptions, out, errOut io.Writer) error {
	client, err := opts.Global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	body := map[string]any{}
	if opts.StaleDays != nil {
		body["stale_days"] = *opts.StaleDays
	}
	result, err := client.Post(ctx, "/api/v1/lint", body, true)
	if err != nil {
		return err
	}
	PrintJSON(out, result)
	return nil
}

// GraphOptions carries the remote graph flags.
type GraphOptions struct {
	Global    GlobalOptions
	Op        string
	Args      []string
	Depth     *int
	Predicate string
	Node      string
	Status    string
	Limit     *int
	MaxDepth  *int
	Format    string
	JSON      bool
}

// GraphRemoteCommand queries the hosted knowledge graph (cmd_graph).
func GraphRemoteCommand(ctx context.Context, opts GraphOptions, out, errOut io.Writer) error {
	client, err := opts.Global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	req := map[string]any{"op": opts.Op}
	switch opts.Op {
	case "neighbors", "facts":
		if len(opts.Args) != 1 {
			return usageError("graph %s needs one node.", opts.Op)
		}
		req["node"] = opts.Args[0]
		if opts.Op == "neighbors" {
			if opts.Depth != nil {
				req["depth"] = *opts.Depth
			}
			if opts.Predicate != "" {
				req["predicate"] = opts.Predicate
			}
		}
	case "edges":
		if len(opts.Args) > 0 {
			return usageError("graph edges takes options only (--node, --predicate, --status, --limit).")
		}
		if opts.Node != "" {
			req["node"] = opts.Node
		}
		if opts.Predicate != "" {
			req["predicate"] = opts.Predicate
		}
		if opts.Status != "" {
			req["status"] = opts.Status
		}
		if opts.Limit != nil {
			req["limit"] = *opts.Limit
		}
	case "path":
		if len(opts.Args) != 2 {
			return usageError("graph path needs two nodes: FROM TO.")
		}
		req["from"] = opts.Args[0]
		req["to"] = opts.Args[1]
		if opts.MaxDepth != nil {
			req["max_depth"] = *opts.MaxDepth
		}
	default: // export
		req["format"] = opts.Format
	}
	result, err := client.Post(ctx, "/api/v1/graph", req, true)
	if err != nil {
		return err
	}
	if opts.Op == "export" && !opts.JSON {
		var text string
		switch value := result.(type) {
		case string:
			text = value
		case map[string]any:
			if s, ok := value["data"].(string); ok {
				text = s
			} else if s, ok := value["content"].(string); ok {
				text = s
			}
		}
		if text != "" {
			if !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			fmt.Fprint(out, text)
			return nil
		}
	}
	PrintJSON(out, result)
	return nil
}

// ReviewOptions carries the remote review flags.
type ReviewOptions struct {
	Global  GlobalOptions
	Resolve string
	Status  string
	Show    string
	JSON    bool
}

// ReviewCommand lists or resolves review flags (cmd_review).
func ReviewCommand(ctx context.Context, opts ReviewOptions, out, errOut io.Writer) error {
	client, err := opts.Global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	if opts.Resolve != "" {
		if opts.Status == "" {
			return usageError("Use --status accepted or --status dismissed with --resolve.")
		}
		path := "/api/v1/review/" + url.PathEscape(opts.Resolve)
		result, err := client.Post(ctx, path, map[string]any{"status": opts.Status}, false)
		if err != nil {
			return err
		}
		if opts.JSON {
			PrintJSON(out, result)
			return nil
		}
		fmt.Fprintf(out, "Review flag %s is %s.\n", opts.Resolve, opts.Status)
		return nil
	}
	query := url.Values{}
	if opts.Show != "all" {
		query.Set("status", opts.Show)
	}
	result, err := client.Get(ctx, "/api/v1/review", query)
	if err != nil {
		return err
	}
	if opts.JSON {
		PrintJSON(out, result)
		return nil
	}
	flags := getList(result)
	if len(flags) == 0 {
		fmt.Fprintln(out, "No review flags.")
	}
	for _, item := range flags {
		f := getMap(item)
		scoreTxt := ""
		if score, ok := f["score"].(float64); ok {
			scoreTxt = fmt.Sprintf(" score %.2f", score)
		}
		fmt.Fprintf(out, "%s\t%s\t%s\t%s%s\t%s\n", getStr(f, "id"), getStr(f, "status"), getStr(f, "kind"), getStr(f, "path"), scoreTxt, getStr(f, "detail"))
	}
	return nil
}

// SettingsCommand shows or changes wiki settings (cmd_settings).
func SettingsCommand(ctx context.Context, global GlobalOptions, sets []string, jsonOut bool, out, errOut io.Writer) error {
	client, err := global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	if len(sets) == 0 {
		result, err := client.Get(ctx, "/api/v1/settings", nil)
		if err != nil {
			return err
		}
		PrintJSON(out, result)
		return nil
	}
	patch := map[string]any{}
	for _, item := range sets {
		key, value, found := strings.Cut(item, "=")
		if !found {
			return usageError("Use key=value for --set, for example decisions.enabled=true. Got: %s", item)
		}
		parts := []string{}
		for _, part := range strings.Split(strings.TrimSpace(key), ".") {
			if part != "" {
				parts = append(parts, part)
			}
		}
		if len(parts) == 0 {
			return usageError("The key is empty in: %s", item)
		}
		node := patch
		for _, part := range parts[:len(parts)-1] {
			next, ok := node[part].(map[string]any)
			if !ok {
				next = map[string]any{}
				node[part] = next
			}
			node = next
		}
		node[parts[len(parts)-1]] = parseSettingValue(strings.TrimSpace(value))
	}
	idem := true
	result, err := client.Call(ctx, "PATCH", "/api/v1/settings", nil, patch, &idem)
	if err != nil {
		return err
	}
	PrintJSON(out, result)
	return nil
}

func parseSettingValue(text string) any {
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return text
	}
	return value
}
