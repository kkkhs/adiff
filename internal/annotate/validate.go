package annotate

import (
	"strings"

	"google.golang.org/protobuf/encoding/protojson"

	adiffv1 "github.com/willfindlay/adiff/gen/adiff/v1"
)

// parseWalkthrough parses a backend reply as exactly one Walkthrough JSON
// object via strict protojson (unknown fields rejected). A stray code fence
// around the object is stripped first, per the response contract's escape
// hatch. A parse error here is what triggers the single retry.
func parseWalkthrough(reply string) (*adiffv1.Walkthrough, error) {
	text := stripFence(strings.TrimSpace(reply))
	w := &adiffv1.Walkthrough{}
	if err := protojson.Unmarshal([]byte(text), w); err != nil {
		return nil, err
	}
	return w, nil
}

// stripFence removes one enclosing Markdown code fence (``` or ```json) if
// the reply arrived wrapped in one despite the contract.
func stripFence(text string) string {
	if !strings.HasPrefix(text, "```") {
		return text
	}
	body := text
	if i := strings.IndexByte(body, '\n'); i >= 0 {
		body = body[i+1:]
	} else {
		return text
	}
	body = strings.TrimRight(body, " \t\n")
	if !strings.HasSuffix(body, "```") {
		return text
	}
	body = strings.TrimSuffix(body, "```")
	return strings.TrimSpace(body)
}

// validate enforces the contract's referential rules in place, dropping
// entries that do not match the request and noting each drop on stderr.
// Nothing here can remove a hunk from the rendered output: annotations are
// only ever discarded, never diff content.
func validate(w *adiffv1.Walkthrough, req *adiffv1.AnnotationRequest, opts *Options) {
	commits := make(map[string]*adiffv1.CommitInput, len(req.GetCommits()))
	for _, ci := range req.GetCommits() {
		commits[ci.GetShortSha()] = ci
	}

	kept := w.GetCommits()[:0]
	for _, ca := range w.GetCommits() {
		ci, ok := commits[ca.GetShortSha()]
		if !ok {
			opts.notef("dropping annotation for unknown commit %q", ca.GetShortSha())
			continue
		}
		validateFiles(ca, ci, opts)
		kept = append(kept, ca)
	}
	w.Commits = kept

	if ua := w.GetUnstaged(); ua != nil {
		switch {
		case req.GetUnstaged() == nil:
			opts.notef("dropping unstaged annotation: request has no unstaged section")
			w.Unstaged = nil
		case ua.GetShortSha() != "":
			opts.notef("dropping unstaged annotation with non-empty short_sha %q", ua.GetShortSha())
			w.Unstaged = nil
		default:
			validateFiles(ua, req.GetUnstaged(), opts)
		}
	}
}

func validateFiles(ca *adiffv1.CommitAnnotation, ci *adiffv1.CommitInput, opts *Options) {
	who := ca.GetShortSha()
	if who == "" {
		who = "unstaged"
	}
	files := make(map[string]*adiffv1.FileInput, len(ci.GetFiles()))
	for _, fi := range ci.GetFiles() {
		files[fi.GetPath()] = fi
	}

	kept := ca.GetFiles()[:0]
	for _, fa := range ca.GetFiles() {
		fi, ok := files[fa.GetPath()]
		if !ok {
			opts.notef("dropping annotation for unknown path %q in %s", fa.GetPath(), who)
			continue
		}
		// A SKIP_GENERATED verdict on a file adiff did not itself detect as
		// generated is honored only when Claude says why.
		if fa.GetTreatment() == adiffv1.FileTreatment_FILE_TREATMENT_SKIP_GENERATED &&
			!fi.GetDetectedGenerated() && fa.GetSkipReason() == "" {
			opts.notef("ignoring SKIP_GENERATED without skip_reason on undetected file %q in %s", fa.GetPath(), who)
			fa.Treatment = adiffv1.FileTreatment_FILE_TREATMENT_RENDER
		}
		validateHunks(fa, fi, who, opts)
		kept = append(kept, fa)
	}
	ca.Files = kept
}

func validateHunks(fa *adiffv1.FileAnnotation, fi *adiffv1.FileInput, who string, opts *Options) {
	kept := fa.GetHunks()[:0]
	for _, ha := range fa.GetHunks() {
		idx := int(ha.GetHunkIndex())
		if idx < 0 || idx >= len(fi.GetHunks()) {
			opts.notef("dropping annotation for unknown hunk index %d of %q in %s", idx, fa.GetPath(), who)
			continue
		}
		validateSegments(ha, lineCount(fi.GetHunks()[idx].GetContent()), fa.GetPath(), who, opts)
		kept = append(kept, ha)
	}
	fa.Hunks = kept
}

// validateSegments clamps end_line offsets to the hunk's line count and
// enforces strictly increasing order, dropping segments that violate it. An
// unset end_line is allowed only on the final segment (meaning "to the end").
func validateSegments(ha *adiffv1.HunkAnnotation, lines int, path, who string, opts *Options) {
	prev := int32(0)
	kept := ha.GetSegments()[:0]
	for i, seg := range ha.GetSegments() {
		last := i == len(ha.GetSegments())-1
		if seg.GetEndLine() == 0 {
			if !last {
				opts.notef("dropping non-final segment without end_line on hunk %d of %q in %s", ha.GetHunkIndex(), path, who)
				continue
			}
			kept = append(kept, seg)
			continue
		}
		end := seg.GetEndLine()
		if end > int32(lines) { //nolint:gosec // hunk line counts never approach int32 range
			end = int32(lines) //nolint:gosec // as above
		}
		if end <= prev {
			opts.notef("dropping non-increasing segment (end_line %d after %d) on hunk %d of %q in %s",
				seg.GetEndLine(), prev, ha.GetHunkIndex(), path, who)
			continue
		}
		seg.EndLine = end
		prev = end
		kept = append(kept, seg)
	}
	ha.Segments = kept
}

// lineCount counts the lines of a hunk body, tolerating a missing trailing
// newline.
func lineCount(content string) int {
	if content == "" {
		return 0
	}
	n := strings.Count(content, "\n")
	if !strings.HasSuffix(content, "\n") {
		n++
	}
	return n
}
