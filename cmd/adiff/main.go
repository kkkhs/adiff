// Command adiff renders a branch's changes as an annotated, per-commit walkthrough.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/term"

	adiffv1 "github.com/willfindlay/adiff/gen/adiff/v1"
	"github.com/willfindlay/adiff/internal/annotate"
	"github.com/willfindlay/adiff/internal/gitdiff"
	"github.com/willfindlay/adiff/internal/render"
)

type options struct {
	baseRef  string
	annotate string
	model    string
	color    string
	noPager  bool
	refresh  bool
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("adiff", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "usage: adiff [flags] [<base-ref>]\n\n")
		fmt.Fprintf(fs.Output(), "Render the current branch against its merge base as an annotated walkthrough.\n\n")
		fs.PrintDefaults()
	}

	var opts options
	fs.StringVar(&opts.annotate, "annotate", "auto", "annotate via Claude: auto, always, or never")
	fs.StringVar(&opts.model, "model", "", "model to pass through to claude --model")
	fs.StringVar(&opts.color, "color", "auto", "colorize output: auto, always, or never")
	fs.BoolVar(&opts.noPager, "no-pager", false, "do not pipe output through a pager")
	fs.BoolVar(&opts.refresh, "refresh", false, "re-annotate even when a cached walkthrough exists")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch fs.NArg() {
	case 0:
	case 1:
		opts.baseRef = fs.Arg(0)
	default:
		fmt.Fprintln(os.Stderr, "adiff: at most one base ref argument is allowed")
		fs.Usage()
		return 2
	}

	colorMode, err := render.ParseColorMode(opts.color)
	if err != nil {
		fmt.Fprintf(os.Stderr, "adiff: %v\n", err)
		return 2
	}
	switch opts.annotate {
	case "auto", "always", "never":
	default:
		fmt.Fprintf(os.Stderr, "adiff: invalid annotate mode %q (want auto, always, or never)\n", opts.annotate)
		return 2
	}

	branch, err := gitdiff.Collect("", opts.baseRef)
	if err != nil {
		fmt.Fprintf(os.Stderr, "adiff: %v\n", err)
		return 1
	}
	if len(branch.Commits) == 0 && len(branch.Unstaged) == 0 {
		fmt.Fprintf(os.Stderr, "adiff: nothing to show: no commits ahead of %s and no uncommitted changes\n", branch.BaseRef)
		return 1
	}

	wt, attempted := runAnnotation(branch, opts)

	ropts := render.Options{Color: colorMode, NoPager: opts.noPager}
	out, err := render.Output(ropts)
	if err != nil {
		// Output already fell back to stdout; note the failed pager and keep going.
		fmt.Fprintf(os.Stderr, "adiff: %v; writing to stdout\n", err)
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
		fmt.Fprintf(os.Stderr, "adiff: writing output: %v\n", werr)
		return 1
	}
	if cerr != nil && !errors.Is(cerr, syscall.EPIPE) {
		fmt.Fprintf(os.Stderr, "adiff: %v\n", cerr)
		return 1
	}
	return 0
}

// runAnnotation decides whether to call Claude and does so. attempted reports
// whether an annotation run actually happened, so the caller can distinguish
// "skipped on purpose" (no banner) from "attempted and failed" (banner).
func runAnnotation(branch *gitdiff.Branch, opts options) (wt *adiffv1.Walkthrough, attempted bool) {
	switch opts.annotate {
	case "never":
		return nil, false
	case "auto":
		if !stdoutIsTerminal() {
			fmt.Fprintln(os.Stderr, "adiff: stdout is not a terminal; skipping annotation (pass --annotate=always to force)")
			return nil, false
		}
	}
	wt, err := annotate.Run(context.Background(), branch, annotate.Options{
		Model:   opts.model,
		Refresh: opts.refresh,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "adiff: annotation failed: %v\n", err)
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
