// Command adiff renders a branch's changes as an annotated, per-commit walkthrough.
package main

import (
	"flag"
	"fmt"
	"os"
)

type options struct {
	baseRef  string
	annotate string
	model    string
	color    string
	noPager  bool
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

	fmt.Fprintln(os.Stderr, "adiff: not implemented yet")
	return 1
}
