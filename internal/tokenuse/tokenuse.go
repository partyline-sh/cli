// Package tokenuse is the one conversion from an engine's usage object to token counts. Loops,
// `ptln usage` and job runs all count through it, so the engines' different shapes are read the
// same way everywhere.
package tokenuse

// Usage is the usage object of claude's result and of codex's turn.completed.
type Usage struct {
	In          int `json:"input_tokens"`
	Out         int `json:"output_tokens"`
	CacheRead   int `json:"cache_read_input_tokens"`     // claude
	CacheCreate int `json:"cache_creation_input_tokens"` // claude
	Cached      int `json:"cached_input_tokens"`         // codex
}

// Tokens are a run's counts: In is what was paid for at the full rate (input and cache writes),
// Cached the cache reads.
type Tokens struct{ In, Out, Cached int }

// Tokens counts both engines alike. Claude reports cache reads and writes apart from input_tokens;
// codex's cached_input_tokens are part of its input_tokens, and its output_tokens already include
// reasoning_output_tokens (51 output with 44 reasoning for a two-character answer, codex-cli 0.164.0).
func (u Usage) Tokens() Tokens {
	return Tokens{In: max(0, u.In+u.CacheCreate-u.Cached), Out: u.Out, Cached: u.CacheRead + u.Cached}
}

// Classes keeps the four classes apart.
type Classes struct {
	Input      int64 // input at the full rate
	CacheWrite int64 // input written to the cache
	CacheRead  int64 // input read from the cache
	Output     int64 // output, reasoning included
}

// Classes splits Tokens' full-rate input: cacheWrite is the part of it that was a cache write.
// Claude's is u.CacheCreate; codex's turn usage reports none.
func (u Usage) Classes(cacheWrite int) Classes {
	t := u.Tokens()
	return Classes{Input: int64(max(0, t.In-cacheWrite)), CacheWrite: int64(cacheWrite), CacheRead: int64(t.Cached), Output: int64(t.Out)}
}
