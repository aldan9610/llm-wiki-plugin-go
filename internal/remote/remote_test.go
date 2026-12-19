package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeServer is a minimal hosted-wiki API for tests.
type fakeServer struct {
	mu       sync.Mutex
	server   *httptest.Server
	failNext int // respond 500 this many times before normal behavior
	pages    map[string]string
	rawFiles map[string]string // path -> sha256
	commits  []map[string]any
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	f := &fakeServer{pages: map[string]string{}, rawFiles: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/whoami", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"wiki": "main", "label": "agent", "scopes": []string{"read", "write"}, "admin": false})
	})
	mux.HandleFunc("/api/v1/overview", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"server_version": "4.0.1", "seq": 7, "pages": 2, "sections": 4, "bytes": 100,
			"vectors_enabled": false, "vector_lag": 0, "raw_enabled": true,
			"decisions":         map[string]any{"enabled": false, "backend": "off", "model": nil},
			"open_review_flags": 0,
		})
	})
	mux.HandleFunc("/api/v1/manifest", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		pages := map[string]any{}
		for path, sha := range f.pages {
			pages[path] = sha
		}
		writeJSON(w, map[string]any{"pages": pages})
	})
	mux.HandleFunc("/api/v1/commit", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.failCounter(w, func() {
			var changed []map[string]any
			for _, opItem := range body["ops"].([]any) {
				op := opItem.(map[string]any)
				path := op["path"].(string)
				content := op["content"].(string)
				sha := sha256Bytes([]byte(content))
				expected := op["expected_sha256"]
				if expected != nil {
					if current, ok := f.pages[path]; ok && current != expected.(string) {
						writeJSONStatus(w, 409, map[string]any{"error": map[string]any{
							"code": "sha_mismatch", "message": "sha mismatch",
							"details": map[string]any{"reason": "sha_mismatch"},
						}})
						return
					}
				} else if _, exists := f.pages[path]; exists {
					writeJSONStatus(w, 409, map[string]any{"error": map[string]any{
						"code": "exists", "message": "page exists",
						"details": map[string]any{"reason": "exists"},
					}})
					return
				}
				f.pages[path] = sha
				changed = append(changed, map[string]any{"path": path, "rev": 1, "sha256": sha})
			}
			f.commits = append(f.commits, body)
			f.mu.Unlock()
			writeJSON(w, map[string]any{"commit_id": "c1", "seq": 5, "changed": changed})
			f.mu.Lock()
		})
		f.mu.Unlock()
	})
	mux.HandleFunc("/api/v1/search", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"mode": "lexical", "results": []map[string]any{{
			"rel_path": "concepts/a.md", "heading_path": []string{"A"}, "score": 0.5,
			"retrievers": []string{"bm25"}, "snippet": "line one\nline two",
		}}})
	})
	mux.HandleFunc("/api/v1/read", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"pages":   []map[string]any{{"path": "concepts/a.md", "rev": 2, "content": "The page body.\n"}},
			"missing": []string{},
		})
	})
	mux.HandleFunc("/api/v1/history", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, []map[string]any{{
			"seq": 5, "created_at": "2026-01-01T00:00:00Z", "author": "agent",
			"message": "import", "paths": []string{"a.md", "b.md"},
		}})
	})
	mux.HandleFunc("/api/v1/settings", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"decisions": map[string]any{"enabled": true}})
	})
	mux.HandleFunc("/api/v1/raw/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodPut:
			data := make([]byte, r.ContentLength)
			r.Body.Read(data)
			rel := strings.TrimPrefix(r.URL.Path, "/api/v1/raw/")
			sha := sha256Bytes(data)
			f.rawFiles[rel] = sha
			w.WriteHeader(201)
			writeJSON(w, map[string]any{"path": rel, "sha256": sha, "bytes": len(data)})
		case r.URL.Query().Has("prefix"):
			var entries []map[string]any
			for path, sha := range f.rawFiles {
				entries = append(entries, map[string]any{"path": path, "sha256": sha, "bytes": 10, "content_type": "application/pdf", "uploaded_at": "2026-01-01"})
			}
			if entries == nil {
				entries = []map[string]any{}
			}
			writeJSON(w, entries)
		default:
			rel := strings.TrimPrefix(r.URL.Path, "/api/v1/raw/")
			content := "raw:" + rel
			w.Header().Set("X-Content-SHA256", sha256Bytes([]byte(content)))
			w.Write([]byte(content))
		}
	})
	mux.HandleFunc("/api/v1/export", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		var b strings.Builder
		for path, sha := range map[string]string{"index.md": sha256Bytes([]byte("# Home\n"))} {
			rec, _ := json.Marshal(map[string]any{"path": path, "content": "# Home\n", "sha256": sha, "updated_at": "2026-01-02T03:04:05Z"})
			b.Write(rec)
			b.WriteByte('\n')
		}
		b.WriteString(`{"done": true, "seq": 9}` + "\n")
		fmt.Fprint(w, b.String())
	})
	mux.HandleFunc("/api/v1/changes", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"changes": []map[string]any{{"path": "concepts/a.md", "content": "New body.\n", "sha256": sha256Bytes([]byte("New body.\n"))}}, "next_since": 3, "more": false, "seq": 3})
	})
	mux.HandleFunc("/api/v1/page", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"path": r.URL.Query().Get("path"), "content": "New body.\n", "sha256": sha256Bytes([]byte("New body.\n"))})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeServer) failCounter(w http.ResponseWriter, ok func()) {
	if f.failNext > 0 {
		f.failNext--
		w.WriteHeader(500)
		return
	}
	ok()
}

func writeJSON(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func writeJSONStatus(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func tempConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "remote.json")
	t.Setenv(ConfigEnv, path)
	return path
}

func TestClientRetriesIdempotent(t *testing.T) {
	f := newFakeServer(t)
	f.mu.Lock()
	f.failNext = 2
	f.mu.Unlock()
	client := NewClient(&Connection{URL: f.server.URL, Token: "tok"})
	result, err := client.Get(context.Background(), "/api/v1/whoami", nil)
	if err != nil {
		t.Fatalf("retrying GET failed: %v", err)
	}
	if getStr(getMap(result), "label") != "agent" {
		t.Errorf("whoami = %v", result)
	}
}

func TestClientAPIError(t *testing.T) {
	f := newFakeServer(t)
	client := NewClient(&Connection{URL: f.server.URL, Token: "tok"})
	// A create for an existing page conflicts.
	f.mu.Lock()
	f.pages["a.md"] = "oldsha"
	f.mu.Unlock()
	_, err := client.Post(context.Background(), "/api/v1/commit", map[string]any{
		"ops": []any{map[string]any{"op": "upsert", "path": "a.md", "content": "new", "expected_sha256": nil}},
	}, false)
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("expected APIError, got %v", err)
	}
	if apiErr.Status != 409 || apiErr.Code != "exists" {
		t.Errorf("api error = %+v", apiErr)
	}
	if ExitCode(err) != ExitConflict {
		t.Errorf("exit code = %d", ExitCode(err))
	}
}

func TestLoginAndStatus(t *testing.T) {
	f := newFakeServer(t)
	configPath := tempConfig(t)
	var out, errOut bytes.Buffer
	err := LoginCommand(context.Background(), LoginOptions{
		Global:   GlobalOptions{},
		LoginURL: f.server.URL,
		Token:    "tok",
	}, strings.NewReader(""), &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Signed in to") || !strings.Contains(out.String(), "as 'agent'") {
		t.Errorf("login output:\n%s", out.String())
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("config not written: %v", err)
	}
	raw, _ := os.ReadFile(configPath)
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Default == nil || *cfg.Default != "default" {
		t.Errorf("default profile = %v", cfg.Default)
	}
	if cfg.Profiles["default"].URL != f.server.URL {
		t.Errorf("profile url = %v", cfg.Profiles["default"])
	}

	out.Reset()
	if err := StatusCommand(context.Background(), GlobalOptions{}, false, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Server:   ", "Identity: agent (scopes: read, write)", "Vectors:  off", "Raw:      on"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status missing %q:\n%s", want, out.String())
		}
	}
}

// setEnvConnection points the client at a test server.
func setEnvConnection(t *testing.T, url string) {
	t.Helper()
	t.Setenv(URLEnv, url)
	t.Setenv(TokenEnv, "tok")
}

func TestSearchReadHistory(t *testing.T) {
	f := newFakeServer(t)
	setEnvConnection(t, f.server.URL)
	tempConfig(t)
	var out, errOut bytes.Buffer

	err := SearchRemoteCommand(context.Background(), SearchOptions{Global: GlobalOptions{}, Query: "body"}, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "1. concepts/a.md # A  (0.5000, bm25)") {
		t.Errorf("search output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "   line one line two") {
		t.Errorf("search snippet:\n%s", out.String())
	}

	out.Reset()
	err = ReadCommand(context.Background(), ReadOptions{Global: GlobalOptions{}, Paths: []string{"concepts/a.md"}}, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "The page body.") {
		t.Errorf("read output:\n%s", out.String())
	}

	out.Reset()
	err = HistoryCommand(context.Background(), HistoryOptions{Global: GlobalOptions{}}, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "5\t2026-01-01T00:00:00Z\tagent\timport\t[a.md, b.md]") {
		t.Errorf("history output:\n%s", out.String())
	}
}

func TestCommitCommand(t *testing.T) {
	f := newFakeServer(t)
	setEnvConnection(t, f.server.URL)
	tempConfig(t)
	opsFile := filepath.Join(t.TempDir(), "ops.json")
	os.WriteFile(opsFile, []byte(`[{"op": "upsert", "path": "concepts/new.md", "content": "# New\n"}]`), 0o644)
	var out, errOut bytes.Buffer
	err := CommitCommand(context.Background(), CommitOptions{
		Global:  GlobalOptions{},
		Ops:     opsFile,
		Message: "add new page",
	}, strings.NewReader(""), &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Commit c1 at seq 5.") {
		t.Errorf("commit output:\n%s", out.String())
	}
	f.mu.Lock()
	f.mu.Unlock()
}

func TestSettingsPatch(t *testing.T) {
	f := newFakeServer(t)
	setEnvConnection(t, f.server.URL)
	tempConfig(t)
	var out, errOut bytes.Buffer
	err := SettingsCommand(context.Background(), GlobalOptions{}, []string{"decisions.enabled=false", "note=plain text"}, false, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "decisions") {
		t.Errorf("settings output:\n%s", out.String())
	}
}

func TestMCPConfig(t *testing.T) {
	f := newFakeServer(t)
	setEnvConnection(t, f.server.URL)
	tempConfig(t)
	var out, errOut bytes.Buffer
	err := MCPConfigCommand(context.Background(), MCPConfigOptions{Global: GlobalOptions{}, Client: "cursor", Name: "llm-wiki"}, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, f.server.URL+"/mcp") {
		t.Errorf("mcp url missing:\n%s", text)
	}
	if !strings.Contains(text, "${env:LLM_WIKI_TOKEN}") {
		t.Errorf("token placeholder missing:\n%s", text)
	}
}

func TestPathProblemAndSafeJoin(t *testing.T) {
	if got := PathProblem("concepts/a.md"); got != "" {
		t.Errorf("valid path rejected: %s", got)
	}
	if got := PathProblem("../escape.md"); got != "invalid_path" {
		t.Errorf("escape accepted: %s", got)
	}
	if got := PathProblem("a/../b.md"); got != "invalid_path" {
		t.Errorf("dot segment accepted: %s", got)
	}
	if got := PathProblem(".page-template.md"); got != "" {
		// A top-level hidden file following the template naming scheme is
		// accepted by the server.
		t.Errorf("template dotfile rejected: %s", got)
	}
	if got := PathProblem(".hidden.md"); got != "invalid_path" {
		t.Errorf("non-template dotfile accepted: %s", got)
	}
	if got := PathProblem(".experience-template.json"); got != "" {
		t.Errorf("top-level template rejected: %s", got)
	}
	root := t.TempDir()
	if _, err := SafeJoin(root, "sub/file.md"); err != nil {
		t.Errorf("safe join failed: %v", err)
	}
	if _, err := SafeJoin(root, "../outside.md"); err == nil {
		t.Errorf("escape accepted")
	}
}
