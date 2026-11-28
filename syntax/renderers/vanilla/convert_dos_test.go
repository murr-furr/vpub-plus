package vanilla

import (
	"strings"
	"testing"
	"time"
)

// TestConvertUnmatchedBracketDoS guards the regexp-based bracket matching in
// processLinks. The pre-regexp scanner retried every "]" candidate and
// rescanned the rest of the line for ")" on each attempt, which was cubic on
// input with many unmatched "[" and "](" sequences (a 12KB payload took about
// 0.9s and a 24KB payload about 5.4s; 100KB stalled for tens of seconds).
// RE2 matching with FindAllStringSubmatchIndex is linear in the input size.
func TestConvertUnmatchedBracketDoS(t *testing.T) {
	r := &VanillaRenderer{}
	inputs := []struct {
		name  string
		input string
		limit time.Duration
	}{
		{
			name:  "brackets-12KB",
			input: strings.Repeat("[", 4000) + strings.Repeat("](", 4000),
			limit: 5 * time.Second,
		},
		{
			// Larger payload: the cubic cost grows 8-27x while the regexp
			// scan stays linear. Keeps this test meaningful on fast machines
			// where the 12KB case alone finishes in under a second.
			name:  "brackets-36KB",
			input: strings.Repeat("[", 12000) + strings.Repeat("](", 12000),
			limit: 500 * time.Millisecond,
		},
		{
			name:  "image-brackets-12KB",
			input: strings.Repeat("![", 4000) + strings.Repeat("](", 4000),
			limit: 5 * time.Second,
		},
	}
	for _, tc := range inputs {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			_ = r.Convert(tc.input, false)
			elapsed := time.Since(start)
			if elapsed > tc.limit {
				t.Fatalf("Convert took %v on %d-byte pathological input, exceeding %v", elapsed, len(tc.input), tc.limit)
			}
		})
	}
}

// TestConvertUnmatchedDecorationsDoS covers the other hand-written scanners
// that were replaced by regexps: an opening delimiter with no matching close
// anywhere in a long line must not cause repeated suffix scans.
func TestConvertUnmatchedDecorationsDoS(t *testing.T) {
	r := &VanillaRenderer{}
	inputs := []struct {
		name  string
		input string
	}{
		{"bold", strings.Repeat("*", 8000)},
		{"italics", strings.Repeat("*x", 4000)},
		{"code", "`" + strings.Repeat("x", 12000)},
		{"strikethrough", strings.Repeat("~", 8000)},
		{"table-separators", "| " + strings.Repeat("-:-x", 4000) + " |"},
	}
	for _, tc := range inputs {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			_ = r.Convert(tc.input, false)
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Fatalf("Convert took %v on %d-byte pathological input", elapsed, len(tc.input))
			}
		})
	}
}
