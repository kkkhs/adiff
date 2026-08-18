// Package proto embeds the adiff.v1 schema source so internal/annotate can
// include it in prompts as the API reference shown to Claude.
package proto

import _ "embed"

// AnnotationsProto is the verbatim text of adiff/v1/annotations.proto.
//
//go:embed adiff/v1/annotations.proto
var AnnotationsProto string
