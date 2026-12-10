package jj

import (
	"regexp"
	"strings"
)

// GitRemoteAdd adds a named git remote to the repository.
func (c *Client) GitRemoteAdd(workspacePath, name, url string) error {
	return jjRun(workspacePath, "jj git remote add", "git", "remote", "add", name, url)
}

// GitClone clones a git repository into dest as a jj repo.
//
// Post-clone state varies by jj version: older jj tracks the default
// bookmark and checks it out; newer jj leaves it untracked and may
// leave the working copy on root. Callers that need a working checkout
// should follow with BookmarkTrack and a new change on the bookmark.
func (c *Client) GitClone(url, dest string) error {
	return jjRun("", "jj git clone", "git", "clone", url, dest)
}

// BookmarkTrack makes the local bookmark track the remote bookmark of
// the same name, so BookmarkSet + GitPush move the remote bookmark.
func (c *Client) BookmarkTrack(workspacePath, name, remote string) error {
	return jjRun(workspacePath, "jj bookmark track", "bookmark", "track", name, "--remote", remote)
}

// GitFetch fetches from the default remote.
func (c *Client) GitFetch(workspacePath string) error {
	return jjRun(workspacePath, "jj git fetch", "git", "fetch")
}

// GitPush pushes the named bookmark to the remote. It fails if the
// remote bookmark has moved since the last fetch (jj refuses to push
// over unexpected remote changes), which callers use to detect races —
// but not races with sibling workspaces of the same repo: workspaces
// share the op log, so a sibling's fetch or push moves the tracked
// remote position for this workspace too, and a stale push then reads
// as an accepted sideways move rather than a refusal. Callers who
// need cross-workspace safety must serialize around the shared repo
// (see RepoDir); land does.
//
// It adapts to jj's bookmark-tracking behavior across versions.
// Pushing a bookmark new to the remote needs --allow-new on older jj,
// while newer jj has removed the flag and allows new bookmarks by
// default. Newer jj also no longer auto-tracks remote bookmarks, so
// pushing an untracked local bookmark over an existing remote one is
// refused; GitPush tracks it and retries.
func (c *Client) GitPush(workspacePath, bookmark string) error {
	err := c.gitPushOnce(workspacePath, bookmark)
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "--allow-new") {
		return jjRun(workspacePath, "jj git push", "git", "push", "--bookmark", bookmark, "--allow-new")
	}
	if m := nonTrackingPattern(bookmark).FindStringSubmatch(err.Error()); m != nil {
		// Tracking merges the local and remote positions with no
		// common base, which conflicts the bookmark whenever they
		// differ. The local position is the caller's intent, so
		// capture it first and re-set after tracking.
		pos, err := c.CommitIDAt(workspacePath, bookmark)
		if err != nil {
			return err
		}
		if err := c.BookmarkTrack(workspacePath, bookmark, m[1]); err != nil {
			return err
		}
		if err := c.BookmarkSet(workspacePath, bookmark, pos); err != nil {
			return err
		}
		return c.gitPushOnce(workspacePath, bookmark)
	}
	return err
}

func (c *Client) gitPushOnce(workspacePath, bookmark string) error {
	return jjRun(workspacePath, "jj git push", "git", "push", "--bookmark", bookmark)
}

// nonTrackingPattern matches jj's refusal to push an untracked local
// bookmark over an existing remote one, capturing the remote name.
func nonTrackingPattern(bookmark string) *regexp.Regexp {
	return regexp.MustCompile(`Non-tracking remote bookmark ` + regexp.QuoteMeta(bookmark) + `@(\S+) exists`)
}

// LogTemplate returns the output of jj log over the given revset with
// the given template, without the graph.
func (c *Client) LogTemplate(workspacePath, revset, template string) (string, error) {
	output, err := jjOutput(workspacePath, "jj log", "log", "--no-graph", "-r", revset, "-T", template)
	if err != nil {
		return "", err
	}
	return string(output), nil
}
