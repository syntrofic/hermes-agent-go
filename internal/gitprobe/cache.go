package gitprobe

import (
	"strings"
	"sync"
	"time"
)

// Roots identifies the main checkout and this particular worktree.
type Roots struct{ Repo, Worktree string }
type lookup struct {
	done    chan struct{}
	roots   Roots
	expires time.Time
}

var cache struct {
	sync.Mutex
	byDir map[string]*lookup
}

// Invalidate discards the process cache after changes to worktree layout.
func Invalidate() {
	cache.Lock()
	cache.byDir = nil
	cache.Unlock()
}

// Resolve shares concurrent probes. Missing repos are retried after 30 s
// so a new git init is picked up by the sidebar.
func Resolve(cwd string) Roots {
	if cwd == "" {
		return Roots{}
	}
	cache.Lock()
	if cache.byDir == nil {
		cache.byDir = map[string]*lookup{}
	}
	if hit := cache.byDir[cwd]; hit != nil && (hit.expires.IsZero() || time.Now().Before(hit.expires)) {
		cache.Unlock()
		<-hit.done
		return hit.roots
	}
	current := &lookup{done: make(chan struct{})}
	cache.byDir[cwd] = current
	cache.Unlock()
	root := runGit(cwd, "rev-parse", "--show-toplevel")
	roots := Roots{Worktree: root}
	if root != "" {
		roots.Repo = commonRepoRoot(cwd, root)
	}
	cache.Lock()
	current.roots = roots
	if root == "" {
		current.expires = time.Now().Add(30 * time.Second)
	}
	close(current.done)
	cache.Unlock()
	return roots
}

// Warm limits the number of concurrent subprocesses per listing.
func Warm(paths []string) {
	unique := map[string]bool{}
	for _, path := range paths {
		if p := strings.TrimSpace(path); p != "" {
			unique[p] = true
		}
	}
	jobs := make(chan string)
	var workers sync.WaitGroup
	for range min(8, len(unique)) {
		workers.Go(func() {
			for path := range jobs {
				Resolve(path)
			}
		})
	}
	for path := range unique {
		jobs <- path
	}
	close(jobs)
	workers.Wait()
}
