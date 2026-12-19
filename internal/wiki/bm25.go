package wiki

import "math"

// BM25 ranking parameters (wiki_search.py).
const (
	BM25K1 = 1.5
	BM25B  = 0.75
)

// BM25 is a BM25 index over tokenized documents (build_bm25 /
// bm25_score in wiki_search.py).
type BM25 struct {
	N         int
	df        map[string]int
	avgdl     float64
	docLens   []int
	termFreqs []map[string]int
}

// BuildBM25 indexes one token slice per document.
func BuildBM25(docs [][]string) *BM25 {
	idx := &BM25{N: len(docs), df: map[string]int{}}
	docLens := make([]int, 0, len(docs))
	termFreqs := make([]map[string]int, 0, len(docs))
	total := 0
	for _, tokens := range docs {
		docLens = append(docLens, len(tokens))
		total += len(tokens)
		tf := map[string]int{}
		for _, term := range tokens {
			tf[term]++
		}
		termFreqs = append(termFreqs, tf)
		for term := range tf {
			idx.df[term]++
		}
	}
	idx.docLens = docLens
	idx.termFreqs = termFreqs
	if idx.N > 0 {
		idx.avgdl = float64(total) / float64(idx.N)
	}
	return idx
}

// Score ranks one document against the query tokens. Duplicate query
// tokens contribute once per occurrence, exactly like the Python loop.
func (idx *BM25) Score(queryTokens []string, docIdx int) float64 {
	if docIdx < 0 || docIdx >= idx.N {
		return 0
	}
	score := 0.0
	dl := idx.docLens[docIdx]
	tf := idx.termFreqs[docIdx]
	for _, term := range queryTokens {
		df, ok := idx.df[term]
		if !ok {
			continue
		}
		f := tf[term]
		if f == 0 {
			continue
		}
		idf := math.Log(1 + (float64(idx.N)-float64(df)+0.5)/(float64(df)+0.5))
		norm := float64(dl) / idx.avgdl
		if idx.avgdl == 0 {
			norm = 1
		}
		denom := float64(f) + BM25K1*(1-BM25B+BM25B*norm)
		score += idf * (float64(f) * (BM25K1 + 1)) / denom
	}
	return score
}
