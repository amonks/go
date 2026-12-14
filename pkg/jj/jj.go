// Package jj provides a wrapper around the jj CLI tool.
package jj

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Client wraps the jj CLI.
type Client struct{}

// ErrFileNotFound indicates a file or path is missing at a revision.
var ErrFileNotFound = errors.New("jj file not found")

// New creates a new jj client.
func New() *Client {
	return &Client{}
}

func jjCmd(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("jj", args...)
	cmd.Dir = dir
	return cmd
}

func jjOutput(dir, context string, args ...string) ([]byte, error) {
	output, err := jjCmd(dir, args...).Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("%s: %w: %s", context, err, exitErr.Stderr)
		}
		return nil, fmt.Errorf("%s: %w", context, err)
	}
	return output, nil
}

func jjOutputString(dir, context string, args ...string) (string, error) {
	output, err := jjOutput(dir, context, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

func splitTrimmedLines(output []byte) []string {
	lines := strings.Split(string(output), "\n")
	trimmed := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		trimmed = append(trimmed, line)
	}
	return trimmed
}

func commandCombinedOutput(cmd *exec.Cmd, context string) ([]byte, error) {
	output, err := cmd.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("%s: %w: %s", context, err, output)
	}
	return output, nil
}

func jjCombinedOutput(dir, context string, args ...string) ([]byte, error) {
	return commandCombinedOutput(jjCmd(dir, args...), context)
}

func runCombinedOutput(cmd *exec.Cmd, context string) error {
	_, err := commandCombinedOutput(cmd, context)
	return err
}

func jjRun(dir, context string, args ...string) error {
	return runCombinedOutput(jjCmd(dir, args...), context)
}

func logFieldAt(workspacePath, rev, field string) (string, error) {
	return jjOutputString(workspacePath, "jj log", "log", "-r", rev, "-T", field, "--no-graph")
}

func logLinesForRevset(workspacePath, revset, template, context string) ([]string, error) {
	if strings.TrimSpace(revset) == "" {
		return nil, fmt.Errorf("revset is required")
	}
	output, err := jjOutput(workspacePath, context, "log", "--no-graph", "-r", revset, "-T", template)
	if err != nil {
		return nil, err
	}
	return splitTrimmedLines(output), nil
}

func describe(workspacePath, message string, args ...string) error {
	cmd := jjCmd(workspacePath, args...)
	cmd.Stdin = strings.NewReader(message)
	return runCombinedOutput(cmd, "jj describe")
}

// Init initializes a new jj repository at the given path.
func (c *Client) Init(path string) error {
	return jjRun(path, "jj git init", "git", "init")
}

// WorkspaceRoot returns the root directory of the workspace containing the given path.
func (c *Client) WorkspaceRoot(path string) (string, error) {
	return jjOutputString(path, "jj workspace root", "workspace", "root")
}

// WorkspaceAdd adds a new workspace to the repository.
func (c *Client) WorkspaceAdd(repoPath, name, workspacePath string) error {
	return jjRun(repoPath, "jj workspace add", "workspace", "add", "--name", name, workspacePath)
}

// WorkspaceList returns the list of workspace names in the repository.
func (c *Client) WorkspaceList(repoPath string) ([]string, error) {
	output, err := jjOutput(repoPath, "jj workspace list", "workspace", "list")
	if err != nil {
		return nil, err
	}

	lines := splitTrimmedLines(output)
	workspaces := make([]string, 0, len(lines))
	for _, line := range lines {
		// Output format is "name: <change_id>" - extract just the name
		parts := strings.SplitN(line, ":", 2)
		workspaces = append(workspaces, strings.TrimSpace(parts[0]))
	}
	return workspaces, nil
}

// Edit checks out the specified revision in the workspace.
func (c *Client) Edit(workspacePath, rev string) error {
	return jjRun(workspacePath, "jj edit", "edit", rev)
}

// CurrentChangeID returns the change ID of the current working copy commit.
func (c *Client) CurrentChangeID(workspacePath string) (string, error) {
	return logFieldAt(workspacePath, "@", "change_id")
}

// CurrentCommitID returns the commit ID of the current working copy commit.
func (c *Client) CurrentCommitID(workspacePath string) (string, error) {
	return logFieldAt(workspacePath, "@", "commit_id")
}

// CurrentChangeEmpty reports whether the current change has no diff.
func (c *Client) CurrentChangeEmpty(workspacePath string) (bool, error) {
	return c.ChangeEmptyAt(workspacePath, "@")
}

// ChangeEmptyAt reports whether the change at the given revision has no diff.
func (c *Client) ChangeEmptyAt(workspacePath, rev string) (bool, error) {
	output, err := logFieldAt(workspacePath, rev, "empty")
	if err != nil {
		return false, err
	}
	switch output {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("unexpected jj log empty output %q", output)
	}
}

// BookmarkList returns all bookmark names in the repository.
func (c *Client) BookmarkList(workspacePath string) ([]string, error) {
	output, err := jjOutput(workspacePath, "jj bookmark list", "bookmark", "list", "-T", "name ++ \"\\n\"")
	if err != nil {
		return nil, err
	}
	return splitTrimmedLines(output), nil
}

// BookmarkCreate creates a bookmark at the specified revision.
func (c *Client) BookmarkCreate(workspacePath, name, rev string) error {
	return jjRun(workspacePath, "jj bookmark create", "bookmark", "create", name, "-r", rev)
}

// BookmarkSet moves (or creates) a bookmark to the specified revision.
func (c *Client) BookmarkSet(workspacePath, name, rev string) error {
	return jjRun(workspacePath, "jj bookmark set", "bookmark", "set", name, "-r", rev, "--allow-backwards")
}

// Rebase rebases the branch rooted at rev onto dest.
func (c *Client) Rebase(workspacePath, rev, dest string) error {
	return jjRun(workspacePath, "jj rebase", "rebase", "-b", rev, "-d", dest)
}

// NewChange creates a new change with the given parent revision.
// Returns the change ID of the newly created change.
// Note: This moves the working copy to the new change.
func (c *Client) NewChange(workspacePath, parentRev string) (string, error) {
	if err := jjRun(workspacePath, "jj new", "new", parentRev); err != nil {
		return "", err
	}

	// Get the change ID of the newly created change (now at @)
	return c.CurrentChangeID(workspacePath)
}

// NewChangeWithMessage creates a new change with the given parent revision and description.
// Returns the change ID of the newly created change.
// Note: This moves the working copy to the new change.
func (c *Client) NewChangeWithMessage(workspacePath, parentRev, message string) (string, error) {
	changeID, err := c.NewChange(workspacePath, parentRev)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(message) == "" {
		return changeID, nil
	}
	if err := c.Describe(workspacePath, message); err != nil {
		return "", err
	}
	return changeID, nil
}

// ChangeIDAt returns the change ID at the given revision.
func (c *Client) ChangeIDAt(workspacePath, rev string) (string, error) {
	return logFieldAt(workspacePath, rev, "change_id")
}

// ChangeIDsForRevset returns change IDs for the given revset.
func (c *Client) ChangeIDsForRevset(workspacePath, revset string) ([]string, error) {
	return logLinesForRevset(workspacePath, revset, `change_id ++ "\n"`, "jj log change ids")
}

// CommitIDsForRevset returns commit IDs for the given revset, one per
// matching commit. Unlike CommitIDAt it tolerates a revset that matches
// several commits or none — which is what a divergent change id resolves
// to, and how a caller finds the other side of a divergence.
func (c *Client) CommitIDsForRevset(workspacePath, revset string) ([]string, error) {
	return logLinesForRevset(workspacePath, revset, `commit_id ++ "\n"`, "jj log commit ids")
}

// WorkingCopyChangeCommitIDs returns every visible commit sharing the change
// ID the repo believes the workspace's working copy is at.
//
// It reads with --ignore-working-copy, so it answers for a stale workspace
// too, where every command that touches the working copy is refused. That is
// the case it exists for: a caller about to run WorkspaceUpdateStale can take
// this before and after to see which commit the recovery created, rather than
// guessing from the ones that are there afterwards.
//
// It returns a list because the answer is plural exactly when it matters — a
// rewritten change and a recovered one share an id — and a change can already
// be divergent for reasons of its own, from concurrent operations elsewhere.
// The query goes through change_id() since a bare divergent id is an error in
// a revset.
func (c *Client) WorkingCopyChangeCommitIDs(workspacePath string) ([]string, error) {
	changeID, err := jjOutputString(workspacePath, "jj log working-copy change id",
		"--ignore-working-copy", "log", "-r", "@", "-T", "change_id", "--no-graph")
	if err != nil {
		return nil, err
	}
	if changeID == "" {
		return nil, fmt.Errorf("no working-copy change id")
	}
	output, err := jjOutput(workspacePath, "jj log commit ids",
		"--ignore-working-copy", "log", "--no-graph", "-r", "change_id("+changeID+")", "-T", `commit_id ++ "\n"`)
	if err != nil {
		return nil, err
	}
	return splitTrimmedLines(output), nil
}

// CommitIDAt returns the commit ID at the given revision.
func (c *Client) CommitIDAt(workspacePath, rev string) (string, error) {
	return logFieldAt(workspacePath, rev, "commit_id")
}

// ResolveCommitID returns the one commit revset names, read without
// touching the working copy (--ignore-working-copy): no snapshot is
// taken, so it costs a fraction of an ordinary jj command — the snapshot
// is most of what those cost in a big checkout — and it can run in a
// checkout someone is editing without folding their edits into @. The
// answer is the repo as of its last operation, so @ there means the
// working copy as jj last saw it.
//
// The revset is wrapped in exactly(…, 1): one naming several commits or
// none is an error, where the bare template would print their ids run
// together, or nothing. A caller pinning work to the answer needs one.
func (c *Client) ResolveCommitID(path, revset string) (string, error) {
	if strings.TrimSpace(revset) == "" {
		return "", fmt.Errorf("revset is required")
	}
	return jjOutputString(path, "jj log commit id",
		"--ignore-working-copy", "log", "--no-graph", "-r", "exactly("+revset+", 1)", "-T", "commit_id")
}

// ResolveChangeID returns the change ID of the one commit revset names,
// read without touching the working copy (--ignore-working-copy). Like
// ResolveCommitID, it takes no snapshot, does not fail on a stale
// working copy, and wraps revset in exactly(…, 1) so empty or
// multi-commit revsets return an error.
//
// Prefer ResolveChangeID over ResolveCommitID when a caller wants to pin
// a mutable change across rewrites (for instance by passing
// change_id(<id>) to a subsequent jj new) rather than freezing a single
// historical commit snapshot.
func (c *Client) ResolveChangeID(path, revset string) (string, error) {
	if strings.TrimSpace(revset) == "" {
		return "", fmt.Errorf("revset is required")
	}
	return jjOutputString(path, "jj log change id",
		"--ignore-working-copy", "log", "--no-graph", "-r", "exactly("+revset+", 1)", "-T", "change_id")
}

// DiffStat returns the diff stat between two revisions.
func (c *Client) DiffStat(workspacePath, from, to string) (string, error) {
	output, err := jjCombinedOutput(workspacePath, "jj diff --stat", "diff", "--from", from, "--to", to, "--stat")
	if err != nil {
		return "", err
	}
	return string(output), nil
}

// DescriptionAt returns the description at the given revision.
func (c *Client) DescriptionAt(workspacePath, rev string) (string, error) {
	return logFieldAt(workspacePath, rev, "description")
}

// Snapshot records working copy changes to the current change.
//
// `jj util snapshot`, not the `jj debug snapshot` alias jj deprecated and
// plans to remove: the alias still works, but it prints a deprecation warning
// that lands inside the text of every error this call reports.
func (c *Client) Snapshot(workspacePath string) error {
	return jjRun(workspacePath, "jj util snapshot", "util", "snapshot")
}

// Describe sets the description for the current change.
func (c *Client) Describe(workspacePath, message string) error {
	return describe(workspacePath, message, "describe", "--stdin")
}

// DescribeAt sets the description for the given revision.
func (c *Client) DescribeAt(workspacePath, rev, message string) error {
	return describe(workspacePath, message, "describe", "-r", rev, "--stdin")
}

// Commit commits the current change and leaves a new empty change.
func (c *Client) Commit(workspacePath, message string) error {
	if err := c.Describe(workspacePath, message); err != nil {
		return fmt.Errorf("jj commit: %w", err)
	}
	if _, err := c.NewChange(workspacePath, "@"); err != nil {
		return fmt.Errorf("jj commit: %w", err)
	}
	return nil
}

// IsStaleWorkingCopy reports whether err is jj refusing to work in a
// workspace whose checked-out change was rewritten by an operation run
// somewhere else — from the source repo or another workspace — leaving the
// on-disk copy behind. Recovery is WorkspaceUpdateStale followed by a retry.
//
// jj signals it in the message and nowhere else: the exit status is the same
// 1 every other failure uses, so matching the text is the only way to tell
// this apart from a bad revision or a conflict.
func IsStaleWorkingCopy(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "working copy is stale") ||
		strings.Contains(lower, "workspace is stale")
}

// WorkspaceUpdateStale updates a stale working copy.
func (c *Client) WorkspaceUpdateStale(workspacePath string) error {
	return jjRun(workspacePath, "jj workspace update-stale", "workspace", "update-stale")
}

// RecoverStaleWorkingCopy updates a stale working copy and gives the work it
// preserves a name.
//
// update-stale replaces what is on disk, but it does not lose it: it snapshots
// the disk into a divergent commit under the workspace change's own id, then
// checks out the rewritten commit. Ignored files are in no tree, so the
// checkout leaves them where they are. When the disk held nothing jj had not
// already seen — the common case, since staleness lands in bulk on idle
// workspaces — no commit is made.
//
// When it did, that commit is the only record of the work, and left alone it
// is an undescribed head under a change id that now has two commits, which no
// one would recognize as their own last writes. A non-empty, undescribed
// commit the recovery created is described as recoveredDescription.
//
// Only a commit this recovery created is named, which is why the change's
// commits are read before update-stale as well as after. A change can be
// divergent for reasons of its own — two concurrent operations elsewhere
// rewriting it — and describing one of those would put this workspace's name
// on an unrelated commit; DescribeAt also rewrites what it describes and
// rebases its descendants, so a repair for one stale workspace could stale
// another. A commit that already carries a description is the session's own
// change, rewritten rather than recovered, and keeps its author's words.
//
// Naming is best-effort: it runs inside a recovery the caller did not ask
// for, and failing to label the commit is no reason to fail the recovery that
// saved it. The returned error is update-stale's alone.
func (c *Client) RecoverStaleWorkingCopy(workspacePath, recoveredDescription string) error {
	before, beforeErr := c.WorkingCopyChangeCommitIDs(workspacePath)
	if err := c.WorkspaceUpdateStale(workspacePath); err != nil {
		return err
	}
	if beforeErr != nil {
		return nil
	}
	after, err := c.WorkingCopyChangeCommitIDs(workspacePath)
	if err != nil {
		return nil
	}
	for _, commit := range after {
		if slices.Contains(before, commit) {
			continue
		}
		if empty, err := c.ChangeEmptyAt(workspacePath, commit); err != nil || empty {
			continue
		}
		if desc, err := c.DescriptionAt(workspacePath, commit); err != nil || strings.TrimSpace(desc) != "" {
			continue
		}
		_ = c.DescribeAt(workspacePath, commit, recoveredDescription)
	}
	return nil
}

// WorkspaceForget removes a workspace from the repository without deleting it from disk.
func (c *Client) WorkspaceForget(repoPath, workspaceName string) error {
	return jjRun(repoPath, "jj workspace forget", "workspace", "forget", workspaceName)
}

// FileList returns the tracked files at @ in the given workspace. Paths are
// relative to the workspace root. Gitignored files are excluded.
func (c *Client) FileList(workspacePath string) ([]string, error) {
	output, err := jjOutput(workspacePath, "jj file list", "file", "list")
	if err != nil {
		return nil, err
	}
	return splitTrimmedLines(output), nil
}

// FileShow returns the contents of a file at the given revision.
func (c *Client) FileShow(repoPath, rev, path string) ([]byte, error) {
	output, err := jjCombinedOutput(repoPath, "jj file show", "file", "show", "-r", rev, path)
	if err != nil {
		if isFileNotFoundOutput(output) {
			return nil, ErrFileNotFound
		}
		return nil, err
	}
	return output, nil
}

func isFileNotFoundOutput(output []byte) bool {
	lower := strings.ToLower(string(output))
	return strings.Contains(lower, "no such file") ||
		strings.Contains(lower, "no such path") ||
		strings.Contains(lower, "path does not exist") ||
		strings.Contains(lower, "path doesn't exist")
}

// ConflictedInRange returns change IDs with conflicts in the given revset.
func (c *Client) ConflictedInRange(workspacePath, revset string) ([]string, error) {
	return logLinesForRevset(workspacePath, revset, `if(conflict, change_id ++ "\n")`, "jj log conflicts")
}

// HasConflicts reports whether the revision has any conflicts.
func (c *Client) HasConflicts(workspacePath, rev string) (bool, error) {
	output, err := jjOutputString(workspacePath, "jj log conflict", "log", "--no-graph", "-r", rev, "-T", "conflict")
	if err != nil {
		return false, err
	}
	return output == "true", nil
}

// Squash squashes the current change into its parent.
func (c *Client) Squash(workspacePath string) error {
	cmd := jjCmd(workspacePath, "squash", "-m", "squash")
	cmd.Env = append(os.Environ(),
		"JJ_EDITOR=true",
		"EDITOR=true",
		"VISUAL=true",
	)
	return runCombinedOutput(cmd, "jj squash")
}

// SquashInto moves the changes to the given paths from one revision
// into another, keeping the destination's description. The revisions
// may be any ancestor/descendant pair; commits between them are
// rewritten in place, and a source emptied by the move is abandoned.
func (c *Client) SquashInto(workspacePath, from, into string, paths []string) error {
	if len(paths) == 0 {
		return fmt.Errorf("jj squash: at least one path is required")
	}
	args := append([]string{"squash", "--from", from, "--into", into, "--use-destination-message"}, paths...)
	return jjRun(workspacePath, "jj squash", args...)
}

// Abandon abandons all revisions in the given revset. Abandoning an empty
// revset is a no-op.
func (c *Client) Abandon(workspacePath, revset string) error {
	return jjRun(workspacePath, "jj abandon", "abandon", "-r", revset)
}

// SeriesLog returns the jj log for the patch series from fork_point(@|main) to @-.
// The output includes commit descriptions and diff stats.
// Returns an empty string if there are no commits in the series (including when
// jj outputs "No revisions to show").
func (c *Client) SeriesLog(workspacePath string) (string, error) {
	output, err := jjOutputString(workspacePath, "jj log series", "log", "-r", "fork_point(@|main)..@-", "--no-graph", "--stat")
	if err != nil {
		return "", err
	}
	// jj outputs "No revisions to show" when the revset is empty; treat this as
	// an empty series rather than returning the message.
	if output == "" || output == "No revisions to show" || output == "No revisions to show." {
		return "", nil
	}
	return output, nil
}

// RepoDir returns the repository directory (the .jj/repo store) behind
// the workspace at workspacePath, following the indirection a
// secondary workspace keeps in its .jj/repo file. Every workspace of a
// repo resolves to the same directory, which makes it the place to
// key anything that must be one-per-repo across workspaces — the op
// log, and so the view of remote bookmarks, is shared at this level.
func (c *Client) RepoDir(workspacePath string) (string, error) {
	repo := filepath.Join(workspacePath, ".jj", "repo")
	info, err := os.Stat(repo)
	if err != nil {
		return "", fmt.Errorf("locating jj repo for %s: %w", workspacePath, err)
	}
	if info.IsDir() {
		return repo, nil
	}
	target, err := os.ReadFile(repo)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", repo, err)
	}
	path := strings.TrimSpace(string(target))
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(repo), path)
	}
	return filepath.Clean(path), nil
}

// OpHeadsDir returns the directory holding the repo's operation heads,
// in the store RepoDir finds. Every operation on the repo, from any of
// its workspaces, replaces the heads — the new operation's file goes
// in, the old one's comes out — so the directory's modification time
// changes with each one. A caller watching for the repo to move (a
// fetch moving trunk(), a rebase) can stat it on a short interval for
// nearly nothing and run jj only when it changes.
func (c *Client) OpHeadsDir(workspacePath string) (string, error) {
	repo, err := c.RepoDir(workspacePath)
	if err != nil {
		return "", err
	}
	return filepath.Join(repo, "op_heads", "heads"), nil
}
