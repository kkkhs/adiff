package render

import (
	"fmt"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"

	"github.com/willfindlay/adiff/internal/gitdiff"
)

// highlightStyle is the dark-terminal default style used for all syntax
// highlighting.
var highlightStyle = styles.Get("monokai")

// span is a run of text sharing one highlight style within a single line.
type span struct {
	text  string
	style chroma.StyleEntry
}

// lexerFor infers a lexer from the filename, falling back to plain text.
func lexerFor(path string) chroma.Lexer {
	lex := lexers.Match(path)
	if lex == nil {
		lex = lexers.Fallback
	}
	return chroma.Coalesce(lex)
}

// highlightLines produces one styled-span slice per hunk line. All source
// lines are tokenised as a single stream so that tokens spanning multiple
// lines (block comments, docstrings) carry their style onto every line they
// cover: a token containing newlines is split, and each continuation line
// re-emits the token's style. Tabs are expanded to 8-column stops so gutters
// stay aligned. "\ No newline" marker lines get a nil entry.
func (r *renderer) highlightLines(lex chroma.Lexer, lines []gitdiff.Line) [][]span {
	out := make([][]span, len(lines))
	var src []string
	var idx []int
	for i := range lines {
		if lines[i].Origin == '\\' {
			continue
		}
		src = append(src, expandTabs(lines[i].Content))
		idx = append(idx, i)
	}
	if len(idx) == 0 {
		return out
	}
	var hl [][]span
	if r.color {
		hl = tokenizeLines(lex, strings.Join(src, "\n"))
	}
	for k, i := range idx {
		if k < len(hl) {
			out[i] = hl[k]
		} else if src[k] != "" {
			out[i] = []span{{text: src[k]}}
		}
	}
	return out
}

// tokenizeLines runs the lexer over src (newline-joined lines) and splits the
// token stream back into per-line spans. Returns nil on lexer error, which
// callers treat as "render plain".
func tokenizeLines(lex chroma.Lexer, src string) [][]span {
	it, err := lex.Tokenise(nil, src)
	if err != nil {
		return nil
	}
	out := [][]span{nil}
	cur := 0
	for tok := it(); tok != chroma.EOF; tok = it() {
		st := highlightStyle.Get(tok.Type)
		parts := strings.Split(tok.Value, "\n")
		for pi, p := range parts {
			if pi > 0 {
				out = append(out, nil)
				cur++
			}
			if p != "" {
				out[cur] = append(out[cur], span{text: p, style: st})
			}
		}
	}
	return out
}

// spans writes one line body followed by a newline. With color on, every span
// opens with a single SGR sequence that resets, then immediately re-asserts
// the line's background (and dim, for deleted-file bodies) before the token's
// own colors, so the background stays continuous across every sequence the
// highlighter produces. bg is a raw SGR background code such as "48;5;22", or
// empty for no background.
func (r *renderer) spans(spans []span, bg string, dim bool) {
	if !r.color {
		for _, sp := range spans {
			r.pf("%s", sp.text)
		}
		r.blank()
		return
	}
	for _, sp := range spans {
		r.pf("%s%s", sgrFor(sp.style, bg, dim), sp.text)
	}
	if len(spans) > 0 {
		r.pf("%s", sgrReset)
	}
	r.blank()
}

// sgrFor builds the SGR sequence for one span: reset, background, dim, then
// the style's foreground color and attributes.
func sgrFor(st chroma.StyleEntry, bg string, dim bool) string {
	var b strings.Builder
	b.WriteString("\x1b[0")
	if bg != "" {
		b.WriteString(";")
		b.WriteString(bg)
	}
	if dim {
		b.WriteString(";2")
	}
	if st.Colour.IsSet() {
		fmt.Fprintf(&b, ";38;2;%d;%d;%d", st.Colour.Red(), st.Colour.Green(), st.Colour.Blue())
	}
	if st.Bold == chroma.Yes {
		b.WriteString(";1")
	}
	if st.Italic == chroma.Yes {
		b.WriteString(";3")
	}
	if st.Underline == chroma.Yes {
		b.WriteString(";4")
	}
	b.WriteString("m")
	return b.String()
}
