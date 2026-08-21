package render

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/term"
)

// defaultPager mirrors git's convention: -R passes color through, -F quits
// when the output fits one screen, -X skips the alternate screen.
const defaultPager = "less -RFX"

// Output returns the writer Write should render to. When the process's
// stdout is a terminal and paging is enabled it spawns the user's pager
// ($ADIFF_PAGER, then $PAGER, then "less -RFX"; an empty value or "cat"
// disables paging) and feeds it; otherwise it returns stdout itself. The
// returned WriteCloser must be closed to flush and reap the pager.
//
// Output always returns a usable writer. A non-nil error means the pager
// could not be started and output goes straight to stdout; callers may note
// the error and keep rendering.
func Output(stdout io.Writer, opts Options) (io.WriteCloser, error) {
	if opts.NoPager || !stdoutIsTerminal() {
		return nopCloser{stdout}, nil
	}
	pager, ok := os.LookupEnv("ADIFF_PAGER")
	if !ok {
		pager, ok = os.LookupEnv("PAGER")
	}
	if !ok {
		pager = defaultPager
	}
	if strings.TrimSpace(pager) == "" || pager == "cat" {
		return nopCloser{stdout}, nil
	}
	cmd := exec.Command("sh", "-c", pager)
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nopCloser{stdout}, fmt.Errorf("pager %q: %w", pager, err)
	}
	if err := cmd.Start(); err != nil {
		return nopCloser{stdout}, fmt.Errorf("pager %q: %w", pager, err)
	}
	return &pagerCloser{stdin: stdin, cmd: cmd}, nil
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

type pagerCloser struct {
	stdin io.WriteCloser
	cmd   *exec.Cmd
}

func (p *pagerCloser) Write(b []byte) (int, error) { return p.stdin.Write(b) }

func (p *pagerCloser) Close() error {
	if err := p.stdin.Close(); err != nil {
		_ = p.cmd.Wait()
		return err
	}
	return p.cmd.Wait()
}

func stdoutIsTerminal() bool {
	return term.IsTerminal(int(os.Stdout.Fd()))
}

// colorEnabled resolves the color mode; auto means "stdout is a terminal".
func (o Options) colorEnabled() bool {
	switch o.Color {
	case ColorAlways:
		return true
	case ColorNever:
		return false
	default:
		return stdoutIsTerminal()
	}
}

// resolvedWidth returns the wrapping width: the override if set, else the
// terminal width, else 80.
func (o Options) resolvedWidth() int {
	if o.Width > 0 {
		return o.Width
	}
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
		return w
	}
	return 80
}
