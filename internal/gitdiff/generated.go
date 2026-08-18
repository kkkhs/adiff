package gitdiff

import (
	"path"
	"strings"
)

// lockfileNames are well-known machine-written lockfiles, matched by base name.
var lockfileNames = map[string]bool{
	"package-lock.json":   true,
	"yarn.lock":           true,
	"pnpm-lock.yaml":      true,
	"bun.lock":            true,
	"bun.lockb":           true,
	"npm-shrinkwrap.json": true,
	"Cargo.lock":          true,
	"go.sum":              true,
	"poetry.lock":         true,
	"uv.lock":             true,
	"Pipfile.lock":        true,
	"composer.lock":       true,
	"Gemfile.lock":        true,
	"packages.lock.json":  true,
	"flake.lock":          true,
	"gradle.lockfile":     true,
	"Podfile.lock":        true,
}

// vendorDirs are path segments that mark vendored trees.
var vendorDirs = map[string]bool{
	"vendor":       true,
	"vendored":     true,
	"node_modules": true,
	"third_party":  true,
	"thirdparty":   true,
}

// detectGenerated deterministically classifies a file as generated and
// records the reason: well-known lockfile names, vendored path segments, or
// generated-code markers in the content visible in the diff.
func detectGenerated(f *File) {
	if lockfileNames[path.Base(f.Path)] {
		f.Generated = true
		f.GeneratedReason = "lockfile (" + path.Base(f.Path) + ")"
		return
	}
	for _, seg := range strings.Split(path.Dir(f.Path), "/") {
		if vendorDirs[seg] {
			f.Generated = true
			f.GeneratedReason = "vendored path (" + seg + "/)"
			return
		}
	}
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			if l.Origin == '-' || l.Origin == '\\' {
				continue
			}
			if strings.Contains(l.Content, "DO NOT EDIT") && strings.Contains(l.Content, "Code generated") {
				f.Generated = true
				f.GeneratedReason = `generated-code marker ("Code generated ... DO NOT EDIT")`
				return
			}
			if strings.Contains(l.Content, "@generated") {
				f.Generated = true
				f.GeneratedReason = `generated-code marker ("@generated")`
				return
			}
		}
	}
}
