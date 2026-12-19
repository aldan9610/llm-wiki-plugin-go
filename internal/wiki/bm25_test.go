package wiki

import "testing"

func TestBM25Scores(t *testing.T) {
	docs := [][]string{
		Tokenize("kalman filter kalman filter estimation"),
		Tokenize("gradient descent optimization"),
		Tokenize("nothing relevant here"),
	}
	idx := BuildBM25(docs)
	q := Tokenize("kalman filter")
	s0 := idx.Score(q, 0)
	s1 := idx.Score(q, 1)
	s2 := idx.Score(q, 2)
	if !(s0 > s1 && s1 == 0 && s2 == 0) {
		t.Errorf("scores: %v %v %v", s0, s1, s2)
	}
	// Duplicate query tokens count once per occurrence.
	if double := idx.Score(Tokenize("kalman kalman"), 0); double < s0 {
		t.Errorf("duplicated token should not lower the score: %v vs %v", double, s0)
	}
}

func TestBM25EmptyIndex(t *testing.T) {
	idx := BuildBM25(nil)
	if got := idx.Score(Tokenize("x"), 0); got != 0 {
		t.Errorf("score on empty index = %v", got)
	}
}
