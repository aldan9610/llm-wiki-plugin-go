package wiki

import "sort"

// KV is one key/count pair.
type KV struct {
	Key   string
	Count int
}

// Counter mimics Python's collections.Counter for string keys, preserving
// the most_common() ordering contract: descending count, ties in
// first-seen order.
type Counter struct {
	counts map[string]int
	order  []string
}

// NewCounter returns an empty counter.
func NewCounter() *Counter {
	return &Counter{counts: map[string]int{}}
}

// Add counts one occurrence of key.
func (c *Counter) Add(key string) { c.AddN(key, 1) }

// AddN counts n occurrences of key.
func (c *Counter) AddN(key string, n int) {
	if _, seen := c.counts[key]; !seen {
		c.order = append(c.order, key)
	}
	c.counts[key] += n
}

// Get returns the count of key.
func (c *Counter) Get(key string) int { return c.counts[key] }

// Len returns the number of distinct keys.
func (c *Counter) Len() int { return len(c.counts) }

// MostCommon returns all pairs sorted by descending count, ties in
// first-seen order. The n parameter mirrors most_common(n): n <= 0 means
// all items.
func (c *Counter) MostCommon(n int) []KV {
	out := make([]KV, 0, len(c.order))
	for _, key := range c.order {
		out = append(out, KV{key, c.counts[key]})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}
