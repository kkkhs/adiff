package annotate

import (
	adiffv1 "github.com/willfindlay/adiff/gen/adiff/v1"
	"github.com/willfindlay/adiff/internal/gitdiff"
)

// buildRequest maps the collected gitdiff model onto the proto contract.
// Hunk indexes are slice positions; the unstaged section becomes a
// pseudo-commit with an empty short_sha.
func buildRequest(branch *gitdiff.Branch) *adiffv1.AnnotationRequest {
	req := &adiffv1.AnnotationRequest{
		Branch:  branch.Name,
		BaseRef: branch.BaseRef,
	}
	for _, c := range branch.Commits {
		req.Commits = append(req.Commits, &adiffv1.CommitInput{
			ShortSha: c.ShortSHA,
			Subject:  c.Subject,
			Body:     c.Body,
			Files:    buildFiles(c.Files),
		})
	}
	if len(branch.Unstaged) > 0 {
		req.Unstaged = &adiffv1.CommitInput{Files: buildFiles(branch.Unstaged)}
	}
	return req
}

func buildFiles(files []gitdiff.File) []*adiffv1.FileInput {
	out := make([]*adiffv1.FileInput, 0, len(files))
	for _, f := range files {
		fi := &adiffv1.FileInput{
			Path:              f.Path,
			Status:            fileStatus(f),
			DetectedGenerated: f.Generated,
		}
		for i, h := range f.Hunks {
			fi.Hunks = append(fi.Hunks, &adiffv1.HunkInput{
				Index:   int32(i), //nolint:gosec // hunk counts never approach int32 range
				Header:  h.Header,
				Content: h.Content,
			})
		}
		out = append(out, fi)
	}
	return out
}

// fileStatus maps gitdiff's status-plus-binary-flag model onto the proto
// enum, where binary is a fifth status value.
func fileStatus(f gitdiff.File) adiffv1.FileStatus {
	if f.Binary {
		return adiffv1.FileStatus_FILE_STATUS_BINARY
	}
	switch f.Status {
	case gitdiff.StatusAdded:
		return adiffv1.FileStatus_FILE_STATUS_ADDED
	case gitdiff.StatusDeleted:
		return adiffv1.FileStatus_FILE_STATUS_DELETED
	case gitdiff.StatusRenamed:
		return adiffv1.FileStatus_FILE_STATUS_RENAMED
	case gitdiff.StatusModified:
		return adiffv1.FileStatus_FILE_STATUS_MODIFIED
	default:
		return adiffv1.FileStatus_FILE_STATUS_MODIFIED
	}
}
