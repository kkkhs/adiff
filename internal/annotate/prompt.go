package annotate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	protolib "google.golang.org/protobuf/proto"

	adiffv1 "github.com/willfindlay/adiff/gen/adiff/v1"
	"github.com/willfindlay/adiff/proto"
)

// promptKind selects the task-specific instruction in the prompt.
type promptKind int

const (
	// kindFull asks for the complete walkthrough of the whole request.
	kindFull promptKind = iota
	// kindCommit asks for the annotation of the request's single commit
	// (or the pseudo-commit for changes outside any commit).
	kindCommit
	// kindOverview asks only for the branch-level overview paragraph; the
	// request carries commit metadata without hunk content.
	kindOverview
)

// editorialRules is the editorial-voice section of the prompt, carried over
// verbatim in spirit from PLAN.md's "Editorial voice" requirements.
const editorialRules = `Editorial rules:
- Annotations describe and connect; they never judge. Say what the hunk does,
  why it is necessary, and what other hunks or commits it relates to, naming
  them by file path or short SHA, both forward and backward.
- Trivial hunks get one short sentence.
- Each commit gets an intent paragraph drawn from its message and diff,
  placing it in the arc of the branch.
- If a commit message claims something its diff does not do, or the diff does
  something the message does not mention, note the disagreement plainly in
  that commit's discrepancy field; leave it empty when message and diff agree.
- A branch-level overview paragraph opens the walkthrough.`

// responseContract is the reply-shape section of the prompt.
const responseContract = `Reply with exactly one JSON object valid as adiff.v1.Walkthrough, no prose,
no code fences. Use protojson field names (lowerCamelCase: "shortSha",
"hunkIndex", "endLine"). Unknown fields are rejected. Segment end_line
offsets are 1-based line numbers into the hunk body and must be strictly
increasing; the last segment may omit end_line.`

// buildPrompt assembles the full prompt: role preamble, editorial rules, the
// task instruction for kind, the protojson request, the response contract,
// and the .proto schema text.
func buildPrompt(kind promptKind, req *adiffv1.AnnotationRequest) (string, error) {
	reqJSON, err := stableJSON(req)
	if err != nil {
		return "", fmt.Errorf("marshaling annotation request: %w", err)
	}

	var b strings.Builder
	b.WriteString("You are the annotation engine for adiff, a CLI that renders a git branch's\n")
	b.WriteString("changes as an annotated per-commit walkthrough in the terminal. You supply\n")
	b.WriteString("editorial metadata only; adiff renders the diff itself and nothing you send\n")
	b.WriteString("can add, remove, or alter diff content.\n\n")
	b.WriteString(editorialRules)
	b.WriteString("\n\n")

	switch kind {
	case kindCommit:
		b.WriteString("The request below contains a single commit of a larger branch, or the\n")
		b.WriteString("pseudo-commit whose shortSha is \"\": changes that belong to no commit,\n")
		b.WriteString("either uncommitted work or a patch read from standard input. Annotate\n")
		b.WriteString("that section only; the overview field will be ignored.\n\n")
	case kindOverview:
		b.WriteString("The request below lists the branch's commits with messages only, no diff\n")
		b.WriteString("content. Reply with a Walkthrough whose overview field holds the\n")
		b.WriteString("branch-level opening paragraph; leave commits and unstaged empty.\n\n")
	case kindFull:
		b.WriteString("Annotate the entire branch below.\n\n")
	}

	b.WriteString("The AnnotationRequest (protojson):\n")
	b.Write(reqJSON)
	b.WriteString("\n\n")
	b.WriteString(responseContract)
	b.WriteString("\n\nSchema reference (adiff/v1/annotations.proto):\n")
	b.WriteString(proto.AnnotationsProto)
	return b.String(), nil
}

// buildRepairPrompt assembles the cheap retry prompt for a reply that failed
// strict parsing. The diff did not change and the editorial work is already
// done, only the serialization is broken, so the prompt carries just the
// broken reply verbatim, the parse error, the response contract, and the
// schema: no AnnotationRequest and no diff content. The retry's input cost
// is then the reply plus the schema instead of the whole diff.
func buildRepairPrompt(brokenReply, parseErr string) string {
	var b strings.Builder
	b.WriteString("You are the annotation engine for adiff. You already produced the\n")
	b.WriteString("annotations for this request, but your previous reply did not parse as a\n")
	b.WriteString("single adiff.v1.Walkthrough JSON object.\n\n")
	b.WriteString("Your previous reply, verbatim, between the markers:\n")
	b.WriteString("--- BEGIN BROKEN REPLY ---\n")
	b.WriteString(brokenReply)
	b.WriteString("\n--- END BROKEN REPLY ---\n\n")
	b.WriteString("It was rejected with this parse error:\n")
	b.WriteString(parseErr)
	b.WriteString("\n\nReturn the same annotations as one corrected JSON object, fixing only the\n")
	b.WriteString("serialization. Do not invent new content; do not add, remove, or reword\n")
	b.WriteString("any annotation.\n\n")
	b.WriteString(responseContract)
	b.WriteString("\n\nSchema reference (adiff/v1/annotations.proto):\n")
	b.WriteString(proto.AnnotationsProto)
	return b.String()
}

// stableJSON renders a message with protojson and compacts the result.
// protojson deliberately randomizes its whitespace between runs, so the raw
// output is unusable for hashing; compaction makes it deterministic.
func stableJSON(m protolib.Message) ([]byte, error) {
	raw, err := protojson.Marshal(m)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Grow(len(raw))
	if err := json.Compact(&buf, raw); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
