// Package annotate obtains the editorial layer for a collected branch: it
// builds an adiff.v1 AnnotationRequest from the gitdiff model, invokes the
// selected annotation backend behind a small Backend interface, parses the
// reply with strict protojson, validates it against the request, and caches
// validated results so unchanged diffs never spend a model call.
//
// Annotation failure is never fatal: after one retry, Run returns a nil
// Walkthrough and the caller renders the walkthrough unannotated with a
// warning banner.
package annotate

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	adiffv1 "github.com/willfindlay/adiff/gen/adiff/v1"
	"github.com/willfindlay/adiff/internal/gitdiff"
)

// promptSchemaVersion stamps prompts and cache entries. Bump it whenever the
// prompt or the expected reply shape changes incompatibly; cached entries
// from older versions then stop matching.
const promptSchemaVersion = 2

// DefaultTimeout bounds a single backend invocation when Options.Timeout is
// unset. Generous on purpose: a large branch takes minutes to annotate.
const DefaultTimeout = 5 * time.Minute

// chunkThreshold is the total diff size in bytes above which the branch is
// annotated per commit instead of in one request. Unexported var so tests can
// lower it.
var chunkThreshold = 200 << 10

// defaultJobs is the per-commit annotation concurrency when Options.Jobs is
// unset.
const defaultJobs = 4

// Options configures Run.
type Options struct {
	// BackendName selects the annotation backend. Empty means DefaultBackend.
	BackendName string
	// Model is passed through to the selected backend. Empty means that
	// backend's default model.
	Model string
	// Timeout bounds each backend invocation. Zero means DefaultTimeout.
	Timeout time.Duration
	// Refresh skips all cache reads (writes still happen), forcing full
	// re-annotation.
	Refresh bool
	// CacheDir overrides the cache location. Empty falls back to
	// $ADIFF_CACHE_DIR, then os.UserCacheDir()/adiff.
	CacheDir string
	// Stderr receives progress and validation notes. Nil means os.Stderr.
	// The animated in-place spinner appears only when this is os.Stderr
	// attached to a terminal; any other writer (a test buffer, a pipe) gets
	// one plain line per phase instead, so tests always see plain mode.
	Stderr io.Writer
	// Binary is the selected backend's executable name or path. Empty means
	// the backend's default binary resolved via PATH.
	Binary string
	// Backend overrides the selected backend, for tests or alternative
	// implementations.
	Backend Backend
	// Jobs bounds how many annotation requests the per-commit path runs
	// concurrently; the unstaged pseudo-commit and the overview request
	// share the same pool. Zero means the default of 4. One restores serial
	// annotation; negative values are treated as 1. The single-shot path is
	// unaffected.
	Jobs int

	// prog is the run-scoped progress reporter and cost accountant. Created
	// in applyDefaults; all stderr writing goes through it.
	prog *progress
}

func (o *Options) applyDefaults() error {
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.BackendName == "" {
		o.BackendName = DefaultBackend
	}
	if o.Backend == nil {
		backend, err := newBackend(o.BackendName, o.Binary, o.Model, o.Timeout)
		if err != nil {
			return err
		}
		o.Backend = backend
	}
	if o.Jobs == 0 {
		o.Jobs = defaultJobs
	} else if o.Jobs < 0 {
		o.Jobs = 1
	}
	if o.prog == nil {
		o.prog = newProgress(o.Stderr, o.BackendName)
	}
	return nil
}

// notef writes one prefixed note line to the configured stderr, routed
// through the progress reporter so it never collides with the spinner.
func (o *Options) notef(format string, args ...any) {
	if o.prog != nil {
		o.prog.notef(format, args...)
		return
	}
	fmt.Fprintf(o.Stderr, "adiff: "+format+"\n", args...)
}

// Run annotates the branch. It returns (nil, nil) when annotation failed
// after the retry; the caller then renders unannotated with a warning banner.
func Run(ctx context.Context, branch *gitdiff.Branch, opts Options) (*adiffv1.Walkthrough, error) {
	if err := opts.applyDefaults(); err != nil {
		return nil, err
	}
	defer opts.prog.finish()
	req := buildRequest(branch)

	c := openCache(&opts)
	if w := c.exactHit(req, &opts); w != nil {
		opts.prog.markCached()
		return w, nil
	}

	var w *adiffv1.Walkthrough
	var complete bool
	if reuse := c.commitHits(req, &opts); len(reuse) > 0 {
		// Partial cache hit: annotate only the misses and regenerate the
		// overview so it reflects the whole branch.
		w, complete = annotatePerCommit(ctx, req, &opts, reuse)
	} else {
		w, complete = annotateFull(ctx, req, &opts)
	}
	if w != nil {
		c.store(req, w, complete, &opts)
	}
	return w, nil
}

// annotateFull annotates the whole request: single-shot when it fits, per
// commit plus a separate overview request when it exceeds chunkThreshold.
// complete is false when any part failed after its retry.
func annotateFull(ctx context.Context, req *adiffv1.AnnotationRequest, opts *Options) (w *adiffv1.Walkthrough, complete bool) {
	if size := requestSize(req); size > chunkThreshold {
		opts.notef("diff is %d bytes (over the %d-byte limit); annotating per-commit", size, chunkThreshold)
		return annotatePerCommit(ctx, req, opts, nil)
	}
	opts.prog.setPhase("annotating branch...")
	w, err := callWithRetry(ctx, req, opts, kindFull)
	if err != nil {
		opts.notef("annotation failed after retry: %v; rendering unannotated", err)
		return nil, false
	}
	return w, true
}

// chunkJob is one pool item in the per-commit path: a single-commit
// request, the unstaged pseudo-commit, or the branch overview. Jobs are
// fully built before the pool starts, so workers only ever read them (and,
// through them, the shared request messages).
type chunkJob struct {
	req  *adiffv1.AnnotationRequest
	kind promptKind
	// commit is set on single-commit jobs and identifies the annotation to
	// extract from the reply; nil for unstaged and overview jobs.
	commit *adiffv1.CommitInput
}

// chunkResult is one chunk job's resolved outcome. A false ok has already
// produced its stderr note in the worker; assembly only needs to mark the
// walkthrough incomplete.
type chunkResult struct {
	annotation *adiffv1.CommitAnnotation // commit and unstaged jobs
	overview   string                    // overview job
	ok         bool
}

// run executes one chunk job to completion: the backend call with its
// retry, the identity checks against the reply, and the failure notes. All
// notes route through the progress mutex, so emitting them from concurrent
// pool workers is safe.
func (j chunkJob) run(ctx context.Context, opts *Options) chunkResult {
	w, err := callWithRetry(ctx, j.req, opts, j.kind)
	if j.kind == kindOverview {
		if err != nil {
			opts.notef("branch overview annotation failed after retry: %v", err)
			return chunkResult{}
		}
		return chunkResult{ok: true, overview: w.GetOverview()}
	}
	if j.commit != nil {
		if err != nil {
			opts.notef("annotation for commit %s failed after retry: %v; rendering it unannotated", j.commit.GetShortSha(), err)
			return chunkResult{}
		}
		if ca := findCommit(w, j.commit.GetShortSha()); ca != nil {
			return chunkResult{ok: true, annotation: ca}
		}
		opts.notef("reply for commit %s contained no matching annotation; rendering it unannotated", j.commit.GetShortSha())
		return chunkResult{}
	}
	switch {
	case err != nil:
		opts.notef("annotation for unstaged changes failed after retry: %v; rendering them unannotated", err)
		return chunkResult{}
	case w.GetUnstaged() != nil:
		return chunkResult{ok: true, annotation: w.GetUnstaged()}
	default:
		opts.notef("reply for unstaged changes contained no annotation; rendering them unannotated")
		return chunkResult{}
	}
}

// runChunkPool executes the jobs with up to opts.Jobs workers pulling
// indices from an ordered feed, each writing its result into the slot
// matching its job index. With Jobs=1 the single worker drains the feed in
// request order, which is exactly the old serial behavior. Progress shows
// completions; the counter is monotonic because the increment and the phase
// update share one mutex. Once ctx is cancelled, workers stop running the
// jobs they pick up (the call in flight honors ctx itself), and the skipped
// jobs resolve as failed.
func runChunkPool(ctx context.Context, jobs []chunkJob, opts *Options) []chunkResult {
	results := make([]chunkResult, len(jobs))
	total := len(jobs)

	var mu sync.Mutex
	done := 0
	opts.prog.setPhase(fmt.Sprintf("annotating commits (0/%d done)", total))

	feed := make(chan int)
	var wg sync.WaitGroup
	for range min(opts.Jobs, total) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range feed {
				if ctx.Err() == nil {
					results[idx] = jobs[idx].run(ctx, opts)
				}
				mu.Lock()
				done++
				opts.prog.setPhase(fmt.Sprintf("annotating commits (%d/%d done)", done, total))
				mu.Unlock()
			}
		}()
	}
	for idx := range jobs {
		feed <- idx
	}
	close(feed)
	wg.Wait()
	return results
}

// annotatePerCommit annotates each commit lacking an entry in reuse (keyed by
// commit index; the unstaged pseudo-commit is index -1) plus the branch
// overview through a pool of up to Options.Jobs concurrent backend calls,
// and assembles the Walkthrough in request order regardless of completion
// order, so the output is deterministic. Both the size-based chunking
// fallback and incremental cache reuse go through here, so the overview is
// always regenerated on a partial cache hit.
func annotatePerCommit(ctx context.Context, req *adiffv1.AnnotationRequest, opts *Options, reuse map[int]*adiffv1.CommitAnnotation) (*adiffv1.Walkthrough, bool) {
	var jobs []chunkJob
	for i, ci := range req.GetCommits() {
		if reuse[i] != nil {
			continue
		}
		jobs = append(jobs, chunkJob{
			kind:   kindCommit,
			commit: ci,
			req: &adiffv1.AnnotationRequest{
				Branch:  req.GetBranch(),
				BaseRef: req.GetBaseRef(),
				Commits: []*adiffv1.CommitInput{ci},
			},
		})
	}
	if req.GetUnstaged() != nil && reuse[-1] == nil {
		jobs = append(jobs, chunkJob{
			kind: kindCommit,
			req: &adiffv1.AnnotationRequest{
				Branch:   req.GetBranch(),
				BaseRef:  req.GetBaseRef(),
				Unstaged: req.GetUnstaged(),
			},
		})
	}
	// overviewRequest clones and strips the request up front, before any
	// worker can be reading it.
	jobs = append(jobs, chunkJob{kind: kindOverview, req: overviewRequest(req)})

	results := runChunkPool(ctx, jobs, opts)

	// Assembly in request order: jobs were built in request order, so a
	// cursor over results pairs each miss with its outcome.
	complete := true
	out := &adiffv1.Walkthrough{}
	next := 0
	take := func() chunkResult {
		r := results[next]
		next++
		return r
	}
	for i := range req.GetCommits() {
		if ca := reuse[i]; ca != nil {
			out.Commits = append(out.Commits, ca)
			continue
		}
		if r := take(); r.ok {
			out.Commits = append(out.Commits, r.annotation)
		} else {
			complete = false
		}
	}
	if req.GetUnstaged() != nil {
		if ca := reuse[-1]; ca != nil {
			out.Unstaged = ca
		} else if r := take(); r.ok {
			out.Unstaged = r.annotation
		} else {
			complete = false
		}
	}
	if r := take(); r.ok {
		out.Overview = r.overview
	} else {
		complete = false
	}

	if out.GetOverview() == "" && len(out.GetCommits()) == 0 && out.GetUnstaged() == nil {
		return nil, false
	}
	return out, complete
}

// callWithRetry invokes the backend once and, on failure, retries once. The
// retry's shape depends on what failed. A backend failure (process error,
// timeout, error envelope) produced no reply to salvage, so the same prompt
// is re-sent. A parse failure means the editorial work is already done and
// only the serialization is broken, so the retry sends a cheap repair prompt
// carrying just the broken reply, the parse error, and the schema, never the
// request again. Validation drops of individual entries are the normal path
// and never trigger the retry.
func callWithRetry(ctx context.Context, req *adiffv1.AnnotationRequest, opts *Options, kind promptKind) (*adiffv1.Walkthrough, error) {
	prompt, err := buildPrompt(kind, req)
	if err != nil {
		return nil, err
	}
	w, res, err := attempt(ctx, req, opts, prompt)
	if err == nil {
		return w, nil
	}
	retry := prompt
	if res.Text != "" {
		// The backend answered but the reply did not parse; ask for a
		// repaired serialization instead of paying for the whole diff again.
		opts.notef("annotation reply did not parse (%v); repairing the malformed reply instead of resending the request", err)
		retry = buildRepairPrompt(res.Text, err.Error())
	} else {
		// The call produced nothing; re-sending the request is the only option.
		opts.notef("annotation attempt failed (%v); retrying once", err)
	}
	w, _, err = attempt(ctx, req, opts, retry)
	return w, err
}

// attempt performs one backend call for an assembled prompt, accounts for
// it, and strictly parses and validates the reply. The Result comes back
// even on error so the caller can tell a parse failure (non-empty Text) from
// a backend failure (nothing to repair).
func attempt(ctx context.Context, req *adiffv1.AnnotationRequest, opts *Options, prompt string) (*adiffv1.Walkthrough, Result, error) {
	res, err := opts.Backend.Complete(ctx, prompt)
	// Every backend invocation counts toward the cost summary, failures and
	// retries included: a failed call may still have been paid for.
	opts.prog.recordCall(res.CostUSD)
	if err != nil {
		return nil, res, err
	}
	w, err := parseWalkthrough(res.Text)
	if err != nil {
		return nil, res, err
	}
	validate(w, req, opts)
	return w, res, nil
}

// findCommit returns the walkthrough's annotation for the given short SHA.
func findCommit(w *adiffv1.Walkthrough, shortSHA string) *adiffv1.CommitAnnotation {
	for _, ca := range w.GetCommits() {
		if ca.GetShortSha() == shortSHA {
			return ca
		}
	}
	return nil
}

// overviewRequest strips hunk content from the request, leaving commit
// metadata only, so the overview call stays small even for branches that
// tripped the size threshold.
func overviewRequest(req *adiffv1.AnnotationRequest) *adiffv1.AnnotationRequest {
	out, ok := proto.Clone(req).(*adiffv1.AnnotationRequest)
	if !ok {
		return req
	}
	for _, ci := range out.GetCommits() {
		ci.Files = nil
	}
	if u := out.GetUnstaged(); u != nil {
		u.Files = nil
	}
	return out
}

// requestSize is the total diff payload in bytes: the sum of all hunk
// content lengths across commits and the unstaged section.
func requestSize(req *adiffv1.AnnotationRequest) int {
	total := 0
	commits := req.GetCommits()
	if req.GetUnstaged() != nil {
		commits = append(commits[:len(commits):len(commits)], req.GetUnstaged())
	}
	for _, ci := range commits {
		for _, fi := range ci.GetFiles() {
			for _, h := range fi.GetHunks() {
				total += len(h.GetContent())
			}
		}
	}
	return total
}
