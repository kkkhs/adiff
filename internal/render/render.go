// Package render turns a collected gitdiff.Branch and an optional
// adiffv1.Walkthrough into an ANSI terminal walkthrough: syntax-highlighted
// hunks with line-number gutters, dim-italic annotations quoted behind a
// vertical rail beneath the hunk segments they describe, per-commit headings,
// and pager, color, and width handling. The full diff structure always
// renders; the walkthrough only adds editorial text and can never remove
// content from the output.
package render

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	adiffv1 "github.com/willfindlay/adiff/gen/adiff/v1"
	"github.com/willfindlay/adiff/internal/gitdiff"
)

// ColorMode controls whether ANSI escape sequences are emitted.
type ColorMode int

// Color modes, mirroring the --color flag.
const (
	// ColorAuto enables color only when stdout is a terminal.
	ColorAuto ColorMode = iota
	// ColorAlways emits color unconditionally.
	ColorAlways
	// ColorNever emits plain text with no escape sequences at all.
	ColorNever
)

// ParseColorMode parses a --color flag value.
func ParseColorMode(s string) (ColorMode, error) {
	switch s {
	case "auto", "":
		return ColorAuto, nil
	case "always":
		return ColorAlways, nil
	case "never":
		return ColorNever, nil
	}
	return ColorAuto, fmt.Errorf("invalid color mode %q (want auto, always, or never)", s)
}

// Options configures rendering.
type Options struct {
	// Color selects the color mode. ColorAuto detects a TTY on stdout.
	Color ColorMode
	// Width overrides the wrapping width. Zero means detect the terminal
	// width, falling back to 80 when stdout is not a terminal.
	Width int
	// NoPager disables the pager in Output regardless of TTY state.
	NoPager bool
}

// SGR sequences and background codes from the rendering spec.
const (
	sgrReset      = "\x1b[0m"
	sgrBold       = "\x1b[1m"
	sgrDim        = "\x1b[2m"
	sgrDimItalic  = "\x1b[2;3m"
	sgrAddMarker  = "\x1b[1;32m"
	sgrDelMarker  = "\x1b[1;31m"
	sgrHunkHeader = "\x1b[2;36m"
	sgrWarn       = "\x1b[1;33m"
	bgAdd         = "48;5;22"
	bgDel         = "48;5;52"
	bgAddEmph     = "48;5;28"
	bgDelEmph     = "48;5;88"
)

// annotationRail prefixes every wrapped annotation line, quoting editorial
// text so it never reads as diff content.
const annotationRail = "\u2502"

// maxAnnotationWidth caps the annotation measure. Prose set to the full width
// of a wide terminal is what makes long annotations hard to read.
const maxAnnotationWidth = 80

// Write renders branch, with the optional walkthrough wt (nil is fine and is
// the --annotate=never path), to w. All writer errors surface once, from the
// final flush.
func Write(w io.Writer, branch *gitdiff.Branch, wt *adiffv1.Walkthrough, opts Options) error {
	bw := bufio.NewWriter(w)
	r := &renderer{
		w:     bw,
		color: opts.colorEnabled(),
		width: opts.resolvedWidth(),
		wt:    wt,
	}
	r.branch(branch)
	return bw.Flush()
}

type renderer struct {
	w     *bufio.Writer
	color bool
	width int
	wt    *adiffv1.Walkthrough
}

func (r *renderer) pf(format string, args ...any) { fmt.Fprintf(r.w, format, args...) }
func (r *renderer) line(s string)                 { fmt.Fprintln(r.w, s) }
func (r *renderer) blank()                        { fmt.Fprintln(r.w) }

// styled wraps s in the given SGR sequence when color is on.
func (r *renderer) styled(sgr, s string) string {
	if !r.color || s == "" {
		return s
	}
	return sgr + s + sgrReset
}

func (r *renderer) branch(b *gitdiff.Branch) {
	n := len(b.Commits)
	noun := "commits"
	if n == 1 {
		noun = "commit"
	}
	title := b.Title
	if title == "" {
		title = fmt.Sprintf("Annotated diff: %s (%d %s vs %s)", b.Name, n, noun, b.BaseRef)
	}
	r.line(r.styled(sgrBold, title))
	if ov := r.wt.GetOverview(); ov != "" {
		r.blank()
		r.paragraph(ov, "")
	}
	for i := range b.Commits {
		c := &b.Commits[i]
		r.blank()
		r.line(r.styled(sgrBold, fmt.Sprintf("Commit %d/%d -- %s %s", i+1, n, c.ShortSHA, c.Subject)))
		r.commitBody(c.Files, findCommitAnn(r.wt, c.ShortSHA))
	}
	if len(b.Unstaged) > 0 {
		label := b.UnstagedLabel
		if label == "" {
			label = "Unstaged"
		}
		r.blank()
		r.line(r.styled(sgrBold, label))
		r.commitBody(b.Unstaged, r.wt.GetUnstaged())
	}
}

// commitBody renders the editorial text and files shared by commit sections
// and the unstaged section.
func (r *renderer) commitBody(files []gitdiff.File, ca *adiffv1.CommitAnnotation) {
	if intent := ca.GetIntent(); intent != "" {
		r.blank()
		r.paragraph(intent, "")
	}
	if d := ca.GetDiscrepancy(); d != "" {
		r.blank()
		r.paragraph("discrepancy: "+d, sgrWarn)
	}
	for i := range files {
		r.file(&files[i], findFileAnn(ca, files[i].Path))
	}
}

func (r *renderer) file(f *gitdiff.File, fa *adiffv1.FileAnnotation) {
	r.blank()
	r.fileHeading(f)
	switch {
	case f.Binary:
		r.blank()
		r.line("   " + r.styled(sgrDim, "(binary file, content not shown)"))
	case r.generatedSkip(f, fa):
	case f.Status == gitdiff.StatusAdded || f.Status == gitdiff.StatusDeleted:
		r.wholeFile(f, fa)
	default:
		r.hunks(f, fa)
	}
}

func (r *renderer) fileHeading(f *gitdiff.File) {
	switch f.Status {
	case gitdiff.StatusAdded:
		r.line(r.styled(sgrAddMarker, "+") + " " + r.styled(sgrBold, f.Path) + " " + r.styled(sgrDim, "(new file)"))
	case gitdiff.StatusDeleted:
		r.line(r.styled(sgrDelMarker, "-") + " " + r.styled(sgrBold, f.Path) + " " + r.styled(sgrDim, "(deleted)"))
	case gitdiff.StatusRenamed:
		r.line(r.styled(sgrBold, f.OldPath+" -> "+f.Path))
	default:
		r.line(r.styled(sgrBold, f.Path))
	}
}

// generatedSkip renders the body for generated files (a diffstat plus the
// reasons, no hunk content) and reports whether it applied. The skip can come
// from adiff's own detection (File.Generated) or from a SKIP_GENERATED
// treatment; the latter is honored only with a non-empty skip reason, so a
// bare treatment flag can never hide content.
func (r *renderer) generatedSkip(f *gitdiff.File, fa *adiffv1.FileAnnotation) bool {
	claudeSkip := fa.GetTreatment() == adiffv1.FileTreatment_FILE_TREATMENT_SKIP_GENERATED &&
		fa.GetSkipReason() != ""
	if !f.Generated && !claudeSkip {
		return false
	}
	adds, dels := diffstat(f)
	r.blank()
	r.line("   " + r.styled(sgrDim, fmt.Sprintf("+%d -%d (generated, content not shown)", adds, dels)))
	if f.Generated {
		reason := f.GeneratedReason
		if reason == "" {
			reason = "detected as generated"
		}
		r.line("   " + r.styled(sgrDim, "generated: "+reason))
	}
	if claudeSkip {
		r.line("   " + r.styled(sgrDim, "changed: "+fa.GetSkipReason()))
	}
	return true
}

// hunks renders a modified or renamed file: hunk headers, markers, gutters,
// backgrounds, segment annotations.
func (r *renderer) hunks(f *gitdiff.File, fa *adiffv1.FileAnnotation) {
	gw := gutterWidth(f)
	lex := lexerFor(f.Path)
	for i := range f.Hunks {
		h := &f.Hunks[i]
		r.blank()
		r.line(r.styled(sgrHunkHeader, h.Header))
		spans := r.highlightLines(lex, h.Lines)
		var emph [][]byteRange
		if r.color {
			emph = emphasisRanges(h.Lines)
		} else {
			emph = make([][]byteRange, len(h.Lines))
		}
		breaks, annotated := segmentBreaks(findHunkAnn(fa, i), len(h.Lines))
		oldNo, newNo := h.OldStart, h.NewStart
		for j := range h.Lines {
			switch h.Lines[j].Origin {
			case '+':
				r.gutter(gw, 0, newNo)
				newNo++
				r.pf("%s  ", r.styled(sgrAddMarker, "+"))
				r.emphSpans(spans[j], emph[j], bgAdd, bgAddEmph)
			case '-':
				r.gutter(gw, oldNo, 0)
				oldNo++
				r.pf("%s  ", r.styled(sgrDelMarker, "-"))
				r.emphSpans(spans[j], emph[j], bgDel, bgDelEmph)
			case '\\':
				r.gutter(gw, 0, 0)
				r.line("   " + r.styled(sgrDim, `\`+h.Lines[j].Content))
			default:
				r.gutter(gw, oldNo, newNo)
				oldNo++
				newNo++
				r.pf("   ")
				r.spans(spans[j], "", false)
			}
			if ann, ok := breaks[j+1]; ok {
				r.annotation(hunkIndent(gw), ann)
			}
		}
		if r.wt != nil && !annotated {
			r.line(strings.Repeat(" ", hunkIndent(gw)) + r.styled(sgrDim, "(no annotation)"))
		}
	}
}

// wholeFile renders an added or deleted file: no markers, no background,
// fully highlighted body (dimmed for deletions), single line-number column.
func (r *renderer) wholeFile(f *gitdiff.File, fa *adiffv1.FileAnnotation) {
	dim := f.Status == gitdiff.StatusDeleted
	gw := gutterWidth(f)
	indent := wholeFileIndent(gw)
	annotated := false
	if note := fa.GetNote(); note != "" {
		r.blank()
		r.annotation(indent, note)
		annotated = true
	}
	lex := lexerFor(f.Path)
	for i := range f.Hunks {
		h := &f.Hunks[i]
		spans := r.highlightLines(lex, h.Lines)
		breaks, any := segmentBreaks(findHunkAnn(fa, i), len(h.Lines))
		annotated = annotated || any
		no := h.NewStart
		if dim {
			no = h.OldStart
		}
		r.blank()
		for j := range h.Lines {
			if h.Lines[j].Origin == '\\' {
				r.pf("%s  ", r.styled(sgrDim, strings.Repeat(" ", gw)))
				r.line(r.styled(sgrDim, `\`+h.Lines[j].Content))
			} else {
				r.pf("%s  ", r.styled(sgrDim, fmt.Sprintf("%*d", gw, no)))
				no++
				r.spans(spans[j], "", dim)
			}
			if ann, ok := breaks[j+1]; ok {
				r.annotation(indent, ann)
			}
		}
	}
	if r.wt != nil && !annotated {
		r.line(strings.Repeat(" ", indent) + r.styled(sgrDim, "(no annotation)"))
	}
}

// gutter writes the dim old/new line-number columns; zero means blank.
func (r *renderer) gutter(gw, oldNo, newNo int) {
	num := func(n int) string {
		if n == 0 {
			return strings.Repeat(" ", gw)
		}
		return fmt.Sprintf("%*d", gw, n)
	}
	r.pf("%s ", r.styled(sgrDim, num(oldNo)+" "+num(newNo)))
}

// annotation writes editorial text in dim italics behind a block-quote rail,
// indented by indent columns so the rail clears the line-number gutter and
// lands in the change-marker column.
func (r *renderer) annotation(indent int, text string) {
	prefix := strings.Repeat(" ", indent) + r.styled(sgrDim, annotationRail)
	for _, l := range wrap(text, r.annotationWidth(indent)) {
		if l == "" {
			r.line(prefix)
			continue
		}
		r.line(prefix + " " + r.styled(sgrDimItalic, l))
	}
}

// annotationWidth returns the wrapping measure for annotation text, the
// terminal width less the indent and rail columns, capped for readability.
func (r *renderer) annotationWidth(indent int) int {
	w := r.width - indent - utf8.RuneCountInString(annotationRail+" ")
	if w > maxAnnotationWidth {
		return maxAnnotationWidth
	}
	return w
}

// hunkIndent is the change-marker column of a hunk line: two line-number
// columns and their separators, then the marker.
func hunkIndent(gw int) int { return 2*gw + 2 }

// wholeFileIndent is where an added or deleted file, which prints no change
// marker, would put one. It keeps the rail the same three columns left of
// content that hunkIndent puts it.
func wholeFileIndent(gw int) int { return gw - 1 }

// paragraph writes prose wrapped to the terminal width, optionally styled.
func (r *renderer) paragraph(text, sgr string) {
	for _, l := range wrap(text, r.width) {
		if sgr != "" {
			l = r.styled(sgr, l)
		}
		r.line(l)
	}
}

// segmentBreaks validates ha's segments against a hunk of n body lines. It
// returns the annotation to print after each 1-based line offset, plus
// whether any non-empty annotation survived. Segments whose end is out of
// bounds or not strictly increasing are dropped; a zero end on the final
// segment means "to the end of the hunk".
func segmentBreaks(ha *adiffv1.HunkAnnotation, n int) (map[int]string, bool) {
	segs := ha.GetSegments()
	breaks := make(map[int]string, len(segs))
	prev := 0
	annotated := false
	for i, s := range segs {
		end := int(s.GetEndLine())
		if end == 0 && i == len(segs)-1 {
			end = n
		}
		if end <= prev || end > n {
			continue
		}
		if ann := s.GetAnnotation(); ann != "" {
			breaks[end] = ann
			annotated = true
		}
		prev = end
	}
	return breaks, annotated
}

func findCommitAnn(wt *adiffv1.Walkthrough, sha string) *adiffv1.CommitAnnotation {
	for _, ca := range wt.GetCommits() {
		if ca.GetShortSha() == sha {
			return ca
		}
	}
	return nil
}

func findFileAnn(ca *adiffv1.CommitAnnotation, path string) *adiffv1.FileAnnotation {
	for _, fa := range ca.GetFiles() {
		if fa.GetPath() == path {
			return fa
		}
	}
	return nil
}

func findHunkAnn(fa *adiffv1.FileAnnotation, index int) *adiffv1.HunkAnnotation {
	for _, ha := range fa.GetHunks() {
		if int(ha.GetHunkIndex()) == index {
			return ha
		}
	}
	return nil
}

// diffstat counts added and removed lines across a file's hunks.
func diffstat(f *gitdiff.File) (adds, dels int) {
	for i := range f.Hunks {
		for _, l := range f.Hunks[i].Lines {
			switch l.Origin {
			case '+':
				adds++
			case '-':
				dels++
			}
		}
	}
	return adds, dels
}

// gutterWidth returns the line-number column width for a file, wide enough
// for its largest old or new line number.
func gutterWidth(f *gitdiff.File) int {
	maxNo := 1
	for i := range f.Hunks {
		h := &f.Hunks[i]
		if v := h.OldStart + h.OldLines - 1; v > maxNo {
			maxNo = v
		}
		if v := h.NewStart + h.NewLines - 1; v > maxNo {
			maxNo = v
		}
	}
	if w := len(strconv.Itoa(maxNo)); w > 3 {
		return w
	}
	return 3
}
