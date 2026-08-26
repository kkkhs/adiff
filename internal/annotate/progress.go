package annotate

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/term"
)

// spinnerInterval is how often the animated spinner redraws.
const spinnerInterval = 100 * time.Millisecond

// spinnerFrames are the glyphs the animated spinner cycles through.
var spinnerFrames = []string{"|", "/", "-", "\\"}

// progress owns every stderr write for one Run: phase display, plain notes,
// and the final cost line. Routing all writes through one place lets the
// animated spinner erase itself before any note prints, so notes never
// interleave with animation frames.
//
// Two display modes exist. When the writer is os.Stderr on a terminal, a
// background goroutine redraws a single spinner line in place as the phase
// changes. Any other writer (including test buffers) gets plain mode: one
// "adiff: <phase>" line per phase and nothing rewritten.
//
// The same struct accumulates cost accounting: every backend call is counted
// and its reported cost summed, retries and failures included.
type progress struct {
	mu      sync.Mutex
	w       io.Writer
	backend string
	spin    bool
	phase   string
	frame   int
	drawn   bool // a spinner frame is currently on screen
	stopped bool
	stop    chan struct{}
	wg      sync.WaitGroup

	calls  int
	cost   float64
	cached bool
}

// newProgress builds the run's progress reporter and, in spinner mode,
// starts the animation goroutine. finish must be called before the run
// returns.
func newProgress(w io.Writer, backend string) *progress {
	if backend == "" {
		backend = DefaultBackend
	}
	p := &progress{w: w, backend: backend, spin: isStderrTerminal(w), stop: make(chan struct{})}
	if p.spin {
		p.wg.Add(1)
		go p.animate()
	}
	return p
}

// isStderrTerminal reports whether w is the process's real stderr attached
// to a terminal. Only then is in-place rewriting safe.
func isStderrTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && f == os.Stderr && term.IsTerminal(int(f.Fd()))
}

// animate is the spinner goroutine: it redraws the current phase with a
// cycling glyph until stopped. Drawing holds the mutex, so it never
// interleaves with a note.
func (p *progress) animate() {
	defer p.wg.Done()
	ticker := time.NewTicker(spinnerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-ticker.C:
			p.mu.Lock()
			if !p.stopped && p.phase != "" {
				fmt.Fprintf(p.w, "\r\x1b[K%s %s", spinnerFrames[p.frame%len(spinnerFrames)], p.phase)
				p.frame++
				p.drawn = true
			}
			p.mu.Unlock()
		}
	}
}

// setPhase names what the run is doing right now. Spinner mode picks the new
// phase up on the next frame; plain mode prints it once as a note-style line.
func (p *progress) setPhase(phase string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped || phase == p.phase {
		return
	}
	p.phase = phase
	if !p.spin {
		fmt.Fprintf(p.w, "adiff: %s\n", phase)
	}
}

// notef writes one prefixed note line, erasing the spinner frame first so
// the note lands on a clean line.
func (p *progress) notef(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.eraseLocked()
	fmt.Fprintf(p.w, "adiff: "+format+"\n", args...)
}

// eraseLocked clears the on-screen spinner frame. Callers hold p.mu.
func (p *progress) eraseLocked() {
	if p.drawn {
		fmt.Fprint(p.w, "\r\x1b[K")
		p.drawn = false
	}
}

// recordCall accounts for one backend invocation, successful or not.
func (p *progress) recordCall(costUSD float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.cost += costUSD
}

// markCached records that the run was served from the cache without any
// backend call.
func (p *progress) markCached() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cached = true
}

// finish stops the spinner, clears its line, and prints the cost summary.
// It runs at most once; later calls are no-ops. A run that made no backend
// call and hit no cache (annotation never started paying) prints nothing.
func (p *progress) finish() {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return
	}
	p.stopped = true
	p.mu.Unlock()

	if p.spin {
		close(p.stop)
		p.wg.Wait()
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.eraseLocked()
	switch {
	case p.calls == 0 && p.cached:
		fmt.Fprintf(p.w, "adiff: annotation cost: $0.0000 (replayed from cache)\n")
	case p.calls == 1:
		fmt.Fprintf(p.w, "adiff: annotation cost: $%.4f (1 %s call)\n", p.cost, p.backend)
	case p.calls > 1:
		fmt.Fprintf(p.w, "adiff: annotation cost: $%.4f (%d %s calls)\n", p.cost, p.calls, p.backend)
	}
}
