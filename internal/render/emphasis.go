package render

import (
	"strings"
	"unicode"

	"github.com/willfindlay/adiff/internal/gitdiff"
)

// Word-level intra-line emphasis. Within a hunk, an adjacent run of removals
// followed by a run of additions is paired line-by-line by index. Each pair is
// tokenized into alternating runs of alphanumerics and non-alphanumerics and
// diffed with an LCS; tokens outside the LCS render with a brighter background
// while unchanged tokens keep the base one. Emphasis is skipped for a pair
// when more than 60% of either line's tokens changed: a mostly-rewritten line
// reads better uniformly dark.

// maxEmphasisTokens caps LCS input size; pathological lines skip emphasis.
const maxEmphasisTokens = 1000

// byteRange is a half-open byte interval over a line's expanded-tab text.
type byteRange struct {
	start, end int
}

// token is one alternating alnum/non-alnum run with its byte offsets.
type token struct {
	text       string
	start, end int
}

// emphasisRanges computes, for each hunk body line, the sorted non-adjacent
// byte ranges (over expanded-tab text) to render with the bright background.
// Lines outside a -/+ run pair, and pairs failing the 60% gate, get nil.
func emphasisRanges(lines []gitdiff.Line) [][]byteRange {
	out := make([][]byteRange, len(lines))
	for i := 0; i < len(lines); {
		if lines[i].Origin != '-' {
			i++
			continue
		}
		j := i // [i, j) is the removal run
		for j < len(lines) && lines[j].Origin == '-' {
			j++
		}
		k := j // [j, k) is the addition run
		for k < len(lines) && lines[k].Origin == '+' {
			k++
		}
		for p := 0; p < min(j-i, k-j); p++ {
			out[i+p], out[j+p] = pairRanges(lines[i+p].Content, lines[j+p].Content)
		}
		i = k
	}
	return out
}

// pairRanges diffs one removal/addition pair and returns the changed-token
// byte ranges for each side, or nil, nil when emphasis is skipped.
func pairRanges(minus, plus string) (del, add []byteRange) {
	a := tokenizeWords(expandTabs(minus))
	b := tokenizeWords(expandTabs(plus))
	if len(a) == 0 || len(b) == 0 || len(a) > maxEmphasisTokens || len(b) > maxEmphasisTokens {
		return nil, nil
	}
	changedA, changedB := lcsChanged(a, b)
	if gateExceeded(a, changedA) || gateExceeded(b, changedB) {
		return nil, nil
	}
	return changedTokenRanges(a, changedA), changedTokenRanges(b, changedB)
}

// tokenizeWords splits s into maximal runs of alphanumeric and
// non-alphanumeric runes, recording byte offsets.
func tokenizeWords(s string) []token {
	var toks []token
	start := 0
	var word bool
	for i, r := range s {
		w := unicode.IsLetter(r) || unicode.IsDigit(r)
		if i == 0 {
			word = w
			continue
		}
		if w != word {
			toks = append(toks, token{text: s[start:i], start: start, end: i})
			start, word = i, w
		}
	}
	if len(s) > 0 {
		toks = append(toks, token{text: s[start:], start: start, end: len(s)})
	}
	return toks
}

// lcsChanged runs an LCS over the two token sequences (by text equality) and
// marks every token outside the common subsequence as changed.
func lcsChanged(a, b []token) (changedA, changedB []bool) {
	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i].text == b[j].text {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	changedA = make([]bool, n)
	changedB = make([]bool, m)
	for i := range changedA {
		changedA[i] = true
	}
	for j := range changedB {
		changedB[j] = true
	}
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i].text == b[j].text:
			changedA[i], changedB[j] = false, false
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			i++
		default:
			j++
		}
	}
	return changedA, changedB
}

// changedTokenRanges collects the byte ranges of changed tokens, merging
// adjacent ones.
func changedTokenRanges(toks []token, changed []bool) []byteRange {
	var out []byteRange
	for i, t := range toks {
		if !changed[i] {
			continue
		}
		if n := len(out); n > 0 && out[n-1].end == t.start {
			out[n-1].end = t.end
		} else {
			out = append(out, byteRange{start: t.start, end: t.end})
		}
	}
	return out
}

// gateExceeded reports whether more than 60% of the line's tokens changed,
// in which case emphasis is skipped. Whitespace-only tokens are excluded from
// the count: they nearly always survive the LCS and would let a full rewrite
// of the words slip under the gate. A line with no non-whitespace tokens
// exceeds the gate trivially.
func gateExceeded(toks []token, changed []bool) bool {
	total, ch := 0, 0
	for i, t := range toks {
		if strings.TrimSpace(t.text) == "" {
			continue
		}
		total++
		if changed[i] {
			ch++
		}
	}
	return total == 0 || 5*ch > 3*total
}

// emphSpans writes one line body like spans, but with the bright background
// over the emphasized byte ranges. Chroma spans are split at range boundaries
// so each output span carries one (style, background) pair; the reset-then-
// background-first SGR discipline is unchanged. Ranges and spans both index
// bytes of the same expanded-tab text, so splits stay rune-aligned.
func (r *renderer) emphSpans(sps []span, ranges []byteRange, baseBg, brightBg string) {
	if len(ranges) == 0 {
		r.spans(sps, baseBg, false)
		return
	}
	pos := 0
	for _, sp := range sps {
		end := pos + len(sp.text)
		for cur := pos; cur < end; {
			emph, next := emphasisAt(cur, end, ranges)
			bg := baseBg
			if emph {
				bg = brightBg
			}
			r.pf("%s%s", sgrFor(sp.style, bg, false), sp.text[cur-pos:next-pos])
			cur = next
		}
		pos = end
	}
	if len(sps) > 0 {
		r.pf("%s", sgrReset)
	}
	r.blank()
}

// emphasisAt reports whether byte pos is emphasized and the next boundary
// (range edge or end, whichever comes first) up to which that holds.
func emphasisAt(pos, end int, ranges []byteRange) (bool, int) {
	for _, rg := range ranges {
		if pos < rg.start {
			return false, min(rg.start, end)
		}
		if pos < rg.end {
			return true, min(rg.end, end)
		}
	}
	return false, end
}
