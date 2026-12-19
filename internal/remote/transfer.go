package remote

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ConflictError signals exit code 3 for domain-level conflicts.
type ConflictError struct {
	Message string
}

func (e *ConflictError) Error() string { return e.Message }

// LocalPage is one local wiki file prepared for upload.
type LocalPage struct {
	Path string
	SHA  string
	Size int
	Text string
}

// SkipRecord documents a file the import refused or ignored.
type SkipRecord struct {
	Path   string `json:"path"`
	Reason string `json:"reason,omitempty"`
	Bytes  int    `json:"bytes,omitempty"`
}

// ScanPages walks a local wiki with the server exclusion rules. It never
// writes (scan_pages).
func ScanPages(wikiDir string, excludeDirs map[string]bool) ([]*LocalPage, []SkipRecord) {
	pages := []*LocalPage{}
	skipped := []SkipRecord{}
	filepath.WalkDir(wikiDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		relRoot, rerr := filepath.Rel(wikiDir, path)
		if rerr != nil {
			return nil
		}
		relRoot = filepath.ToSlash(relRoot)
		top := relRoot == "."
		if d.IsDir() {
			if path == wikiDir {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if top && name == "raw" {
				return filepath.SkipDir
			}
			if excludeDirs[path] {
				return filepath.SkipDir
			}
			if info, lerr := os.Lstat(path); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
				skipped = append(skipped, SkipRecord{Path: name, Reason: "symlink"})
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		rel := name
		if !top {
			rel = relRoot
		}
		if strings.HasPrefix(name, ".") && !(top && templateRe.MatchString(name)) {
			return nil
		}
		if localCopyRe.MatchString(name) {
			return nil
		}
		if strings.HasPrefix(rel, "graph/") && !graphSourceRe.MatchString(rel) {
			skipped = append(skipped, SkipRecord{Path: rel, Reason: "generated"})
			return nil
		}
		if info, lerr := os.Lstat(path); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			skipped = append(skipped, SkipRecord{Path: rel, Reason: "symlink"})
			return nil
		}
		if reason := PathProblem(rel); reason != "" {
			skipped = append(skipped, SkipRecord{Path: rel, Reason: reason})
			return nil
		}
		info, serr := d.Info()
		if serr != nil {
			return nil
		}
		size := int(info.Size())
		if size > MaxPageBytes {
			skipped = append(skipped, SkipRecord{Path: rel, Reason: "too_large", Bytes: size})
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		if !utf8Valid(data) {
			skipped = append(skipped, SkipRecord{Path: rel, Reason: "not_utf8"})
			return nil
		}
		if strings.ContainsRune(string(data), 0) {
			skipped = append(skipped, SkipRecord{Path: rel, Reason: "not_text"})
			return nil
		}
		pages = append(pages, &LocalPage{Path: rel, SHA: sha256Bytes(data), Size: size, Text: string(data)})
		return nil
	})
	sort.Slice(pages, func(i, j int) bool { return pages[i].Path < pages[j].Path })
	return pages, skipped
}

func utf8Valid(data []byte) bool {
	for _, b := range data {
		if b > 0x7F {
			return utf8Check(data)
		}
	}
	return true
}

func utf8Check(data []byte) bool {
	for i := 0; i < len(data); {
		if data[i] < 0x80 {
			i++
			continue
		}
		size := utf8SequenceSize(data[i])
		if size == 0 || i+size > len(data) {
			return false
		}
		i += size
	}
	return true
}

func utf8SequenceSize(b byte) int {
	switch {
	case b&0xE0 == 0xC0:
		return 2
	case b&0xF0 == 0xE0:
		return 3
	case b&0xF8 == 0xF0:
		return 4
	default:
		return 0
	}
}

// RawFileRecord is one local raw file prepared for upload.
type RawFileRecord struct {
	Path   string `json:"path"`
	Abs    string `json:"-"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// ScanRaw walks a raw directory (scan_raw).
func ScanRaw(rawDir string) ([]RawFileRecord, []SkipRecord) {
	files := []RawFileRecord{}
	skipped := []SkipRecord{}
	filepath.WalkDir(rawDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && path != rawDir {
				if strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				if info, lerr := os.Lstat(path); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
					return filepath.SkipDir
				}
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			return nil
		}
		relRoot, rerr := filepath.Rel(rawDir, path)
		if rerr != nil {
			return nil
		}
		rel := name
		if relRoot != "." {
			rel = filepath.ToSlash(relRoot)
		}
		if info, lerr := os.Lstat(path); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			skipped = append(skipped, SkipRecord{Path: rel, Reason: "symlink"})
			return nil
		}
		if reason := PathProblem(rel); reason != "" {
			skipped = append(skipped, SkipRecord{Path: rel, Reason: reason})
			return nil
		}
		sha, err := SHA256File(path)
		if err != nil {
			return nil
		}
		info, serr := d.Info()
		if serr != nil {
			return nil
		}
		files = append(files, RawFileRecord{Path: rel, Abs: path, Bytes: int(info.Size()), SHA256: sha})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, skipped
}

// UpsertOp builds an upsert with a precondition (upsert_op): a nil
// expected hash means the page must not exist yet.
func UpsertOp(page *LocalPage, expectedSHA string, expectedSet bool) map[string]any {
	op := map[string]any{"op": "upsert", "path": page.Path, "content": page.Text}
	if expectedSet {
		op["expected_sha256"] = expectedSHA
	} else {
		op["expected_sha256"] = nil
	}
	return op
}

func jsonBytes(value any) int {
	encoded, err := json.Marshal(value)
	if err != nil {
		return 0
	}
	return len(encoded)
}

func importMessage(count int, name string) string {
	return fmt.Sprintf("import: %d pages from %s", count, name)
}

type importItem struct {
	page *LocalPage
	op   map[string]any
}

// MakeBatches splits upserts into commits. It returns the batches and the
// pages too large for a single request (make_batches). The server counts
// the message in its commit byte limit, so a batch's content is capped at
// maxBytes minus the message, and every JSON request body stays below
// MaxJSONBody.
func MakeBatches(items []importItem, maxFiles, maxBytes int, name string) ([][]importItem, []*LocalPage) {
	messageBytes := len(importMessage(maxFiles, name))
	contentLimit := maxBytes
	if maxCommit := MaxCommitBytes - messageBytes; contentLimit > maxCommit {
		contentLimit = maxCommit
	}
	envelope := jsonBytes(map[string]any{"message": importMessage(maxFiles, name), "ops": []any{}})
	var batches [][]importItem
	var tooLarge []*LocalPage
	var current []importItem
	size := 0
	body := envelope
	for _, item := range items {
		opBody := jsonBytes(item.op) + 2 // 2 bytes for the ", " separator
		if envelope+opBody > MaxJSONBody || item.page.Size > MaxCommitBytes-messageBytes {
			tooLarge = append(tooLarge, item.page)
			continue
		}
		if len(current) > 0 && (len(current) >= maxFiles || size+item.page.Size > contentLimit || body+opBody > MaxJSONBody) {
			batches = append(batches, current)
			current = nil
			size = 0
			body = envelope
		}
		current = append(current, item)
		size += item.page.Size
		body += opBody
	}
	if len(current) > 0 {
		batches = append(batches, current)
	}
	return batches, tooLarge
}

func importStatePath(serverURL, wiki, wikiDir string) string {
	key := sha256Bytes([]byte(serverURL + "\n" + wiki + "\n" + wikiDir))[:16]
	return filepath.Join(StateDir(), "import-"+key+".json")
}

func remoteRawIndex(ctx context.Context, client *Client) (map[string]string, error) {
	query := url.Values{}
	query.Set("prefix", "")
	entries, err := client.Get(ctx, "/api/v1/raw", query)
	if err != nil {
		var apiErr *APIError
		if asAPIErr(err, &apiErr) && apiErr.Status == 503 {
			return nil, nil
		}
		return nil, err
	}
	index := map[string]string{}
	for _, item := range getList(entries) {
		m := getMap(item)
		index[getStr(m, "path")] = getStr(m, "sha256")
	}
	return index, nil
}

func asAPIErr(err error, target **APIError) bool {
	apiErr, ok := err.(*APIError)
	if ok {
		*target = apiErr
	}
	return ok
}

// PutRaw uploads one raw file (put_raw).
func PutRaw(ctx context.Context, client *Client, rel string, data []byte, sha, contentType string) (int, map[string]any, error) {
	if contentType == "" {
		if guessed := mime.TypeByExtension(filepath.Ext(rel)); guessed != "" {
			contentType = guessed
		}
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	idem := true
	resp, err := client.Open(ctx, http.MethodPut, RawURLPath(rel), nil, nil, data,
		map[string]string{"Content-Type": contentType, "X-Content-SHA256": sha}, &idem)
	if err != nil {
		return 0, nil, err
	}
	entry := map[string]any{}
	if len(resp.Body) > 0 {
		json.Unmarshal(resp.Body, &entry)
	}
	return resp.Status, entry, nil
}

// ImportOptions carries the import flags.
type ImportOptions struct {
	Global     GlobalOptions
	WikiDir    string
	Raw        string
	NoRaw      bool
	DryRun     bool
	BatchFiles int
	BatchBytes int
	Overwrite  bool
	JSON       bool // accepted for compatibility; the report is JSON either way
}

// ImportCommand copies a local wiki to the server. It never changes the
// local wiki (cmd_import).
func ImportCommand(ctx context.Context, opts ImportOptions, out, errOut io.Writer) error {
	wikiDir, err := filepath.Abs(opts.WikiDir)
	if err != nil {
		return err
	}
	if info, err := os.Stat(wikiDir); err != nil || !info.IsDir() {
		return usageError("%s is not a folder.", wikiDir)
	}
	if opts.BatchFiles < 1 || opts.BatchFiles > MaxCommitOps {
		return usageError("--batch-files must be from 1 to %d.", MaxCommitOps)
	}
	if opts.BatchBytes < 1 || opts.BatchBytes > MaxCommitBytes {
		return usageError("--batch-bytes must be from 1 to %d.", MaxCommitBytes)
	}
	var rawDir string
	if opts.Raw != "" && opts.NoRaw {
		return usageError("Use --raw or --no-raw, not both.")
	}
	if opts.Raw != "" {
		rawDir, err = filepath.Abs(opts.Raw)
		if err != nil {
			return err
		}
		if info, serr := os.Stat(rawDir); serr != nil || !info.IsDir() {
			return usageError("%s is not a folder.", rawDir)
		}
	} else if !opts.NoRaw {
		candidate := filepath.Join(wikiDir, "raw")
		if info, serr := os.Stat(candidate); serr == nil && info.IsDir() {
			rawDir = candidate
		}
	}

	client, err := opts.Global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	who, err := client.Get(ctx, "/api/v1/whoami", nil)
	if err != nil {
		return err
	}
	wiki := getStr(getMap(who), "wiki")
	if wiki == "" {
		wiki = client.Wiki
	}
	if wiki == "" {
		wiki = "main"
	}
	statePath := importStatePath(client.Base, wiki, wikiDir)
	state := map[string]any{}
	if err := LoadJSONFile(statePath, &state); err != nil {
		return err
	}
	if state["pages"] == nil {
		state["pages"] = map[string]any{}
	}
	if state["raw"] == nil {
		state["raw"] = map[string]any{}
	}
	state["url"] = client.Base
	state["wiki"] = wiki
	state["wiki_dir"] = wikiDir
	statePages := state["pages"].(map[string]any)
	stateRaw := state["raw"].(map[string]any)

	excludeDirs := map[string]bool{}
	if rawDir != "" {
		excludeDirs[rawDir] = true
	}
	pages, skipped := ScanPages(wikiDir, excludeDirs)
	Note(errOut, fmt.Sprintf("Found %d pages in %s. Skipped %d files.", len(pages), wikiDir, len(skipped)))

	manifest, err := client.Get(ctx, "/api/v1/manifest", nil)
	if err != nil {
		return err
	}
	remote := map[string]string{}
	for path, sha := range getMap(manifest)["pages"].(map[string]any) {
		remote[path] = fmt.Sprint(sha)
	}
	var toSend []importItem
	var identical []string
	var divergent []map[string]any
	for _, page := range pages {
		remoteSHA, present := remote[page.Path]
		if present && remoteSHA == page.SHA {
			identical = append(identical, page.Path)
		} else if !present || statePages[page.Path] == remoteSHA {
			expected := remoteSHA
			toSend = append(toSend, importItem{page, UpsertOp(page, expected, present)})
		} else {
			divergent = append(divergent, map[string]any{"path": page.Path, "local_sha256": page.SHA, "remote_sha256": remoteSHA})
			if opts.Overwrite {
				toSend = append(toSend, importItem{page, UpsertOp(page, remoteSHA, true)})
			}
		}
	}
	name := filepath.Base(strings.TrimRight(wikiDir, string(os.PathSeparator)))
	if name == "" || name == "." {
		name = wikiDir
	}
	batches, tooLarge := MakeBatches(toSend, opts.BatchFiles, opts.BatchBytes, name)
	if len(tooLarge) > 0 {
		large := map[string]bool{}
		for _, page := range tooLarge {
			large[page.Path] = true
			skipped = append(skipped, SkipRecord{Path: page.Path, Reason: "too_large", Bytes: page.Size})
		}
		kept := pages[:0]
		for _, page := range pages {
			if !large[page.Path] {
				kept = append(kept, page)
			}
		}
		pages = kept
	}
	toUpload := 0
	for _, batch := range batches {
		toUpload += len(batch)
	}

	var rawFiles []RawFileRecord
	var rawSkipped []SkipRecord
	rawRemote := map[string]string{}
	var rawNew []RawFileRecord
	var rawIdentical []string
	var rawConflicts []map[string]any
	if rawDir != "" {
		rawFiles, rawSkipped = ScanRaw(rawDir)
		index, err := remoteRawIndex(ctx, client)
		if err != nil {
			return err
		}
		if index != nil {
			rawRemote = index
			for _, item := range rawFiles {
				if rsha, ok := rawRemote[item.Path]; ok {
					if rsha == item.SHA256 {
						rawIdentical = append(rawIdentical, item.Path)
					} else {
						rawConflicts = append(rawConflicts, map[string]any{"path": item.Path, "local_sha256": item.SHA256, "remote_sha256": rsha})
					}
				} else {
					rawNew = append(rawNew, item)
				}
			}
		} else {
			rawRemote = nil
			rawNew = rawFiles
		}
	}

	report := map[string]any{
		"wiki_dir": wikiDir,
		"server":   client.Base,
		"wiki":     wiki,
		"dry_run":  opts.DryRun,
		"pages": map[string]any{
			"local":         len(pages),
			"remote_before": len(remote),
			"identical":     len(identical),
			"to_upload":     toUpload,
			"uploaded":      0,
			"batches":       len(batches),
			"divergent":     divergent,
			"overwrite":     opts.Overwrite,
		},
		"skipped": skipped,
		"raw": map[string]any{
			"dir":       rawDir,
			"enabled":   rawRemote != nil,
			"local":     len(rawFiles),
			"identical": len(rawIdentical),
			"to_upload": len(rawNew),
			"uploaded":  0,
			"conflicts": rawConflicts,
			"errors":    []any{},
			"skipped":   rawSkipped,
		},
		"state_file": statePath,
	}

	if opts.DryRun {
		plan := map[string]any{
			"batches": batchPaths(batches),
		}
		if rawRemote != nil {
			var rawUploads []string
			for _, item := range rawNew {
				rawUploads = append(rawUploads, item.Path)
			}
			plan["raw_uploads"] = rawUploads
		} else {
			plan["raw_uploads"] = []string{}
		}
		if len(divergent) > 0 && !opts.Overwrite {
			plan["refused"] = "Remote pages differ. Use --overwrite to replace them."
		}
		report["plan"] = plan
		PrintJSON(out, report)
		return nil
	}

	if len(divergent) > 0 && !opts.Overwrite {
		report["ok"] = false
		report["refused"] = "Remote pages differ from local pages and an earlier import did not write them."
		PrintJSON(out, report)
		Note(errOut, fmt.Sprintf("Stopped: %d remote pages differ. Nothing was written.", len(divergent)))
		Note(errOut, "Use --overwrite to replace them, or pull them first.")
		return &ConflictError{Message: "remote pages differ"}
	}

	var uploadMismatches []map[string]any
	changedDuringImport := []map[string]any{}
	report["pages"].(map[string]any)["changed_during_import"] = changedDuringImport

	stop := func(index int, cause error) error {
		if err := AtomicWriteJSON(statePath, state, 0o600); err != nil {
			return err
		}
		report["ok"] = false
		report["interrupted"] = map[string]any{"batch": index, "error": cause.Error()}
		PrintJSON(out, report)
		Note(errOut, fmt.Sprintf("Batch %d of %d failed: %v", index, len(batches), cause))
		Note(errOut, "Run the same command again to continue.")
		return cause
	}

	for index, batch := range batches {
		pending := append([]importItem{}, batch...)
		for len(pending) > 0 {
			ops := make([]any, 0, len(pending))
			for _, item := range pending {
				ops = append(ops, item.op)
			}
			body := map[string]any{"message": importMessage(len(pending), name), "ops": ops}
			result, err := client.Post(ctx, "/api/v1/commit", body, true)
			if err != nil {
				apiErr, isAPI := err.(*APIError)
				reason := ""
				if isAPI {
					if details := getMap(apiErr.Details); details != nil {
						reason = getStr(details, "reason")
					}
				}
				if !isAPI || apiErr.Status != 409 || (reason != "exists" && reason != "sha_mismatch") {
					return stop(index+1, err)
				}
				// A commit is all or nothing: read the remote state again
				// and sort the pages.
				current, cerr := client.Get(ctx, "/api/v1/manifest", nil)
				if cerr != nil {
					return stop(index+1, cerr)
				}
				currentPages := map[string]string{}
				for path, sha := range getMap(current)["pages"].(map[string]any) {
					currentPages[path] = fmt.Sprint(sha)
				}
				var keep []importItem
				for _, item := range pending {
					rsha, present := currentPages[item.page.Path]
					if present && rsha == item.page.SHA {
						// An earlier request already wrote this page.
						statePages[item.page.Path] = item.page.SHA
						report["pages"].(map[string]any)["uploaded"] = report["pages"].(map[string]any)["uploaded"].(int) + 1
					} else {
						expectedSHA, expectedSet := item.op["expected_sha256"].(string)
						if (!present && !expectedSet) || (present && expectedSet && rsha == expectedSHA) {
							keep = append(keep, item)
						} else {
							changedDuringImport = append(changedDuringImport, map[string]any{
								"path": item.page.Path, "local_sha256": item.page.SHA, "remote_sha256": rsha,
							})
						}
					}
				}
				if len(keep) == len(pending) {
					return stop(index+1, err)
				}
				pending = keep
				if err := AtomicWriteJSON(statePath, state, 0o600); err != nil {
					return err
				}
				continue
			}
			local := map[string]string{}
			for _, item := range pending {
				local[item.page.Path] = item.page.SHA
			}
			for _, changed := range getList(getMap(result)["changed"]) {
				ch := getMap(changed)
				path := getStr(ch, "path")
				if localSHA, ok := local[path]; ok {
					statePages[path] = getStr(ch, "sha256")
					if getStr(ch, "sha256") != localSHA {
						uploadMismatches = append(uploadMismatches, map[string]any{
							"path": path, "local_sha256": localSHA, "remote_sha256": getStr(ch, "sha256"),
						})
					}
				}
			}
			if err := AtomicWriteJSON(statePath, state, 0o600); err != nil {
				return err
			}
			report["pages"].(map[string]any)["uploaded"] = report["pages"].(map[string]any)["uploaded"].(int) + len(pending)
			Note(errOut, fmt.Sprintf("Batch %d/%d: %d pages (seq %v).", index+1, len(batches), len(pending), getNum(getMap(result), "seq")))
			pending = nil
		}
	}

	rawReport := report["raw"].(map[string]any)
	if rawDir != "" && rawRemote != nil {
		rawErrors := rawReport["errors"].([]any)
		for _, item := range rawNew {
			data, rerr := os.ReadFile(item.Abs)
			if rerr != nil {
				rawErrors = append(rawErrors, map[string]any{"path": item.Path, "error": rerr.Error()})
				continue
			}
			sha := sha256Bytes(data)
			if _, _, err := PutRaw(ctx, client, item.Path, data, sha, ""); err != nil {
				apiErr, isAPI := err.(*APIError)
				if isAPI && apiErr.Status == 409 {
					rawConflicts = append(rawConflicts, map[string]any{"path": item.Path, "local_sha256": item.SHA256, "error": err.Error()})
				} else {
					rawErrors = append(rawErrors, map[string]any{"path": item.Path, "error": err.Error()})
				}
				continue
			}
			stateRaw[item.Path] = sha
			rawReport["uploaded"] = rawReport["uploaded"].(int) + 1
		}
		rawReport["errors"] = rawErrors
		rawReport["conflicts"] = rawConflicts
		if err := AtomicWriteJSON(statePath, state, 0o600); err != nil {
			return err
		}
		Note(errOut, fmt.Sprintf("Raw: uploaded %d files. %d were already on the server.", rawReport["uploaded"], len(rawIdentical)))
	}

	// Verification: every local page and raw file must match the server.
	final, err := client.Get(ctx, "/api/v1/manifest", nil)
	if err != nil {
		return err
	}
	finalPages := map[string]string{}
	for path, sha := range getMap(final)["pages"].(map[string]any) {
		finalPages[path] = fmt.Sprint(sha)
	}
	var mismatches []map[string]any
	for _, page := range pages {
		if finalPages[page.Path] != page.SHA {
			mismatches = append(mismatches, map[string]any{
				"kind": "page", "path": page.Path, "local_sha256": page.SHA, "remote_sha256": finalPages[page.Path],
			})
		}
	}
	rawChecked := 0
	if rawDir != "" {
		finalRaw, err := remoteRawIndex(ctx, client)
		if err != nil {
			return err
		}
		if finalRaw == nil && len(rawFiles) > 0 {
			rawReport["error"] = "The server has no raw storage. Use --no-raw to import pages only."
		}
		for _, item := range rawFiles {
			rawChecked++
			rsha := finalRaw[item.Path]
			if rsha != item.SHA256 {
				mismatches = append(mismatches, map[string]any{
					"kind": "raw", "path": item.Path, "local_sha256": item.SHA256, "remote_sha256": rsha,
				})
			}
		}
	}
	report["verification"] = map[string]any{
		"pages_checked":     len(pages),
		"raw_checked":       rawChecked,
		"upload_mismatches": uploadMismatches,
		"mismatches":        mismatches,
		"seq":               nil,
	}
	ok := len(mismatches) == 0 && len(uploadMismatches) == 0 && len(rawReport["errors"].([]any)) == 0 && len(changedDuringImport) == 0
	report["ok"] = ok
	PrintJSON(out, report)
	if len(changedDuringImport) > 0 {
		Note(errOut, fmt.Sprintf("Stopped: %d remote pages changed during the import. They were not replaced.", len(changedDuringImport)))
		Note(errOut, "Pull them first, or run the import again with --overwrite.")
		return &ConflictError{Message: "remote pages changed during import"}
	}
	if !ok {
		Note(errOut, fmt.Sprintf("Verification failed: %d files do not match the server.", len(mismatches)))
		return fmt.Errorf("verification failed")
	}
	Note(errOut, fmt.Sprintf("Verification passed: %d pages and %d raw files match.", len(pages), rawChecked))
	return nil
}

func batchPaths(batches [][]importItem) [][]string {
	out := make([][]string, 0, len(batches))
	for _, batch := range batches {
		paths := make([]string, 0, len(batch))
		for _, item := range batch {
			paths = append(paths, item.page.Path)
		}
		out = append(out, paths)
	}
	return out
}

// PullCommand copies server changes into a local mirror folder
// (cmd_pull).
func PullCommand(ctx context.Context, global GlobalOptions, dir string, useGit bool, message string, jsonOut bool, out, errOut io.Writer) error {
	target, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	client, err := global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	who, err := client.Get(ctx, "/api/v1/whoami", nil)
	if err != nil {
		return err
	}
	wiki := getStr(getMap(who), "wiki")
	if wiki == "" {
		wiki = client.Wiki
	}
	if wiki == "" {
		wiki = "main"
	}
	statePath, err := SafeJoin(target, ".llm-wiki-remote.json")
	if err != nil {
		return err
	}
	state := map[string]any{}
	if err := LoadJSONFile(statePath, &state); err != nil {
		return err
	}
	if len(state) == 0 {
		state = map[string]any{"url": client.Base, "wiki": wiki, "seq": 0, "files": map[string]any{}}
	} else if state["url"] != client.Base || state["wiki"] != wiki {
		return usageError("%s mirrors %v wiki '%v'. Use another folder.", target, state["url"], state["wiki"])
	}
	if state["files"] == nil {
		state["files"] = map[string]any{}
	}
	stateFiles := state["files"].(map[string]any)
	pending := map[string]bool{}
	for _, p := range getList(state["pending"]) {
		pending[fmt.Sprint(p)] = true
	}
	startSeq := toInt(state["seq"])
	since := startSeq
	stamp := utcStamp()
	var written, deleted []string
	var localCopies []map[string]any
	var warnings []string

	keepLocal := func(path, rel string) {
		n := 0
		for {
			copy := fmt.Sprintf("%s.local-%s", path, stamp)
			if n > 0 {
				copy = fmt.Sprintf("%s.local-%s-%d", path, stamp, n)
			}
			file, err := os.OpenFile(copy, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				if os.IsExist(err) {
					n++
					continue
				}
				return
			}
			file.Close()
			break
		}
		os.Rename(path, fmt.Sprintf("%s.local-%s", path, stamp))
		relCopy := strings.TrimPrefix(fmt.Sprintf("%s.local-%s", path, stamp), target+string(os.PathSeparator))
		localCopies = append(localCopies, map[string]any{"path": rel, "saved_as": filepath.ToSlash(relCopy)})
	}

	localFileSHA := func(path string) (string, bool) {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			sha, err := SHA256File(path)
			return sha, err == nil
		}
		return "", false
	}

	applyDelete := func(ch map[string]any) {
		rel := getStr(ch, "path")
		path, err := SafeJoin(target, rel)
		if err != nil {
			warnings = append(warnings, err.Error())
			return
		}
		if path == statePath {
			return
		}
		known, knownSet := "", false
		if v, ok := stateFiles[rel]; ok {
			known = fmt.Sprint(v)
			knownSet = true
		}
		localSHA, localExists := localFileSHA(path)
		if localExists {
			if !knownSet || localSHA != known {
				// A local file the mirror does not know about: keep a copy.
				keepLocal(path, rel)
			} else {
				os.Remove(path)
				pruneEmptyDirs(target, path)
			}
			deleted = append(deleted, rel)
		}
		delete(stateFiles, rel)
		delete(pending, rel)
	}

	blockedByLocal := func(rel, path string) string {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			if os.Remove(path) == nil {
				// An empty folder is gone; the write can proceed.
			} else {
				return fmt.Sprintf("Skipped %s: a local folder with this name holds other files.", rel)
			}
		}
		folder := filepath.Dir(path)
		for {
			if folder == target {
				break
			}
			if _, err := os.Lstat(folder); err == nil {
				if info, ierr := os.Stat(folder); ierr != nil || !info.IsDir() {
					where := filepath.ToSlash(strings.TrimPrefix(folder, target+string(os.PathSeparator)))
					return fmt.Sprintf("Skipped %s: the local file %s has the name of a folder in this path.", rel, where)
				}
			}
			parent := filepath.Dir(folder)
			if parent == folder {
				break
			}
			folder = parent
		}
		return ""
	}

	applyWrite := func(ch map[string]any) {
		rel := getStr(ch, "path")
		path, err := SafeJoin(target, rel)
		if err != nil {
			warnings = append(warnings, err.Error())
			return
		}
		if path == statePath {
			warnings = append(warnings, fmt.Sprintf("Skipped %s: the name is reserved for the pull state.", rel))
			return
		}
		known, knownSet := "", false
		if v, ok := stateFiles[rel]; ok {
			known = fmt.Sprint(v)
			knownSet = true
		}
		localSHA, localExists := localFileSHA(path)
		newSHA := getStr(ch, "sha256")
		if localExists && localSHA == newSHA && newSHA != "" {
			stateFiles[rel] = newSHA
			delete(pending, rel)
			return
		}
		if problem := blockedByLocal(rel, path); problem != "" {
			warnings = append(warnings, problem)
			pending[rel] = true
			return
		}
		content := getStr(ch, "content")
		if content == "" && ch["content"] == nil {
			query := url.Values{}
			query.Set("path", rel)
			page, err := client.Get(ctx, "/api/v1/page", query)
			if err != nil {
				warnings = append(warnings, err.Error())
				return
			}
			content = getStr(getMap(page), "content")
		}
		data := []byte(content)
		actual := sha256Bytes(data)
		if newSHA != "" && actual != newSHA {
			warnings = append(warnings, fmt.Sprintf("%s: content SHA-256 %s does not match %s.", rel, actual, newSHA))
		}
		if localExists && (!knownSet || localSHA != known) {
			keepLocal(path, rel)
		}
		if err := AtomicWriteBytes(path, data, 0); err != nil {
			warnings = append(warnings, err.Error())
			return
		}
		stateFiles[rel] = actual
		delete(pending, rel)
		written = append(written, rel)
	}

	saveState := func() {
		if len(pending) > 0 {
			var list []string
			for rel := range pending {
				list = append(list, rel)
			}
			sort.Strings(list)
			state["pending"] = list
		} else {
			delete(state, "pending")
		}
		if err := AtomicWriteJSON(statePath, state, 0); err != nil {
			Note(errOut, fmt.Sprintf("Warning: cannot save pull state: %v", err))
		}
	}

	// Retry writes that local content blocked on an earlier pull.
	pendingOrder := make([]string, 0, len(pending))
	for rel := range pending {
		pendingOrder = append(pendingOrder, rel)
	}
	sort.Strings(pendingOrder)
	for _, rel := range pendingOrder {
		query := url.Values{}
		query.Set("path", rel)
		page, err := client.Get(ctx, "/api/v1/page", query)
		if err != nil {
			apiErr, isAPI := err.(*APIError)
			if isAPI && apiErr.Status == 404 {
				delete(pending, rel)
				continue
			}
			return err
		}
		m := getMap(page)
		applyWrite(map[string]any{"path": rel, "sha256": getStr(m, "sha256"), "content": getStr(m, "content")})
	}
	saveState()

	for {
		query := url.Values{}
		query.Set("since", strconv.Itoa(since))
		query.Set("limit", strconv.Itoa(ChangesLimit))
		resp, err := client.Get(ctx, "/api/v1/changes", query)
		if err != nil {
			return err
		}
		changes := getList(getMap(resp)["changes"])
		// Deletions go first: a move from notes/a.md to notes needs the
		// folder gone.
		for _, item := range changes {
			ch := getMap(item)
			if getBool(ch, "deleted") {
				applyDelete(ch)
			}
		}
		for _, item := range changes {
			ch := getMap(item)
			if !getBool(ch, "deleted") {
				applyWrite(ch)
			}
		}
		nextSince := toInt(getMap(resp)["next_since"])
		if nextSince <= since {
			nextSince = since
		}
		more := getBool(getMap(resp), "more")
		if more && nextSince <= since {
			return fmt.Errorf("The server did not move the change cursor forward. Stopped to prevent a loop.")
		}
		if more {
			state["seq"] = nextSince
		} else {
			seqNow := toInt(getMap(resp)["seq"])
			if seqNow > nextSince {
				state["seq"] = seqNow
			} else {
				state["seq"] = nextSince
			}
		}
		saveState()
		if !more {
			break
		}
		since = nextSince
	}

	report := map[string]any{
		"dir":          target,
		"wiki":         wiki,
		"from_seq":     startSeq,
		"to_seq":       toInt(state["seq"]),
		"written":      written,
		"deleted":      deleted,
		"local_copies": localCopies,
		"pending":      pendingList(pending),
		"warnings":     warnings,
		"git":          nil,
	}
	if useGit && (len(written) > 0 || len(deleted) > 0) {
		if message == "" {
			message = fmt.Sprintf("pull: seq %d -> %v (%d written, %d deleted)", startSeq, state["seq"], len(written), len(deleted))
		}
		all := append(append([]string{}, written...), deleted...)
		sort.Strings(all)
		gitResult, err := GitCommit(target, all, message)
		if err != nil {
			return err
		}
		report["git"] = gitResult
		if reason, _ := gitResult["reason"].(string); reason == "not_a_git_repository" {
			Note(errOut, fmt.Sprintf("Warning: %s is not a git repository. No commit was made.", target))
		}
	}
	if jsonOut {
		PrintJSON(out, report)
	} else {
		fmt.Fprintf(out, "Pulled seq %d -> %v: %d written, %d deleted.\n", startSeq, state["seq"], len(written), len(deleted))
		for _, copy := range localCopies {
			fmt.Fprintf(out, "Local change kept: %v -> %v\n", copy["path"], copy["saved_as"])
		}
		for _, warning := range warnings {
			fmt.Fprintf(out, "Warning: %s\n", warning)
		}
		if gitResult, ok := report["git"].(map[string]any); ok && gitResult["committed"] == true {
			commit := fmt.Sprint(gitResult["commit"])
			if len(commit) > 12 {
				commit = commit[:12]
			}
			fmt.Fprintf(out, "Git commit %s.\n", commit)
		}
	}
	if len(warnings) > 0 {
		return fmt.Errorf("pull finished with warnings")
	}
	return nil
}

func pendingList(pending map[string]bool) []string {
	list := make([]string, 0, len(pending))
	for rel := range pending {
		list = append(list, rel)
	}
	sort.Strings(list)
	return list
}

func toInt(value any) int {
	switch v := value.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	default:
		return 0
	}
}

func pruneEmptyDirs(root, path string) {
	folder := filepath.Dir(path)
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return
	}
	for {
		abs, err := filepath.Abs(folder)
		if err != nil || abs == rootAbs || !strings.HasPrefix(abs, rootAbs) {
			return
		}
		if err := os.Remove(folder); err != nil {
			return
		}
		folder = filepath.Dir(folder)
	}
}

// GitCommit commits only the given paths inside a git work tree
// (git_commit). Other staged changes stay staged and out of the commit.
func GitCommit(dir string, paths []string, message string) (map[string]any, error) {
	probe := gitRun(dir, "rev-parse", "--is-inside-work-tree")
	if probe.err != nil || strings.TrimSpace(probe.stdout) != "true" {
		return map[string]any{"committed": false, "reason": "not_a_git_repository"}, nil
	}
	spec := strings.Join(paths, "\x00") + "\x00"
	added := gitRunInput(dir, spec, "add", "-A", "--pathspec-from-file=-", "--pathspec-file-nul")
	if added.err != nil {
		return nil, fmt.Errorf("git add failed: %s", strings.TrimSpace(added.stderr))
	}
	changed := false
	for i := 0; i < len(paths); i += 100 {
		end := i + 100
		if end > len(paths) {
			end = len(paths)
		}
		args := append([]string{"diff", "--cached", "--quiet", "--"}, paths[i:end]...)
		if result := gitRun(dir, args...); result.err != nil {
			changed = true
			break
		}
	}
	if !changed {
		return map[string]any{"committed": false, "reason": "no_changes"}, nil
	}
	done := gitRunInput(dir, spec, "commit", "-q", "--only", "-m", message, "--pathspec-from-file=-", "--pathspec-file-nul")
	if done.err != nil {
		return nil, fmt.Errorf("git commit failed: %s", firstNonEmpty(done.stderr, done.stdout))
	}
	head := gitRun(dir, "rev-parse", "HEAD")
	return map[string]any{"committed": true, "commit": strings.TrimSpace(head.stdout)}, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

type gitResult struct {
	stdout, stderr string
	err            error
}

func gitRun(dir string, args ...string) gitResult {
	return gitRunInput(dir, "", args...)
}

func gitRunInput(dir, stdin string, args ...string) gitResult {
	cmd := exec.Command("git", append([]string{"--literal-pathspecs", "-C", dir}, args...)...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return gitResult{stdout.String(), stderr.String(), err}
}

// ExportManifestName is the manifest entry inside an export tarball.
const ExportManifestName = ".llm-wiki-export.json"

// ExportCommand saves all pages in a .tar.gz file (cmd_export).
func ExportCommand(ctx context.Context, global GlobalOptions, outPath string, jsonOut bool, out, errOut io.Writer) error {
	client, err := global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	absOut, err := filepath.Abs(outPath)
	if err != nil {
		return err
	}
	tmp := absOut + ".part"
	doneSeq := -1
	pages := map[string]string{}
	var bad []string

	resp, err := client.Open(ctx, http.MethodGet, "/api/v1/export", nil, nil, nil,
		map[string]string{"Accept": "application/x-ndjson"}, nil)
	if err != nil {
		return err
	}
	file, err := os.Create(tmp)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(file)
	tarWriter := tar.NewWriter(gz)
	scanner := newLineScanner(bytes.NewReader(resp.Body))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		if done, ok := rec["done"].(bool); ok && done {
			doneSeq = toInt(rec["seq"])
			break
		}
		rel, _ := rec["path"].(string)
		if _, err := CheckServerPath(rel); err != nil {
			continue
		}
		content, _ := rec["content"].(string)
		data := []byte(content)
		sha := sha256Bytes(data)
		if expected, ok := rec["sha256"].(string); ok && expected != "" && expected != sha {
			bad = append(bad, rel)
		}
		pages[rel] = sha
		header := &tar.Header{Name: rel, Mode: 0o644, Size: int64(len(data)), ModTime: mtime(rec["updated_at"])}
		if err := tarWriter.WriteHeader(header); err != nil {
			tarWriter.Close()
			gz.Close()
			file.Close()
			os.Remove(tmp)
			return err
		}
		if _, err := tarWriter.Write(data); err != nil {
			tarWriter.Close()
			gz.Close()
			file.Close()
			os.Remove(tmp)
			return err
		}
	}
	if doneSeq < 0 {
		tarWriter.Close()
		gz.Close()
		file.Close()
		os.Remove(tmp)
		return fmt.Errorf("The export stream stopped before the end marker. Run the command again.")
	}
	manifest, _ := json.MarshalIndent(map[string]any{
		"server":      client.Base,
		"seq":         doneSeq,
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"pages":       pages,
	}, "", "  ")
	manifest = append(manifest, '\n')
	if err := tarWriter.WriteHeader(&tar.Header{Name: ExportManifestName, Mode: 0o644, Size: int64(len(manifest)), ModTime: time.Now()}); err != nil {
		return err
	}
	if _, err := tarWriter.Write(manifest); err != nil {
		return err
	}
	if err := tarWriter.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, absOut); err != nil {
		return err
	}
	report := map[string]any{"out": absOut, "pages": len(pages), "seq": doneSeq, "sha_mismatches": bad}
	if jsonOut {
		PrintJSON(out, report)
	} else {
		fmt.Fprintf(out, "Exported %d pages at seq %d to %s.\n", len(pages), doneSeq, absOut)
		for _, rel := range bad {
			fmt.Fprintf(out, "Warning: SHA-256 does not match for %s.\n", rel)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("export finished with SHA-256 mismatches")
	}
	return nil
}

func mtime(value any) time.Time {
	s, ok := value.(string)
	if !ok || s == "" {
		return time.Now()
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Now()
}

// RawCommand uploads, downloads, or lists raw files (cmd_raw).
func RawCommand(ctx context.Context, global GlobalOptions, action, file, asPath, contentType, path, output, prefix string, jsonOut bool, out, errOut io.Writer) error {
	client, err := global.makeClient(ctx, true, out, errOut)
	if err != nil {
		return err
	}
	switch action {
	case "put":
		src := file
		if strings.HasPrefix(src, "~") {
			home, _ := os.UserHomeDir()
			src = filepath.Join(home, strings.TrimPrefix(src, "~"))
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return usageError("%s is not a file.", file)
		}
		rel := asPath
		if rel == "" {
			rel = filepath.Base(src)
		}
		if reason := PathProblem(rel); reason != "" {
			return usageError("The raw path '%s' is not valid (%s).", rel, reason)
		}
		sha := sha256Bytes(data)
		status, entry, err := PutRaw(ctx, client, rel, data, sha, contentType)
		if err != nil {
			return err
		}
		if jsonOut {
			state := "exists"
			if status == 201 {
				state = "created"
			}
			PrintJSON(out, map[string]any{"status": state, "entry": entry})
			return nil
		}
		word := "Already present:"
		if status == 201 {
			word = "Uploaded"
		}
		fmt.Fprintf(out, "%s raw/%s (%d bytes, sha256 %s).\n", word, rel, len(data), sha)
		return nil
	case "get":
		idem := true
		resp, err := client.Open(ctx, http.MethodGet, RawURLPath(path), nil, nil, nil, map[string]string{"Accept": "*/*"}, &idem)
		if err != nil {
			return err
		}
		expected := resp.Headers.Get("X-Content-SHA256")
		if expected != "" && sha256Bytes(resp.Body) != expected {
			return fmt.Errorf("The SHA-256 of raw/%s does not match the server value.", path)
		}
		if output != "" && output != "-" {
			abs, err := filepath.Abs(output)
			if err != nil {
				return err
			}
			if err := AtomicWriteBytes(abs, resp.Body, 0); err != nil {
				return err
			}
			Note(errOut, fmt.Sprintf("Wrote %d bytes to %s.", len(resp.Body), output))
			return nil
		}
		out.Write(resp.Body)
		return nil
	default: // ls
		query := url.Values{}
		query.Set("prefix", prefix)
		entries, err := client.Get(ctx, "/api/v1/raw", query)
		if err != nil {
			return err
		}
		if jsonOut {
			PrintJSON(out, entries)
			return nil
		}
		for _, item := range getList(entries) {
			m := getMap(item)
			fmt.Fprintf(out, "%s\t%v\t%s\t%s\n", getStr(m, "path"), getNum(m, "bytes"), getStr(m, "content_type"), getStr(m, "uploaded_at"))
		}
		return nil
	}
}

func newLineScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 1024*1024), 16*1024*1024)
	return scanner
}
