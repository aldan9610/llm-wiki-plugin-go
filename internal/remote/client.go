// Package remote is the Go port of wiki_remote.py: a command-line client
// for a hosted LLM Wiki server (the Cloudflare Worker of the upstream
// plugin). It talks to the same /api/v1 JSON API: profiles and tokens,
// page reads, search, commits with conflict handling, history, import of
// a local wiki, a pull mirror, tarball export, and raw file storage.
package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Version mirrors the upstream plugin version this port tracks.
const Version = "4.0.1"

const userAgent = "llm-wiki-remote-go/" + Version

// Exit codes (wiki_remote.py).
const (
	ExitOK       = 0
	ExitFail     = 1
	ExitUsage    = 2
	ExitConflict = 3
)

// Environment variables.
const (
	URLEnv    = "LLM_WIKI_URL"
	TokenEnv  = "LLM_WIKI_TOKEN"
	ConfigEnv = "LLM_WIKI_CONFIG"
)

// Server limits (see the v4 commit rules).
const (
	MaxPageBytes   = 1_500_000
	MaxCommitOps   = 200
	MaxCommitBytes = 4_000_000
	MaxJSONBody    = 5 * 1024 * 1024
	MaxPathBytes   = 512
	ChangesLimit   = 200
)

var retryDelays = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second}

const maxRetryAfter = 30 * time.Second
const requestTimeout = 60 * time.Second

// UsageError is an argument or configuration problem (exit code 2).
type UsageError struct {
	Message string
}

func (e *UsageError) Error() string { return e.Message }

func usageError(format string, args ...any) error {
	return &UsageError{Message: fmt.Sprintf(format, args...)}
}

// APIError is an error response from the server
// ({error: {code, message, details}}); 409 maps to the conflict exit code.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details any
}

func (e *APIError) Error() string { return e.Message }

// ExitCode maps an error to the process exit code.
func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		if apiErr.Status == 409 {
			return ExitConflict
		}
		return ExitFail
	}
	var usageErr *UsageError
	if errors.As(err, &usageErr) {
		return ExitUsage
	}
	var conflictErr *ConflictError
	if errors.As(err, &conflictErr) {
		return ExitConflict
	}
	return ExitFail
}

// Note prints a message to stderr like wiki_remote.py's note().
func Note(w io.Writer, message string) {
	fmt.Fprintln(w, message)
}

// PrintJSON writes pretty JSON like print_json.
func PrintJSON(w io.Writer, data any) {
	encoded, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return
	}
	fmt.Fprintln(w, string(encoded))
}

func sha256Bytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SHA256File hashes a file in chunks.
func SHA256File(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func utcStamp() string {
	return time.Now().UTC().Format("20060102T150405Z")
}

// AtomicWriteBytes writes data to a temp file in the same folder, then
// renames it into place (atomic_write_bytes).
func AtomicWriteBytes(path string, data []byte, mode os.FileMode) error {
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(parent, ".tmp-llm-wiki-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if mode != 0 {
		if err := os.Chmod(tmpName, mode); err != nil {
			return err
		}
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	tmpName = ""
	return nil
}

// AtomicWriteJSON writes sorted, indented JSON atomically.
func AtomicWriteJSON(path string, data any, mode os.FileMode) error {
	encoded, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return AtomicWriteBytes(path, encoded, mode)
}

// LoadJSONFile reads a JSON file, returning nil when it does not exist.
func LoadJSONFile(path string, into any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("Cannot read %s: %v", path, err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("Cannot read %s: %v", path, err)
	}
	return nil
}

var (
	templateRe    = regexp.MustCompile(`^\.[a-z0-9-]+-template\.(md|json)$`)
	localCopyRe   = regexp.MustCompile(`\.local-\d{8}T\d{6}Z(-\d+)?$`)
	graphSourceRe = regexp.MustCompile(`^graph/(ontology\.ya?ml|.*\.md)$`)
	controlRe     = regexp.MustCompile("[\x00-\x1f\x7f]")
)

// PathProblem returns a reason when the server will refuse this relative
// path, or "" when the path is valid (path_problem).
func PathProblem(rel string) string {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return "invalid_path"
	}
	if controlRe.MatchString(rel) {
		return "invalid_path"
	}
	if len(rel) > MaxPathBytes {
		return "path_too_long"
	}
	parts := strings.Split(rel, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "invalid_path"
		}
	}
	for i, part := range parts {
		if strings.HasPrefix(part, ".") {
			if i == 0 && len(parts) == 1 && templateRe.MatchString(part) {
				continue
			}
			return "invalid_path"
		}
	}
	return ""
}

// CheckServerPath validates a server-sent path and returns its parts.
func CheckServerPath(rel string) ([]string, error) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || controlRe.MatchString(rel) {
		return nil, fmt.Errorf("The server sent an unsafe path: %q", rel)
	}
	parts := strings.Split(rel, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, fmt.Errorf("The server sent an unsafe path: %q", rel)
		}
	}
	return parts, nil
}

// SafeJoin joins a server path to a local folder, refusing paths that
// leave the folder or cross a symbolic link (safe_join).
func SafeJoin(root, rel string) (string, error) {
	parts, err := CheckServerPath(rel)
	if err != nil {
		return "", err
	}
	path := root
	for _, part := range parts {
		path = filepath.Join(path, part)
		if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("Refused %s: %s is a symbolic link.", rel, path)
		}
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	realParent, err := realPath(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	if realParent != realRoot && !strings.HasPrefix(realParent, realRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("Refused %s: the path leaves %s.", rel, root)
	}
	return path, nil
}

// realPath resolves symlinks like os.path.realpath: missing leaf
// components are fine, only an existing ancestor must resolve.
func realPath(path string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved, nil
	}
	parent := filepath.Dir(path)
	if parent == path {
		return filepath.Clean(path), nil
	}
	realParent, err := realPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(realParent, filepath.Base(path)), nil
}

// Profile is one saved server connection.
type Profile struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	Wiki  string `json:"wiki,omitempty"`
}

// Config is the remote.json file.
type Config struct {
	Default  *string             `json:"default"`
	Profiles map[string]*Profile `json:"profiles"`
}

// ConfigPath returns the config file location.
func ConfigPath() string {
	if override := os.Getenv(ConfigEnv); override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return abs
		}
		return override
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".config", "llm-wiki", "remote.json")
	}
	return filepath.Join(home, ".config", "llm-wiki", "remote.json")
}

// StateDir returns the state directory next to the config file.
func StateDir() string {
	return filepath.Join(filepath.Dir(ConfigPath()), "state")
}

// LoadConfig reads the config, warning about loose permissions.
func LoadConfig(errOut io.Writer) *Config {
	cfg := &Config{Profiles: map[string]*Profile{}}
	path := ConfigPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	// POSIX permission bits are meaningless on Windows (regular files
	// report 0666), so the chmod hint only applies to Unix-like systems.
	if info, err := os.Stat(path); err == nil && runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		Note(errOut, fmt.Sprintf("Warning: %s has mode %o. Run: chmod 600 %s", path, info.Mode().Perm(), path))
	}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return &Config{Profiles: map[string]*Profile{}}
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]*Profile{}
	}
	return cfg
}

// SaveConfig writes the config with mode 0600.
func SaveConfig(cfg *Config) (string, error) {
	path := ConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := AtomicWriteJSON(path, cfg, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// NormalizeURL validates a server URL and strips a trailing /mcp.
func NormalizeURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" {
		return "", usageError("The URL must start with https:// or http://: %s", raw)
	}
	if strings.HasSuffix(trimmed, "/mcp") {
		trimmed = trimmed[:len(trimmed)-len("/mcp")]
	}
	return trimmed, nil
}

// Connection is a resolved server connection.
type Connection struct {
	URL     string
	Token   string
	Wiki    string
	Profile string
}

// ResolveConnection resolves the URL, token, and wiki for a command from
// the profile, the environment, and the command-line overrides
// (resolve_connection).
func ResolveConnection(profileArg, wikiArg, urlOverride string, needToken bool, errOut io.Writer) (*Connection, error) {
	cfg := LoadConfig(errOut)
	name := profileArg
	if name == "" && cfg.Default != nil {
		name = *cfg.Default
	}
	var profile *Profile
	if name != "" {
		profile = cfg.Profiles[name]
	}
	if profileArg != "" && profile == nil {
		return nil, usageError("Profile '%s' does not exist. Run the login command first.", profileArg)
	}
	if profile == nil {
		profile = &Profile{}
	}
	serverURL := profile.URL
	token := profile.Token
	if profileArg == "" {
		if env := os.Getenv(URLEnv); env != "" {
			serverURL = env
		}
		if env := os.Getenv(TokenEnv); env != "" {
			token = env
		}
	}
	if urlOverride != "" {
		serverURL = urlOverride
	}
	wiki := wikiArg
	if wiki == "" {
		wiki = profile.Wiki
	}
	if serverURL == "" {
		return nil, usageError("No server URL is set. Run the login command, or set %s and %s.", URLEnv, TokenEnv)
	}
	if needToken && token == "" {
		return nil, usageError("No token is set. Run the login command, or set %s.", TokenEnv)
	}
	normalized, err := NormalizeURL(serverURL)
	if err != nil {
		return nil, err
	}
	return &Connection{URL: normalized, Token: token, Wiki: wiki, Profile: name}, nil
}

// httpClient builds the shared HTTP client with the request timeout.
func httpClient() *http.Client {
	return &http.Client{Timeout: requestTimeout}
}

// Client talks to the hosted wiki JSON API.
type Client struct {
	Base  string
	Token string
	Wiki  string
	HTTP  *http.Client
}

// NewClient builds a client from a resolved connection.
func NewClient(conn *Connection) *Client {
	return &Client{
		Base:  strings.TrimRight(conn.URL, "/"),
		Token: conn.Token,
		Wiki:  conn.Wiki,
		HTTP:  httpClient(),
	}
}

func (c *Client) URLFor(path string, query url.Values) string {
	target := c.Base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	return target
}

func idempotentByDefault(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete:
		return true
	}
	return false
}

// Response is one decoded HTTP response.
type Response struct {
	Status  int
	Body    []byte
	Headers http.Header
}

// Open sends one request, retrying idempotent ones on 429/5xx and network
// errors (Client.open).
func (c *Client) Open(ctx context.Context, method, path string, query url.Values, body any, rawData []byte, headers map[string]string, idempotent *bool) (*Response, error) {
	idem := idempotentByDefault(method)
	if idempotent != nil {
		idem = *idempotent
	}
	hdrs := map[string]string{
		"User-Agent": userAgent,
		"Accept":     "application/json",
	}
	if c.Token != "" {
		hdrs["Authorization"] = "Bearer " + c.Token
	}
	if c.Wiki != "" {
		hdrs["X-LLM-Wiki"] = c.Wiki
	}
	data := rawData
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		data = encoded
		hdrs["Content-Type"] = "application/json"
	}
	for key, value := range headers {
		hdrs[key] = value
	}

	target := c.URLFor(path, query)
	attempt := 0
	for {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		for key, value := range hdrs {
			req.Header.Set(key, value)
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			if idem && attempt < len(retryDelays) {
				time.Sleep(retryDelays[attempt])
				attempt++
				continue
			}
			return nil, fmt.Errorf("Cannot reach %s: %v", c.Base, err)
		}
		raw, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode >= 400 {
			retryable := resp.StatusCode == 429 || resp.StatusCode >= 500
			if idem && retryable && attempt < len(retryDelays) {
				delay := retryDelay(resp.Header.Get("Retry-After"))
				if delay == 0 {
					delay = retryDelays[attempt]
				}
				time.Sleep(delay)
				attempt++
				continue
			}
			return nil, apiErrorFrom(resp.StatusCode, raw)
		}
		return &Response{Status: resp.StatusCode, Body: raw, Headers: resp.Header}, nil
	}
}

func retryAfter(value string) time.Duration {
	if value == "" {
		return 0
	}
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}
	delay := time.Duration(seconds * float64(time.Second))
	if delay < 0 {
		return 0
	}
	if delay > maxRetryAfter {
		return maxRetryAfter
	}
	return delay
}

func retryDelay(retryAfterHeader string) time.Duration {
	if delay := retryAfter(retryAfterHeader); delay > 0 {
		return delay
	}
	return 0
}

func apiErrorFrom(status int, body []byte) *APIError {
	code := "http_error"
	message := fmt.Sprintf("HTTP %d", status)
	var details any
	var payload map[string]any
	if len(body) > 0 && json.Unmarshal(body, &payload) == nil {
		if errObj, ok := payload["error"].(map[string]any); ok {
			if v, ok := errObj["code"].(string); ok && v != "" {
				code = v
			}
			if v, ok := errObj["message"].(string); ok && v != "" {
				message = v
			}
			if v, present := errObj["details"]; present {
				details = v
			}
		}
	}
	return &APIError{Status: status, Code: code, Message: message, Details: details}
}

// Call sends a JSON request and returns the decoded JSON response.
func (c *Client) Call(ctx context.Context, method, path string, query url.Values, body any, idempotent *bool) (any, error) {
	resp, err := c.Open(ctx, method, path, query, body, nil, nil, idempotent)
	if err != nil {
		return nil, err
	}
	if len(resp.Body) == 0 {
		return nil, nil
	}
	var decoded any
	if err := json.Unmarshal(resp.Body, &decoded); err != nil {
		return nil, fmt.Errorf("The server sent a response that is not JSON for %s %s.", method, path)
	}
	return decoded, nil
}

// Get sends a GET with query parameters.
func (c *Client) Get(ctx context.Context, path string, query url.Values) (any, error) {
	if query == nil {
		query = url.Values{}
	}
	return c.Call(ctx, http.MethodGet, path, query, nil, nil)
}

// Post sends a POST with a JSON body.
func (c *Client) Post(ctx context.Context, path string, body any, idempotent bool) (any, error) {
	return c.Call(ctx, http.MethodPost, path, nil, body, &idempotent)
}

// RawURLPath builds the raw file endpoint path, escaping each segment
// (urllib's quote(rel, safe="/")).
func RawURLPath(rel string) string {
	segments := strings.Split(rel, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return "/api/v1/raw/" + strings.Join(segments, "/")
}
