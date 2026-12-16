package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tomRumi/harness-memory/internal/wiki"
)

// Committer is the only thing that runs git commit in the memory repository. Writers call Notify with the files they
// changed; one goroutine waits for a quiet moment, stages exactly those files and commits them in one commit. It never
// commits while a merge or a rebase is in progress, never when something other than a note or a fact is staged, and
// after any failure it tries again later (the files stay on disk, nothing is lost).
type Committer struct {
	repo    string
	quiet   time.Duration
	mu      sync.Mutex       // guards the fields below; never held while git runs
	runMu   sync.Mutex       // one flush at a time
	paths   map[string]int64 // path -> number of the last Notify that named it
	msgs    []string         // commit messages given by the Notify calls since the last commit, in order; none: the default
	seq     int64
	timer   *time.Timer
	backoff time.Duration
	commits int
	lastErr error
	off     bool // not a git repository
	stopped bool
}

func NewCommitter(repo string, quiet time.Duration) *Committer {
	_, err := os.Stat(filepath.Join(repo, ".git"))
	return &Committer{repo: repo, quiet: quiet, paths: map[string]int64{}, off: err != nil}
}

// Status reports the state for the health check.
func (c *Committer) Status() (commits int, lastErr error, busy, enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.commits, c.lastErr, c.busyLocked(), !c.off
}

// Commits is the number of commits made so far.
func (c *Committer) Commits() int { c.mu.Lock(); defer c.mu.Unlock(); return c.commits }

// LastErr is the error of the last attempt, nil after a success.
func (c *Committer) LastErr() error { c.mu.Lock(); defer c.mu.Unlock(); return c.lastErr }

// Notify records the files (paths relative to the repository) that changed and schedules a commit.
func (c *Committer) Notify(rels ...string) { c.NotifyMsg("", rels...) }

// NotifyMsg is Notify with a commit message. When several Notify calls fall into one commit, the messages of all of them
// call that carried one is kept: the first is the subject of the commit, the others follow in the body (the whole
// message is cut at MaxMessage characters). With none the message is "memory: N change(s)".
func (c *Committer) NotifyMsg(msg string, rels ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if msg != "" {
		c.msgs = append(c.msgs, msg)
	}
	for _, r := range rels {
		c.seq++
		c.paths[filepath.ToSlash(r)] = c.seq
	}
	if c.off {
		return
	}
	c.armLocked(c.quiet)
}

func (c *Committer) armLocked(d time.Duration) {
	if c.timer != nil {
		c.timer.Stop()
	}
	if c.stopped {
		return
	}
	c.timer = time.AfterFunc(d, func() { c.Flush() })
}

// Detached reports whether HEAD points at no branch (a checked-out commit or tag). Commits then would be lost the
// moment the owner switches branch, so none are made. An unborn branch (no commit yet) is a branch.
func (c *Committer) Detached() bool {
	if c.off {
		return false
	}
	return detached(c.repo)
}

// Busy reports whether git is in the middle of a merge or a rebase.
func (c *Committer) Busy() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.busyLocked() }

func (c *Committer) busyLocked() bool { return mergeInProgress(c.repo) }

// GitTimeout bounds every git call. A hung hook or a signing prompt must not hold up the service.
const GitTimeout = 30 * time.Second

func (c *Committer) git(args ...string) (string, error) { return Git(c.repo, args...) }

// Git runs git in repo with the GitTimeout and returns its combined output, trimmed. It is the only way this program
// runs git (the committer, harness-memory init), so a hung hook or a signing program that waits fails the same way everywhere.
func Git(repo string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), GitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true")
	cmd.WaitDelay = time.Second // a child that keeps the pipe open (a hook's subprocess) must not hold us past the timeout
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("git %s: timed out after %s", args[0], GitTimeout)
	}
	return strings.TrimSpace(string(out)), err
}

// retryLocked schedules another attempt after a failure, with a delay that doubles up to five minutes.
func (c *Committer) retryLocked(err error) {
	c.lastErr = err
	if c.backoff == 0 {
		c.backoff = c.quiet
	} else {
		c.backoff *= 2
	}
	if c.backoff > 5*time.Minute {
		c.backoff = 5 * time.Minute
	}
	c.armLocked(c.backoff)
}

// Flush commits now. It is safe to call from several goroutines: calls are serialised. The state lock is not held
// while git runs, so writers calling Notify and the health check never wait for git.
func (c *Committer) Flush() {
	c.runMu.Lock()
	defer c.runMu.Unlock()
	c.mu.Lock()
	if c.off || len(c.paths) == 0 {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	detached := c.Detached() // runs git: the state lock is not held
	c.mu.Lock()
	if detached || c.busyLocked() {
		// the owner may check out a branch or finish the merge or rebase; the files stay. It is said, not silent.
		c.lastErr = errors.New("not committing: HEAD is detached, or a merge or rebase is in progress")
		c.armLocked(c.quiet)
		c.mu.Unlock()
		return
	}
	snap := make([]string, 0, len(c.paths))
	seen := make(map[string]int64, len(c.paths))
	for p, n := range c.paths {
		snap = append(snap, p)
		seen[p] = n
	}
	msgs := append([]string(nil), c.msgs...)
	c.mu.Unlock()
	sort.Strings(snap)

	err := c.commit(snap, joinMessages(msgs))

	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.retryLocked(err)
		return
	}
	for _, p := range snap {
		if c.paths[p] == seen[p] {
			delete(c.paths, p) // a path changed again while git ran keeps its newer number and goes in the next round
		}
	}
	c.backoff, c.lastErr = 0, nil
	c.msgs = c.msgs[len(msgs):]
	if len(c.paths) > 0 {
		c.armLocked(c.quiet)
	}
}

// MaxMessage is the longest commit message, in characters.
const MaxMessage = 2000

// joinMessages makes one commit message of the messages of several Notify calls: the first is the subject, the others
// follow in the body, and the whole is cut at MaxMessage characters. No message gives "" (the default is used).
func joinMessages(msgs []string) string {
	out := strings.Join(msgs, "\n\n")
	if r := []rune(out); len(r) > MaxMessage {
		out = string(r[:MaxMessage-1]) + "…"
	}
	return out
}

// commit stages the given paths and commits them. A tracked path that no longer exists is staged as a deletion. Only
// notes, facts and wiki entries are ever named. It returns nil when there was nothing to commit.
func (c *Committer) commit(snap []string, msg string) (err error) {
	defer func() {
		if err != nil {
			c.unstage() // one rule: a failed round never leaves a half set staged for a later commit to carry
		}
	}()
	var add, gone []string
	for _, p := range snap {
		if !wiki.InTree(p) {
			continue
		}
		if _, err := os.Stat(filepath.Join(c.repo, filepath.FromSlash(p))); err == nil {
			add = append(add, p)
		} else {
			gone = append(gone, p)
		}
	}
	if len(gone) > 0 {
		// a file that was created and deleted before it was ever committed is unknown to git and needs no staging
		out, err := c.git(append([]string{"--literal-pathspecs", "ls-files", "-z", "--"}, gone...)...)
		if err != nil {
			return fmt.Errorf("git ls-files: %v: %s", err, out)
		}
		for _, f := range strings.Split(out, "\x00") {
			if f != "" {
				add = append(add, f)
			}
		}
	}
	if len(add) > 0 {
		if out, err := c.git(append([]string{"--literal-pathspecs", "add", "-A", "--"}, add...)...); err != nil {
			return fmt.Errorf("git add: %v: %s", err, out)
		}
		if err := c.checkStaged(add); err != nil {
			return err
		}
	}
	staged, err := c.git("diff", "--cached", "--name-only", "-z") // -z: a path with accents is not shown quoted
	if err != nil {
		return fmt.Errorf("git diff --cached: %v: %s", err, staged)
	}
	if staged == "" {
		return nil
	}
	if foreign := foreignStaged(staged); len(foreign) > 0 {
		// the owner has staged something else; committing now would sweep it into a memory commit
		return fmt.Errorf("not committing: %q is staged and is not a note, a fact or a wiki entry", foreign[0])
	}
	if msg == "" {
		msg = fmt.Sprintf("memory: %d change(s)", len(snap))
	}
	if out, err := c.git("-c", "user.name=harness-memory", "-c", "user.email=harness-memory@localhost", "commit", "-q", "-m", msg); err != nil {
		return fmt.Errorf("git commit: %v: %s", err, out)
	}
	c.mu.Lock()
	c.commits++
	c.mu.Unlock()
	return nil
}

// checkStaged closes the class "git silently did not take a file" (a folder whose name differs only by case on a
// case-insensitive file system, for one): after git add -A every path named must have no change left outside the index.
func (c *Committer) checkStaged(paths []string) error {
	// the two halves of `git status --porcelain`: tracked files changed against the index (" M", " D") and untracked
	// ones ("??"). (git status itself would lose its leading space to the trimmed output of c.git.)
	for _, args := range [][]string{
		{"diff", "--name-only", "-z", "--"},
		{"ls-files", "-z", "--others", "--exclude-standard", "--"},
	} {
		out, err := c.git(append(append([]string{"--literal-pathspecs"}, args...), paths...)...)
		if err != nil {
			return fmt.Errorf("git %s: %v: %s", args[0], err, out)
		}
		if f := strings.SplitN(out, "\x00", 2)[0]; f != "" {
			return fmt.Errorf("git did not stage %s (a folder whose name differs only by case? run harness-memory doctor)", f)
		}
	}
	return nil
}

// unstage takes everything under notes, facts and wiki out of the index again (the files stay as they are on disk). A
// commit that fails after some paths were staged would otherwise leave, say, a note deletion staged without the page it
// moved into, and the next commit by anyone would carry the deletion alone. Paths outside those folders are the owner's
// and are never touched.
func (c *Committer) unstage() {
	c.git("--literal-pathspecs", "reset", "-q", "--", "notes", "facts", "wiki")
}

// ErrNotCommitted is the reason a file is not deleted: its text is not in a commit, and making one failed.
var ErrNotCommitted = errors.New("its text is not in a commit yet and committing failed")

// Keep makes sure the file rel, as it is on disk now, is in the HEAD commit, so that deleting it loses no text. When it
// is not, the file is committed now (Flush is synchronous and takes no store lock, so the caller may hold it) and git
// is asked again. It returns an error wrapping ErrNotCommitted, with the reason, when that did not work; the caller then
// deletes nothing. A file that is already gone needs nothing.
func (c *Committer) Keep(rel string) error {
	if _, err := os.Stat(filepath.Join(c.repo, filepath.FromSlash(rel))); os.IsNotExist(err) {
		return nil
	}
	if c.off {
		return fmt.Errorf("%w (the memory is not a git repository)", ErrNotCommitted)
	}
	if c.inHead(rel) {
		return nil
	}
	c.Notify(rel)
	c.Flush()
	if c.inHead(rel) {
		return nil
	}
	reason := "git did not take it"
	if err := c.LastErr(); err != nil {
		reason = err.Error()
	}
	return fmt.Errorf("%w (%s)", ErrNotCommitted, reason)
}

// inHead asks git whether HEAD holds rel with exactly the bytes that are on disk.
func (c *Committer) inHead(rel string) bool {
	head, err := c.git("rev-parse", "-q", "--verify", "HEAD:"+rel)
	if err != nil {
		return false
	}
	disk, err := c.git("hash-object", "--", rel)
	return err == nil && disk == head
}

// Ignored reports whether git ignores rel (by .gitignore, .git/info/exclude or the global ignore file). git add
// refuses such a path, so nothing may be written there as part of a set that is committed together.
func (c *Committer) Ignored(rel string) bool {
	if c.off {
		return false
	}
	_, err := c.git("check-ignore", "-q", "--", rel)
	return err == nil
}

// Sweep notes the notes, facts and wiki pages that are on disk but not committed (for example after a crash) so that
// they are committed too. Temporary files of an interrupted write are skipped. The whole leftover set goes into one
// commit or none: when git cannot list it, nothing is noted, and when a file of it cannot be added, commit stops
// before the commit, so a deletion is never committed without the page it belongs with.
func (c *Committer) Sweep() {
	if c.off {
		return
	}
	// -z: git does not quote a path with accents or other non-ASCII characters. Two lists: what differs from the index
	// (new, changed, deleted) and what is staged already (a kill during git commit leaves that behind).
	var rels []string
	for _, args := range [][]string{
		{"ls-files", "-z", "--others", "--modified", "--exclude-standard", "--", "notes", "facts", "wiki"},
		{"diff", "--cached", "--name-only", "-z", "--", "notes", "facts", "wiki"},
	} {
		out, err := c.git(args...)
		if err != nil {
			return // nothing is noted when git cannot list the whole set
		}
		for _, f := range strings.Split(out, "\x00") {
			if f != "" && wiki.IsMemoryPath(f) {
				rels = append(rels, f)
			}
		}
	}
	if len(rels) > 0 {
		c.Notify(rels...)
	}
}

// CleanTemp removes temporary files of an interrupted write that are older than an hour.
func CleanTemp(repo string) {
	for _, d := range wiki.Trees {
		filepath.WalkDir(filepath.Join(repo, d), func(p string, e os.DirEntry, err error) error {
			if err == nil && !e.IsDir() && strings.HasPrefix(e.Name(), wiki.TempPrefix) {
				if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > time.Hour {
					os.Remove(p)
				}
			}
			return nil
		})
	}
}

// Stop makes the last commit now and ends the timers; nothing runs after it returns.
func (c *Committer) Stop() {
	c.mu.Lock()
	c.stopped = true
	if c.timer != nil {
		c.timer.Stop()
	}
	c.mu.Unlock()
	c.Flush()
}
