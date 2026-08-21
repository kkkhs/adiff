// Command adiff renders a branch's changes as an annotated, per-commit walkthrough.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/term"

	adiffv1 "github.com/willfindlay/adiff/gen/adiff/v1"
	"github.com/willfindlay/adiff/internal/annotate"
	"github.com/willfindlay/adiff/internal/gitdiff"
	"github.com/willfindlay/adiff/internal/pr"
	"github.com/willfindlay/adiff/internal/render"
)

type options struct {
	baseRef  string
	headRef  string // non-empty means range mode (baseRef..headRef)
	prNumber int    // > 0 means pr mode
	annotate string
	model    string
	color    string
	noPager  bool
	refresh  bool
	jobs     int
	version  bool
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("adiff", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "usage: adiff [flags] [<base-ref>]\n")
		fmt.Fprintf(fs.Output(), "       adiff [flags] <a>..<b>\n")
		fmt.Fprintf(fs.Output(), "       adiff [flags] pr <number>\n\n")
		fmt.Fprintf(fs.Output(), "Render the current branch against its merge base as an annotated walkthrough,\n")
		fmt.Fprintf(fs.Output(), "an explicit commit range (head b against merge-base(a, b)), or a GitHub pull\n")
		fmt.Fprintf(fs.Output(), "request resolved via gh.\n\n")
		fs.PrintDefaults()
	}

	var opts options
	fs.StringVar(&opts.annotate, "annotate", "auto", "annotate via Claude: auto, always, or never")
	fs.StringVar(&opts.model, "model", "", "model to pass through to claude --model (default $ADIFF_MODEL)")
	fs.StringVar(&opts.color, "color", "auto", "colorize output: auto, always, or never")
	fs.BoolVar(&opts.noPager, "no-pager", false, "do not pipe output through a pager")
	fs.BoolVar(&opts.refresh, "refresh", false, "re-annotate even when a cached walkthrough exists")
	fs.IntVar(&opts.jobs, "jobs", 0, "concurrent annotation requests in per-commit mode (default 4)")
	fs.BoolVar(&opts.version, "version", false, "print version information and exit")

	fs.SetOutput(stderr)

	pos, ok := parseInterleaved(fs, args)
	if !ok {
		return 2
	}
	if opts.version {
		fmt.Fprintln(stdout, versionLine())
		return 0
	}
	if code := applyPositionals(fs, &opts, stderr, pos); code != 0 {
		return code
	}
	if opts.model == "" {
		opts.model = os.Getenv("ADIFF_MODEL")
	}

	colorMode, err := render.ParseColorMode(opts.color)
	if err != nil {
		fmt.Fprintf(stderr, "adiff: %v\n", err)
		return 2
	}
	switch opts.annotate {
	case "auto", "always", "never":
	default:
		fmt.Fprintf(stderr, "adiff: invalid annotate mode %q (want auto, always, or never)\n", opts.annotate)
		return 2
	}
	if opts.jobs < 0 {
		fmt.Fprintf(stderr, "adiff: invalid --jobs value %d (want zero or a positive count)\n", opts.jobs)
		return 2
	}

	var branch *gitdiff.Branch
	if opts.prNumber > 0 {
		var cleanup func()
		branch, cleanup, err = pr.Collect("", opts.prNumber, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "adiff: %v\n", err)
			return 1
		}
		defer cleanup()
		if len(branch.Commits) == 0 {
			fmt.Fprintf(stderr, "adiff: nothing to show: PR #%d has no commits beyond %s\n", opts.prNumber, branch.BaseRef)
			return 1
		}
	} else if opts.headRef != "" {
		branch, err = gitdiff.CollectRange("", opts.baseRef, opts.headRef)
		if err != nil {
			fmt.Fprintf(stderr, "adiff: %v\n", err)
			return 1
		}
		if len(branch.Commits) == 0 {
			fmt.Fprintf(stderr, "adiff: nothing to show: %s has no commits beyond merge-base with %s\n", opts.headRef, opts.baseRef)
			return 1
		}
	} else {
		branch, err = gitdiff.Collect("", opts.baseRef)
		if err != nil {
			fmt.Fprintf(stderr, "adiff: %v\n", err)
			return 1
		}
		if len(branch.Commits) == 0 && len(branch.Unstaged) == 0 {
			fmt.Fprintf(stderr, "adiff: nothing to show: no commits ahead of %s and no uncommitted changes\n", branch.BaseRef)
			return 1
		}
	}

	wt, attempted := runAnnotation(branch, opts, stderr)

	ropts := render.Options{Color: colorMode, NoPager: opts.noPager}
	out, err := render.Output(stdout, ropts)
	if err != nil {
		// Output already fell back to stdout; note the failed pager and keep going.
		fmt.Fprintf(stderr, "adiff: %v; writing to stdout\n", err)
	}

	if attempted && wt == nil {
		banner := "WARNING: annotation failed; the diff below is complete but unannotated."
		if colorOn(colorMode) {
			banner = "\x1b[1;33m" + banner + "\x1b[0m"
		}
		fmt.Fprintf(out, "%s\n", banner)
	}

	werr := render.Write(out, branch, wt, ropts)
	cerr := out.Close()
	// The user quitting the pager breaks the pipe mid-write; that is a normal
	// way for a run to end, not an error.
	if werr != nil && !errors.Is(werr, syscall.EPIPE) {
		fmt.Fprintf(stderr, "adiff: writing output: %v\n", werr)
		return 1
	}
	if cerr != nil && !errors.Is(cerr, syscall.EPIPE) {
		fmt.Fprintf(stderr, "adiff: %v\n", cerr)
		return 1
	}
	return 0
}

// parseInterleaved parses flags allowing them to appear after positional
// arguments (stdlib flag stops at the first non-flag): whenever parsing halts
// at a positional, the positional is consumed and parsing resumes on the
// remainder, so `adiff pr 7 --no-pager` works the same as
// `adiff --no-pager pr 7`.
func parseInterleaved(fs *flag.FlagSet, args []string) (positionals []string, ok bool) {
	if err := fs.Parse(args); err != nil {
		return nil, false
	}
	rest := fs.Args()
	for len(rest) > 0 {
		positionals = append(positionals, rest[0])
		if err := fs.Parse(rest[1:]); err != nil {
			return nil, false
		}
		rest = fs.Args()
	}
	return positionals, true
}

// applyPositionals interprets the positional arguments: nothing, one base
// ref, a two-dot commit range, or the `pr <number>` form. Returns 0 to
// proceed or the exit code for a usage error.
func applyPositionals(fs *flag.FlagSet, opts *options, stderr io.Writer, pos []string) int {
	usageErr := func(format string, args ...any) int {
		fmt.Fprintf(stderr, "adiff: "+format+"\n", args...)
		fs.Usage()
		return 2
	}
	if len(pos) > 0 && pos[0] == "pr" {
		if len(pos) != 2 {
			return usageErr("pr mode takes exactly one pull request number")
		}
		n, err := strconv.Atoi(pos[1])
		if err != nil || n <= 0 {
			return usageErr("invalid pull request number %q (want a positive integer)", pos[1])
		}
		opts.prNumber = n
		return 0
	}
	switch len(pos) {
	case 0:
	case 1:
		if !strings.Contains(pos[0], "..") {
			opts.baseRef = pos[0]
			break
		}
		if strings.Contains(pos[0], "...") {
			return usageErr("three-dot ranges are not supported; use a..b (two dots)")
		}
		a, b, _ := strings.Cut(pos[0], "..")
		if a == "" || b == "" {
			return usageErr("range %q must name both sides as <a>..<b>", pos[0])
		}
		opts.baseRef, opts.headRef = a, b
	default:
		return usageErr("at most one base ref argument is allowed")
	}
	return 0
}

// runAnnotation decides whether to call Claude and does so. attempted reports
// whether an annotation run actually happened, so the caller can distinguish
// "skipped on purpose" (no banner) from "attempted and failed" (banner).
func runAnnotation(branch *gitdiff.Branch, opts options, stderr io.Writer) (wt *adiffv1.Walkthrough, attempted bool) {
	switch opts.annotate {
	case "never":
		return nil, false
	case "auto":
		if !stdoutIsTerminal() {
			fmt.Fprintln(stderr, "adiff: stdout is not a terminal; skipping annotation (pass --annotate=always to force)")
			return nil, false
		}
	}
	wt, err := annotate.Run(context.Background(), branch, annotate.Options{
		Model:   opts.model,
		Refresh: opts.refresh,
		Jobs:    opts.jobs,
	})
	if err != nil {
		fmt.Fprintf(stderr, "adiff: annotation failed: %v\n", err)
		return nil, true
	}
	return wt, true
}

// colorOn resolves the color mode the same way render does, so the warning
// banner matches the walkthrough beneath it.
func colorOn(mode render.ColorMode) bool {
	switch mode {
	case render.ColorAlways:
		return true
	case render.ColorNever:
		return false
	default:
		return stdoutIsTerminal()
	}
}

func stdoutIsTerminal() bool {
	return term.IsTerminal(int(os.Stdout.Fd()))
}

// versionLine builds a single-line version string from the embedded build
// info: the module version when the binary was installed from a tagged
// release (falling back to "(devel)"), plus the VCS revision and commit time
// when the build recorded them.
func versionLine() string {
	version := "(devel)"
	var revision, when string
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := bi.Main.Version; v != "" {
			version = v
		}
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				revision = s.Value
				if len(revision) > 12 {
					revision = revision[:12]
				}
			case "vcs.time":
				when = s.Value
			}
		}
	}
	line := "adiff " + version
	if revision != "" {
		line += " (" + revision
		if when != "" {
			line += ", " + when
		}
		line += ")"
	}
	return line
}
