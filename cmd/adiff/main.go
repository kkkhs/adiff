// Command adiff renders a branch's changes as an annotated, per-commit walkthrough.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/pflag"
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
	stdin    bool   // the `-` argument: read a diff from standard input
	diff     gitdiff.DiffOptions
	annotate string
	// annotateLast names whichever of --annotate and --ai appeared last on
	// the command line, or "" when neither did.
	annotateLast string
	ai           bool
	backend      string
	model        string
	color        string
	noPager      bool
	refresh      bool
	jobs         int
	version      bool
}

// usageError is a bad command line: run reports it as "adiff: <msg>" above
// the usage block and exits 2.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	opts, err := parseOptions(args, stderr)
	if err != nil {
		if errors.Is(err, pflag.ErrHelp) {
			return 0 // pflag already printed the usage block
		}
		fmt.Fprintf(stderr, "adiff: %v\n", err)
		printUsage(stderr)
		return 2
	}
	if opts.version {
		fmt.Fprintln(stdout, versionLine())
		return 0
	}
	if opts.model == "" {
		opts.model = os.Getenv("ADIFF_MODEL")
	}
	opts.backend, err = resolveBackend(opts.backend, os.Getenv("ADIFF_BACKEND"))
	if err != nil {
		fmt.Fprintf(stderr, "adiff: %v\n", err)
		return 2
	}

	colorMode, err := render.ParseColorMode(opts.color)
	if err != nil {
		fmt.Fprintf(stderr, "adiff: %v\n", err)
		return 2
	}
	opts.annotate, err = resolveAnnotate(opts.annotate, opts.annotateLast, os.Getenv("ADIFF_ANNOTATE"))
	if err != nil {
		fmt.Fprintf(stderr, "adiff: %v\n", err)
		return 2
	}
	if opts.annotate == "" {
		// Ref-based modes are a deliberate act performed once per branch,
		// where the walkthrough is the point. Standard input sits behind
		// `git config core.pager 'adiff -'` and fires on every git diff
		// typed, so it stays quiet until asked.
		opts.annotate = "auto"
		if opts.stdin {
			opts.annotate = "never"
		}
	}
	var branch *gitdiff.Branch
	if opts.stdin {
		branch, err = gitdiff.ParseStream(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "adiff: %v\n", err)
			return 1
		}
		if len(branch.Commits) == 0 && len(branch.Unstaged) == 0 {
			fmt.Fprintln(stderr, "adiff: nothing to show: no diff on standard input "+
				"(expected `git diff` or `git log -p` output)")
			return 1
		}
	} else if opts.prNumber > 0 {
		var cleanup func()
		branch, cleanup, err = pr.Collect("", opts.prNumber, stderr, opts.diff)
		if err != nil {
			fmt.Fprintf(stderr, "adiff: %v\n", err)
			return 1
		}
		defer cleanup()
		if len(branch.Commits) == 0 {
			return nothingToShow(stderr, opts, "PR #%d has no commits beyond %s", opts.prNumber, branch.BaseRef)
		}
	} else if opts.headRef != "" {
		branch, err = gitdiff.CollectRange("", opts.baseRef, opts.headRef, opts.diff)
		if err != nil {
			fmt.Fprintf(stderr, "adiff: %v\n", err)
			return 1
		}
		if len(branch.Commits) == 0 {
			return nothingToShow(stderr, opts, "%s has no commits beyond merge-base with %s", opts.headRef, opts.baseRef)
		}
	} else {
		branch, err = gitdiff.Collect("", opts.baseRef, opts.diff)
		if err != nil {
			fmt.Fprintf(stderr, "adiff: %v\n", err)
			return 1
		}
		if len(branch.Commits) == 0 && len(branch.Unstaged) == 0 {
			return nothingToShow(stderr, opts, "no commits ahead of %s and no uncommitted changes", branch.BaseRef)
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

// parseOptions parses the command line into options without touching git,
// the network, or the process environment beyond flag values. A bad command
// line comes back as an error: pflag.ErrHelp when help was requested (pflag
// has already printed the usage block), otherwise a *usageError.
func parseOptions(args []string, stderr io.Writer) (options, error) {
	var opts options
	fs := newFlagSet(&opts)
	fs.SetOutput(stderr)
	fs.Usage = func() { writeUsage(stderr, fs) }

	// ParseAll reports flags in encounter order, which is how --ai and
	// --annotate resolve last-wins against each other.
	err := fs.ParseAll(args, func(f *pflag.Flag, value string) error {
		switch f.Name {
		case "annotate":
			opts.annotateLast = "annotate"
		case "ai":
			if on, perr := strconv.ParseBool(value); perr == nil && on {
				opts.annotateLast = "ai"
			}
		}
		return fs.Set(f.Name, value)
	})
	if err != nil {
		if errors.Is(err, pflag.ErrHelp) {
			return options{}, err
		}
		// pflag rejects single-dash long flags that stdlib flag accepted.
		if long := singleDashLong(fs, args); long != "" {
			return options{}, usagef("%v (write %s with two dashes)", err, long)
		}
		return options{}, usagef("%v", err)
	}

	// Everything after a "--" is a pathspec; everything before it is a
	// mode argument. A negative ArgsLenAtDash means no "--" appeared.
	rest := fs.Args()
	pos := rest
	if n := fs.ArgsLenAtDash(); n >= 0 {
		pos, opts.diff.Pathspecs = rest[:n], rest[n:]
	}
	// --unified registers with git's own default so --help reads right, but
	// only an explicit flag propagates: otherwise a configured diff.context
	// would be overridden by a value the user never chose.
	opts.diff.UnifiedSet = fs.Changed("unified")
	if !opts.diff.UnifiedSet {
		opts.diff.Unified = 0
	}
	if opts.diff.UnifiedSet && opts.diff.Unified < 0 {
		return options{}, usagef("invalid -U value %d (want zero or a positive count)", opts.diff.Unified)
	}
	if err := applyPositionals(&opts, pos); err != nil {
		return options{}, err
	}
	if opts.jobs < 0 {
		return options{}, usagef("invalid --jobs value %d (want zero or a positive count)", opts.jobs)
	}
	if opts.stdin {
		if opts.diff.FiltersContent() || opts.diff.UnifiedSet {
			return options{}, usagef("- reads a diff from standard input, so git diff options do not apply")
		}
	}
	return opts, nil
}

// newFlagSet registers adiff's flags against opts. Registration order is the
// help order, which reads better here than pflag's alphabetical default.
func newFlagSet(opts *options) *pflag.FlagSet {
	fs := pflag.NewFlagSet("adiff", pflag.ContinueOnError)
	fs.SortFlags = false
	fs.StringVar(&opts.annotate, "annotate", "auto", "annotate through the selected backend: auto, always, or never (default $ADIFF_ANNOTATE)")
	fs.BoolVar(&opts.ai, "ai", false, "shorthand for --annotate=always")
	fs.StringVar(&opts.backend, "backend", "", "annotation backend to use (default $ADIFF_BACKEND or claude)")
	fs.StringVar(&opts.model, "model", "", "model to pass through to the annotation backend (default $ADIFF_MODEL)")
	fs.StringVar(&opts.color, "color", "auto", "colorize output: auto, always, or never")
	fs.BoolVar(&opts.noPager, "no-pager", false, "do not pipe output through a pager")
	fs.BoolVar(&opts.refresh, "refresh", false, "re-annotate even when a cached walkthrough exists")
	fs.IntVar(&opts.jobs, "jobs", 0, "concurrent annotation requests in per-commit mode (default 4)")
	fs.BoolVar(&opts.version, "version", false, "print version information and exit")
	fs.IntVarP(&opts.diff.Unified, "unified", "U", 3, "lines of context in each hunk")
	fs.BoolVarP(&opts.diff.IgnoreAllSpace, "ignore-all-space", "w", false, "ignore whitespace when comparing lines")
	fs.BoolVarP(&opts.diff.IgnoreSpaceChange, "ignore-space-change", "b", false, "ignore changes in the amount of whitespace")
	fs.BoolVar(&opts.diff.IgnoreBlankLines, "ignore-blank-lines", false, "ignore changes whose lines are all blank")
	return fs
}

// writeUsage prints the usage block and the flag list to w.
func writeUsage(w io.Writer, fs *pflag.FlagSet) {
	fmt.Fprintf(w, "usage: adiff [flags] [<base-ref>] [-- <pathspec>...]\n")
	fmt.Fprintf(w, "       adiff [flags] <a>..<b> [-- <pathspec>...]\n")
	fmt.Fprintf(w, "       adiff [flags] pr <number> [-- <pathspec>...]\n")
	fmt.Fprintf(w, "       adiff [flags] -\n\n")
	fmt.Fprintf(w, "Render the current branch against its merge base as an annotated walkthrough,\n")
	fmt.Fprintf(w, "an explicit commit range (head b against merge-base(a, b)), a GitHub pull\n")
	fmt.Fprintf(w, "request resolved via gh, or a diff read from standard input. Standard input\n")
	fmt.Fprintf(w, "does not annotate unless asked; every other mode does when stdout is a\n")
	fmt.Fprintf(w, "terminal.\n\n")
	fs.SetOutput(w)
	fs.PrintDefaults()
}

// printUsage writes the usage block for a caller that has no flag set of its
// own, building a throwaway one so the flag list lives in one place.
func printUsage(w io.Writer) {
	var opts options
	writeUsage(w, newFlagSet(&opts))
}

// singleDashLong reports the two-dash spelling of a single-dash long flag in
// args, e.g. "--annotate" for "-annotate=never". stdlib flag accepted that
// form and pflag reads it as a cluster of shorthands, so the parse error it
// produces names a letter rather than the flag the user meant. Arguments
// after "--" are pathspecs and are left alone.
func singleDashLong(fs *pflag.FlagSet, args []string) string {
	for _, a := range args {
		if a == "--" {
			return ""
		}
		if len(a) < 3 || !strings.HasPrefix(a, "-") || strings.HasPrefix(a, "--") {
			continue
		}
		name, _, _ := strings.Cut(a[1:], "=")
		if fs.Lookup(name) != nil {
			return "--" + name
		}
	}
	return ""
}

// applyPositionals interprets the mode arguments: nothing, a bare "-" for
// standard input, one base ref, a two-dot commit range, or the `pr <number>`
// form.
func applyPositionals(opts *options, pos []string) error {
	for _, p := range pos {
		if p != "-" {
			continue
		}
		if len(pos) > 1 || len(opts.diff.Pathspecs) > 0 {
			return usagef("- reads a diff from standard input and takes no other arguments")
		}
		opts.stdin = true
		return nil
	}
	if len(pos) > 0 && pos[0] == "pr" {
		if len(pos) != 2 {
			return usagef("pr mode takes exactly one pull request number")
		}
		n, err := strconv.Atoi(pos[1])
		if err != nil || n <= 0 {
			return usagef("invalid pull request number %q (want a positive integer)", pos[1])
		}
		opts.prNumber = n
		return nil
	}
	switch len(pos) {
	case 0:
	case 1:
		if !strings.Contains(pos[0], "..") {
			opts.baseRef = pos[0]
			break
		}
		if strings.Contains(pos[0], "...") {
			return usagef("three-dot ranges are not supported; use a..b (two dots)")
		}
		a, b, _ := strings.Cut(pos[0], "..")
		if a == "" || b == "" {
			return usagef("range %q must name both sides as <a>..<b>", pos[0])
		}
		opts.baseRef, opts.headRef = a, b
	default:
		return usagef("at most one base ref argument is allowed")
	}
	return nil
}

// resolveAnnotate picks the annotation mode from the flags and the
// environment: whichever of --annotate and --ai came last wins, an explicit
// flag beats $ADIFF_ANNOTATE, and the result is "" when neither named a mode,
// leaving the choice to the invocation mode. last is what distinguishes an
// explicit --annotate=auto from an unset flag.
func resolveAnnotate(annotateFlag, last, env string) (string, error) {
	switch last {
	case "ai":
		return "always", nil
	case "annotate":
		return validAnnotate(annotateFlag, "--annotate value")
	}
	if env != "" {
		return validAnnotate(env, "$ADIFF_ANNOTATE value")
	}
	return "", nil
}

// resolveBackend picks the annotation backend from the flag, environment, or
// the built-in default.
func resolveBackend(flag, env string) (string, error) {
	backend := flag
	who := "--backend value"
	if backend == "" {
		backend = env
		who = "$ADIFF_BACKEND value"
	}
	if backend == "" {
		return annotate.DefaultBackend, nil
	}
	if !annotate.IsSupportedBackend(backend) {
		return "", fmt.Errorf("invalid %s %q (want one of: %s)", who, backend, strings.Join(annotate.SupportedBackends(), ", "))
	}
	return backend, nil
}

// validAnnotate accepts the three modes and names who supplied a bad one.
func validAnnotate(mode, who string) (string, error) {
	switch mode {
	case "auto", "always", "never":
		return mode, nil
	}
	return "", fmt.Errorf("invalid %s %q (want auto, always, or never)", who, mode)
}

// nothingToShow reports an empty result on stderr and returns adiff's exit
// code for it. Pathspecs and the whitespace options can empty a result that
// would otherwise render, so the message names them when one is in play.
func nothingToShow(stderr io.Writer, opts options, format string, args ...any) int {
	msg := fmt.Sprintf(format, args...)
	if opts.diff.FiltersContent() {
		msg += " matching the given filters"
	}
	fmt.Fprintf(stderr, "adiff: nothing to show: %s\n", msg)
	return 1
}

// runAnnotation decides whether to call the annotation backend. attempted
// reports whether an annotation run actually happened, so the caller can distinguish
// "skipped on purpose" (no banner) from "attempted and failed" (banner).
func runAnnotation(branch *gitdiff.Branch, opts options, stderr io.Writer) (wt *adiffv1.Walkthrough, attempted bool) {
	switch opts.annotate {
	case "never":
		return nil, false
	case "auto":
		if !stdoutIsTerminal() {
			fmt.Fprintln(stderr, "adiff: stdout is not a terminal; skipping annotation (pass --ai or --annotate=always to force)")
			return nil, false
		}
	}
	wt, err := annotate.Run(context.Background(), branch, annotate.Options{
		BackendName: opts.backend,
		Model:       opts.model,
		Refresh:     opts.refresh,
		Jobs:        opts.jobs,
		Stderr:      stderr,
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
