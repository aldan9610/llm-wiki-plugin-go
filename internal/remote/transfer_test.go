package remote

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeLocalWiki(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"SCHEMA.md":           "# Schema\n",
		"index.md":            "# Index\n",
		"graph/ontology.yaml": "node_types: {}\n",
		"graph/nodes.jsonl":   "generated\n",
		"concepts/a.md":       "---\ntype: concept\ntitle: A\n---\n\nAlpha.\n",
		"sources/b.md":        "---\ntype: source\ntitle: B\nraw: x.pdf\n---\n\nBeta.\n",
		"raw/papers/adam.pdf": "%PDF-1.4 fake",
	}
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestImportCommand(t *testing.T) {
	f := newFakeServer(t)
	setEnvConnection(t, f.server.URL)
	tempConfig(t)
	wiki := writeLocalWiki(t)

	var out, errOut bytes.Buffer
	err := ImportCommand(context.Background(), ImportOptions{
		Global:     GlobalOptions{},
		WikiDir:    wiki,
		DryRun:     true,
		BatchFiles: 25,
		BatchBytes: 400000,
	}, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	var report map[string]any
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("dry-run report not JSON: %v\n%s", err, out.String())
	}
	if report["dry_run"] != true {
		t.Errorf("dry_run flag missing")
	}

	// The real import uploads both pages and the raw file, then verifies.
	out.Reset()
	err = ImportCommand(context.Background(), ImportOptions{
		Global:     GlobalOptions{},
		WikiDir:    wiki,
		BatchFiles: 25,
		BatchBytes: 400000,
	}, &out, &errOut)
	if err != nil {
		t.Fatalf("import failed: %v\n%s", err, out.String())
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report["ok"] != true {
		t.Errorf("import not ok: %s", out.String())
	}
	pages := report["pages"].(map[string]any)
	// The server hosts the whole wiki: SCHEMA.md, index.md, both pages,
	// and graph/ontology.yaml (graph/nodes.jsonl is generated and
	// skipped, raw/ is uploaded separately).
	if pages["uploaded"].(float64) != 5 {
		t.Errorf("uploaded pages = %v", pages["uploaded"])
	}
	raw := report["raw"].(map[string]any)
	if raw["uploaded"].(float64) != 1 {
		t.Errorf("uploaded raw = %v", raw["uploaded"])
	}

	f.mu.Lock()
	serverPages := len(f.pages)
	serverRaw := len(f.rawFiles)
	f.mu.Unlock()
	if serverPages != 5 || serverRaw != 1 {
		t.Errorf("server state: %d pages, %d raw", serverPages, serverRaw)
	}

	// A second import is a no-op: everything is already identical.
	out.Reset()
	if err := ImportCommand(context.Background(), ImportOptions{
		Global:     GlobalOptions{},
		WikiDir:    wiki,
		BatchFiles: 25,
		BatchBytes: 400000,
	}, &out, &errOut); err != nil {
		t.Fatalf("second import failed: %v", err)
	}
	json.Unmarshal(out.Bytes(), &report)
	pages = report["pages"].(map[string]any)
	if pages["to_upload"].(float64) != 0 {
		t.Errorf("second import uploads again: %s", out.String())
	}
}

func TestImportDivergentConflict(t *testing.T) {
	f := newFakeServer(t)
	setEnvConnection(t, f.server.URL)
	tempConfig(t)
	wiki := writeLocalWiki(t)

	// The server already holds a different version of a.md, and the
	// import state does not know about it.
	f.mu.Lock()
	content, _ := os.ReadFile(filepath.Join(wiki, "concepts/a.md"))
	f.pages["concepts/a.md"] = sha256Bytes([]byte("different content\n"))
	f.mu.Unlock()
	_ = content

	var out, errOut bytes.Buffer
	err := ImportCommand(context.Background(), ImportOptions{
		Global:     GlobalOptions{},
		WikiDir:    wiki,
		BatchFiles: 25,
		BatchBytes: 400000,
	}, &out, &errOut)
	if ExitCode(err) != ExitConflict {
		t.Fatalf("expected conflict exit, got %v (%v)", ExitCode(err), err)
	}
	if !strings.Contains(errOut.String(), "Stopped: 1 remote pages differ") {
		t.Errorf("stderr:\n%s", errOut.String())
	}
}

func TestPullCommand(t *testing.T) {
	f := newFakeServer(t)
	setEnvConnection(t, f.server.URL)
	tempConfig(t)
	mirror := t.TempDir()

	var out, errOut bytes.Buffer
	err := PullCommand(context.Background(), GlobalOptions{}, mirror, false, "", false, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "Pulled seq 0 -> 3: 1 written, 0 deleted.") {
		t.Errorf("pull output:\n%s", text)
	}
	pulled, err := os.ReadFile(filepath.Join(mirror, "concepts/a.md"))
	if err != nil || string(pulled) != "New body.\n" {
		t.Errorf("mirror content = %q (%v)", pulled, err)
	}
	if _, err := os.Stat(filepath.Join(mirror, ".llm-wiki-remote.json")); err != nil {
		t.Errorf("pull state missing: %v", err)
	}

	// A locally modified mirror file is kept as .local-<stamp> on the
	// next pull.
	if err := os.WriteFile(filepath.Join(mirror, "concepts/a.md"), []byte("Local edit.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := PullCommand(context.Background(), GlobalOptions{}, mirror, false, "", false, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Local change kept: concepts/a.md -> ") {
		t.Errorf("local copy missing:\n%s", out.String())
	}
	matches, _ := filepath.Glob(filepath.Join(mirror, "concepts", "a.md.local-*"))
	if len(matches) == 0 {
		t.Errorf("no .local- copy created")
	}
}

func TestExportCommand(t *testing.T) {
	f := newFakeServer(t)
	setEnvConnection(t, f.server.URL)
	tempConfig(t)
	outPath := filepath.Join(t.TempDir(), "wiki.tar.gz")

	var out, errOut bytes.Buffer
	if err := ExportCommand(context.Background(), GlobalOptions{}, outPath, false, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Exported 1 pages at seq 9") {
		t.Errorf("export output:\n%s", out.String())
	}
	file, err := os.Open(outPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	reader := tar.NewReader(gz)
	names := map[string]string{}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(reader)
		names[header.Name] = string(data)
	}
	if names["index.md"] != "# Home\n" {
		t.Errorf("index.md content = %q", names["index.md"])
	}
	manifest := names[ExportManifestName]
	if !strings.Contains(manifest, `"seq": 9`) || !strings.Contains(manifest, "index.md") {
		t.Errorf("manifest = %s", manifest)
	}
}

func TestRawCommand(t *testing.T) {
	f := newFakeServer(t)
	setEnvConnection(t, f.server.URL)
	tempConfig(t)

	src := filepath.Join(t.TempDir(), "adam.pdf")
	if err := os.WriteFile(src, []byte("%PDF-1.4 fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if err := RawCommand(context.Background(), GlobalOptions{}, "put", src, "papers/adam.pdf", "", "", "", "", false, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Uploaded raw/") {
		t.Errorf("put output:\n%s", out.String())
	}

	out.Reset()
	if err := RawCommand(context.Background(), GlobalOptions{}, "get", "", "", "", "papers/adam.pdf", "", "", false, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "raw:papers/adam.pdf") {
		t.Errorf("get output:\n%q", out.String())
	}

	out.Reset()
	if err := RawCommand(context.Background(), GlobalOptions{}, "ls", "", "", "", "", "", "", false, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "papers/adam.pdf\t10\tapplication/pdf\t2026-01-01") {
		t.Errorf("ls output:\n%s", out.String())
	}
}

func TestMakeBatches(t *testing.T) {
	big := &LocalPage{Path: "big.md", SHA: "x", Size: MaxCommitBytes, Text: strings.Repeat("a", MaxCommitBytes)}
	items := []importItem{{big, UpsertOp(big, "", false)}}
	batches, tooLarge := MakeBatches(items, 25, 400000, "wiki")
	if len(batches) != 0 || len(tooLarge) != 1 {
		t.Errorf("oversized page not filtered: %d batches, %d too large", len(batches), len(tooLarge))
	}

	small := &LocalPage{Path: "a.md", SHA: "x", Size: 10, Text: "0123456789"}
	many := make([]importItem, 0, 60)
	for i := 0; i < 60; i++ {
		many = append(many, importItem{small, UpsertOp(small, "", false)})
	}
	batches, tooLarge = MakeBatches(many, 25, 400000, "wiki")
	if len(tooLarge) != 0 {
		t.Errorf("small pages flagged too large")
	}
	total := 0
	for _, batch := range batches {
		if len(batch) > 25 {
			t.Errorf("batch exceeds max files: %d", len(batch))
		}
		total += len(batch)
	}
	if total != 60 {
		t.Errorf("batched pages = %d", total)
	}
}
