package annotate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	protolib "google.golang.org/protobuf/proto"

	adiffv1 "github.com/willfindlay/adiff/gen/adiff/v1"
)

// cacheMaxAge is how long entries survive; older ones are pruned
// opportunistically on write.
const cacheMaxAge = 30 * 24 * time.Hour

// cache is the on-disk annotation cache. All operations are best-effort and
// nil-receiver safe: a missing or unwritable cache degrades to plain
// annotation with stderr notes, never an error.
//
// Layout: one JSON file per entry in a single directory.
//
//	exact-<sha256>.json   whole-run entry; key hashes the protojson
//	                      AnnotationRequest, backend name, model, and
//	                      prompt-schema version
//	commit-<sha256>.json  one CommitAnnotation; key hashes the commit's
//	                      patch content (its CommitInput with short_sha
//	                      cleared), backend name, model, and the version,
//	                      so an unmodified commit survives rebase
type cache struct {
	dir string
}

// cacheEntry is the serialized form of both entry kinds. Exactly one of
// Walkthrough and Annotation is set. The schema version is also part of the
// key; carrying it in the entry lets stale files be rejected even when a
// hash collides across versions.
type cacheEntry struct {
	SchemaVersion int             `json:"schemaVersion"`
	SavedAt       time.Time       `json:"savedAt"`
	Walkthrough   json.RawMessage `json:"walkthrough,omitempty"`
	Annotation    json.RawMessage `json:"annotation,omitempty"`
}

// openCache resolves the cache directory: Options.CacheDir, then
// $ADIFF_CACHE_DIR, then os.UserCacheDir()/adiff. A nil return disables
// caching.
func openCache(opts *Options) *cache {
	dir := opts.CacheDir
	if dir == "" {
		dir = os.Getenv("ADIFF_CACHE_DIR")
	}
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			opts.notef("annotation cache disabled: %v", err)
			return nil
		}
		dir = filepath.Join(base, "adiff")
	}
	return &cache{dir: dir}
}

// exactHit replays the whole-run entry for this exact request, backend, model,
// and schema version. A hit costs no backend call.
func (c *cache) exactHit(req *adiffv1.AnnotationRequest, opts *Options) *adiffv1.Walkthrough {
	if c == nil || opts.Refresh {
		return nil
	}
	key, err := exactKey(req, opts.BackendName, opts.Model)
	if err != nil {
		return nil
	}
	entry := c.read("exact-" + key)
	if entry == nil || len(entry.Walkthrough) == 0 {
		return nil
	}
	w := &adiffv1.Walkthrough{}
	if err := protojson.Unmarshal(entry.Walkthrough, w); err != nil {
		return nil
	}
	opts.notef("replaying cached annotations; pass --refresh to re-annotate")
	return w
}

// commitHits returns cached per-commit annotations keyed by the request's
// commit index; the unstaged pseudo-commit uses index -1 and is reused only
// when its diff bytes hash identically.
func (c *cache) commitHits(req *adiffv1.AnnotationRequest, opts *Options) map[int]*adiffv1.CommitAnnotation {
	if c == nil || opts.Refresh {
		return nil
	}
	hits := make(map[int]*adiffv1.CommitAnnotation)
	for i, ci := range req.GetCommits() {
		if ca := c.readCommit(ci, opts.BackendName, opts.Model); ca != nil {
			// The entry may predate a rebase; the annotation belongs to
			// whatever SHA the same patch has now.
			ca.ShortSha = ci.GetShortSha()
			hits[i] = ca
		}
	}
	if u := req.GetUnstaged(); u != nil {
		if ca := c.readCommit(u, opts.BackendName, opts.Model); ca != nil {
			ca.ShortSha = ""
			hits[-1] = ca
		}
	}
	if len(hits) == 0 {
		return nil
	}
	opts.notef("reusing %d cached commit annotation(s); annotating the rest and regenerating the overview", len(hits))
	return hits
}

func (c *cache) readCommit(ci *adiffv1.CommitInput, backendName, model string) *adiffv1.CommitAnnotation {
	key, err := commitKey(ci, backendName, model)
	if err != nil {
		return nil
	}
	entry := c.read("commit-" + key)
	if entry == nil || len(entry.Annotation) == 0 {
		return nil
	}
	ca := &adiffv1.CommitAnnotation{}
	if err := protojson.Unmarshal(entry.Annotation, ca); err != nil {
		return nil
	}
	return ca
}

// read loads and version-checks one entry. Any failure (missing, corrupt,
// stale version) reads as a miss.
func (c *cache) read(name string) *cacheEntry {
	raw, err := os.ReadFile(filepath.Join(c.dir, name+".json"))
	if err != nil {
		return nil
	}
	entry := &cacheEntry{}
	if err := json.Unmarshal(raw, entry); err != nil {
		return nil
	}
	if entry.SchemaVersion != promptSchemaVersion {
		return nil
	}
	return entry
}

// store writes the validated walkthrough back to the cache: one entry per
// commit annotation (plus unstaged), and the whole-run entry only when every
// part succeeded, so a partial failure is retried on the next run. Failures
// are stderr notes, never fatal. Old entries are pruned opportunistically.
func (c *cache) store(req *adiffv1.AnnotationRequest, w *adiffv1.Walkthrough, complete bool, opts *Options) {
	if c == nil {
		return
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		opts.notef("annotation cache write failed: %v", err)
		return
	}

	commits := make(map[string]*adiffv1.CommitInput, len(req.GetCommits()))
	for _, ci := range req.GetCommits() {
		commits[ci.GetShortSha()] = ci
	}
	for _, ca := range w.GetCommits() {
		ci, ok := commits[ca.GetShortSha()]
		if !ok {
			continue
		}
		c.writeCommit(ci, ca, opts)
	}
	if w.GetUnstaged() != nil && req.GetUnstaged() != nil {
		c.writeCommit(req.GetUnstaged(), w.GetUnstaged(), opts)
	}

	if complete {
		key, err := exactKey(req, opts.BackendName, opts.Model)
		if err == nil {
			raw, jerr := stableJSON(w)
			if jerr == nil {
				c.write("exact-"+key, cacheEntry{Walkthrough: raw}, opts)
			}
		}
	}
	c.prune()
}

func (c *cache) writeCommit(ci *adiffv1.CommitInput, ca *adiffv1.CommitAnnotation, opts *Options) {
	key, err := commitKey(ci, opts.BackendName, opts.Model)
	if err != nil {
		return
	}
	raw, err := stableJSON(ca)
	if err != nil {
		return
	}
	c.write("commit-"+key, cacheEntry{Annotation: raw}, opts)
}

func (c *cache) write(name string, entry cacheEntry, opts *Options) {
	entry.SchemaVersion = promptSchemaVersion
	entry.SavedAt = time.Now().UTC()
	raw, err := json.Marshal(entry)
	if err != nil {
		opts.notef("annotation cache write failed: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(c.dir, name+".json"), raw, 0o644); err != nil {
		opts.notef("annotation cache write failed: %v", err)
	}
}

// prune removes entries older than cacheMaxAge, silently: pruning is
// housekeeping, not something the user needs to hear about.
func (c *cache) prune() {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-cacheMaxAge)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(c.dir, e.Name()))
		}
	}
}

// exactKey hashes the exact request identity: protojson request bytes, the
// backend name, model, and prompt-schema version.
func exactKey(req *adiffv1.AnnotationRequest, backendName, model string) (string, error) {
	raw, err := stableJSON(req)
	if err != nil {
		return "", err
	}
	return hashKey(raw, backendName, model), nil
}

// commitKey hashes a commit's patch content: its CommitInput with the SHA
// cleared, so the key follows the patch across rebases, plus the backend
// name, model and version. The unstaged pseudo-commit's short_sha is already
// empty, which makes this exactly a hash of its diff bytes.
func commitKey(ci *adiffv1.CommitInput, backendName, model string) (string, error) {
	clone, ok := protolib.Clone(ci).(*adiffv1.CommitInput)
	if !ok {
		return "", fmt.Errorf("cloning CommitInput")
	}
	clone.ShortSha = ""
	raw, err := stableJSON(clone)
	if err != nil {
		return "", err
	}
	return hashKey(raw, backendName, model), nil
}

func hashKey(raw []byte, backendName, model string) string {
	h := sha256.New()
	h.Write(raw)
	h.Write([]byte{0})
	h.Write([]byte(backendName))
	h.Write([]byte{0})
	h.Write([]byte(model))
	h.Write([]byte{0})
	fmt.Fprintf(h, "%d", promptSchemaVersion)
	return hex.EncodeToString(h.Sum(nil))
}
