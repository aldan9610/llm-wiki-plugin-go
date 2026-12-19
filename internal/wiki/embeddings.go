package wiki

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Embedder produces query and passage embeddings.
//
// The original plugin embeds locally with FastEmbed (BAAI/bge-small-en-v1.5)
// through sqlite-vec. The Go port keeps the same retrieval pipeline and
// vector cache semantics but makes the backend pluggable: any
// OpenAI-compatible /embeddings endpoint works, including fully local
// servers such as Ollama or LM Studio, so wiki and query text need never
// leave the machine.
type Embedder interface {
	// Model identifies the embedding model for cache keys and reports.
	Model() string
	// EmbedQuery embeds a query text.
	EmbedQuery(ctx context.Context, text string) ([]float64, error)
	// EmbedPassages embeds a batch of passage texts.
	EmbedPassages(ctx context.Context, texts []string) ([][]float64, error)
}

// Environment variables for the optional semantic backend.
const (
	EmbedURLEnv    = "LLM_WIKI_EMBED_URL"
	EmbedModelEnv  = "LLM_WIKI_EMBED_MODEL"
	EmbedAPIKeyEnv = "LLM_WIKI_EMBED_API_KEY"
)

// DefaultEmbedModel is used when LLM_WIKI_EMBED_MODEL is not set.
const DefaultEmbedModel = "text-embedding-3-small"

// LoadEmbedder returns an Embedder configured from the environment, or nil
// when no endpoint is configured (lexical-only search).
func LoadEmbedder() Embedder {
	url := os.Getenv(EmbedURLEnv)
	if url == "" {
		return nil
	}
	model := os.Getenv(EmbedModelEnv)
	if model == "" {
		model = DefaultEmbedModel
	}
	return &openAIEmbedder{
		url:    url,
		model:  model,
		apiKey: os.Getenv(EmbedAPIKeyEnv),
		client: &http.Client{Timeout: 120 * time.Second},
	}
}

// openAIEmbedder talks to an OpenAI-compatible embeddings endpoint.
type openAIEmbedder struct {
	url    string
	model  string
	apiKey string
	client *http.Client
}

func (e *openAIEmbedder) Model() string { return e.model }

type embeddingsRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embeddingsResponse struct {
	Data []struct {
		Embedding []float64 `json:"embedding"`
		Index     int       `json:"index"`
	} `json:"data"`
}

func (e *openAIEmbedder) post(ctx context.Context, texts []string) ([][]float64, error) {
	body, err := json.Marshal(embeddingsRequest{Model: e.model, Input: texts})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if e.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.apiKey)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("embedding endpoint returned HTTP %d", resp.StatusCode)
	}
	var payload embeddingsResponse
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("embedding endpoint returned invalid JSON: %w", err)
	}
	out := make([][]float64, len(payload.Data))
	for _, item := range payload.Data {
		if item.Index < 0 || item.Index >= len(out) {
			return nil, fmt.Errorf("embedding endpoint returned out-of-range index %d", item.Index)
		}
		out[item.Index] = item.Embedding
	}
	for _, vector := range out {
		if vector == nil {
			return nil, fmt.Errorf("embedding endpoint returned %d of %d vectors", len(payload.Data), len(texts))
		}
	}
	return out, nil
}

func (e *openAIEmbedder) EmbedQuery(ctx context.Context, text string) ([]float64, error) {
	vectors, err := e.post(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (e *openAIEmbedder) EmbedPassages(ctx context.Context, texts []string) ([][]float64, error) {
	if len(texts) == 0 {
		return [][]float64{}, nil
	}
	const batchSize = 64
	var out [][]float64
	for start := 0; start < len(texts); start += batchSize {
		end := start + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch, err := e.post(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, batch...)
	}
	return out, nil
}

// Vector cache file: wiki/.wiki-cache/embeddings.json. Same role as the
// embeddings.sqlite vector index in the Python tooling: content-hashed
// sections are embedded once and reused until their text changes.
const vectorCacheName = "embeddings.json"
const vectorCacheSchema = 1

type vectorCacheSection struct {
	ContentHash string    `json:"content_hash"`
	Embedding   []float64 `json:"embedding"`
}

type vectorCacheFile struct {
	Schema   int                           `json:"schema"`
	Model    string                        `json:"model"`
	Sections map[string]vectorCacheSection `json:"sections"`
}

func sectionContentHash(model, searchableText string) string {
	sum := sha256.Sum256([]byte(model + "\n" + searchableText))
	return hex.EncodeToString(sum[:])
}

func loadVectorCache(path, model string) (vectorCacheFile, bool) {
	cache := vectorCacheFile{Schema: vectorCacheSchema, Model: model, Sections: map[string]vectorCacheSection{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		return cache, false
	}
	var parsed vectorCacheFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return cache, false
	}
	if parsed.Schema != vectorCacheSchema || parsed.Model != model || parsed.Sections == nil {
		return cache, false
	}
	return parsed, true
}

func saveVectorCache(path string, cache vectorCacheFile) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SyncVectorIndex synchronizes the vector cache with all known sections:
// new or changed sections are embedded, stale sections are dropped. It
// returns the synced cache (setup_wiki.py's prepare step).
func SyncVectorIndex(wikiRoot string, all []SectionRow, embedder Embedder, errOut io.Writer) (vectorCacheFile, error) {
	cachePath := filepath.Join(wikiRoot, ".wiki-cache", vectorCacheName)
	cache, hadFile := loadVectorCache(cachePath, embedder.Model())
	if !hadFile {
		cache = vectorCacheFile{Schema: vectorCacheSchema, Model: embedder.Model(), Sections: map[string]vectorCacheSection{}}
	}

	current := make([]string, 0, len(all))
	hashes := make(map[string]string, len(all))
	for i := range all {
		loc := SectionLocator(all[i].Page, all[i].SectionIndex)
		current = append(current, loc)
		hashes[loc] = sectionContentHash(embedder.Model(), all[i].SearchableText)
	}
	// Drop stale sections.
	for loc := range cache.Sections {
		if _, ok := hashes[loc]; !ok {
			delete(cache.Sections, loc)
		}
	}
	// Find new or changed sections in deterministic order.
	var changed []int
	for i, loc := range current {
		existing, ok := cache.Sections[loc]
		if !ok || existing.ContentHash != hashes[loc] {
			changed = append(changed, i)
		}
	}
	dirty := !hadFile
	if len(changed) > 0 {
		fmt.Fprintf(errOut, "embedding %d new or changed sections via %s...\n", len(changed), embedder.Model())
		texts := make([]string, 0, len(changed))
		for _, i := range changed {
			texts = append(texts, all[i].SearchableText)
		}
		vectors, err := embedder.EmbedPassages(context.Background(), texts)
		if err != nil {
			return cache, err
		}
		if len(vectors) != len(changed) {
			return cache, fmt.Errorf("embedding model returned %d vectors for %d sections", len(vectors), len(changed))
		}
		for k, i := range changed {
			loc := current[i]
			cache.Sections[loc] = vectorCacheSection{ContentHash: hashes[loc], Embedding: vectors[k]}
		}
		dirty = true
	}
	if dirty {
		if err := saveVectorCache(cachePath, cache); err != nil {
			return cache, err
		}
	}
	return cache, nil
}

// SemanticOrder syncs the vector cache for all known sections and returns
// the allowed sections ranked by cosine distance to the query, keeping
// only distances within MaxCosineDistance and at most SemanticTopK of them
// (local_semantic_order in wiki_search.py).
func SemanticOrder(query string, all []SectionRow, allowed map[string]bool, wikiRoot string, embedder Embedder, errOut io.Writer) ([]string, error) {
	cache, err := SyncVectorIndex(wikiRoot, all, embedder, errOut)
	if err != nil {
		return nil, err
	}

	queryVector, err := embedder.EmbedQuery(context.Background(), query)
	if err != nil {
		return nil, err
	}

	current := make([]string, 0, len(all))
	for i := range all {
		current = append(current, SectionLocator(all[i].Page, all[i].SectionIndex))
	}

	type candidate struct {
		locator  string
		distance float64
	}
	var candidates []candidate
	for _, loc := range current {
		if !allowed[loc] {
			continue
		}
		entry, ok := cache.Sections[loc]
		if !ok {
			continue
		}
		distance := 1 - cosineSimilarity(queryVector, entry.Embedding)
		if distance <= MaxCosineDistance {
			candidates = append(candidates, candidate{loc, distance})
		}
	}
	sort.SliceStable(candidates, func(a, b int) bool { return candidates[a].distance < candidates[b].distance })
	limit := SemanticTopK
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.locator)
	}
	return out, nil
}

func cosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	var dot, na, nb float64
	for i := 0; i < n; i++ {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
