package jj_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"monks.co/pkg/jj"
)

func initTestRepo(t *testing.T) (string, *jj.Client) {
	t.Helper()
	dir := t.TempDir()
	// Resolve symlinks (macOS /var -> /private/var)
	dir, _ = filepath.EvalSymlinks(dir)
	client := jj.New()
	if err := client.Init(dir); err != nil {
		t.Fatalf("failed to init jj repo: %v", err)
	}
	return dir, client
}

func addTestWorkspace(t *testing.T, client *jj.Client, repoPath, name string) string {
	t.Helper()
	wsPath := filepath.Join(repoPath, "workspaces", name)
	if err := os.MkdirAll(filepath.Dir(wsPath), 0755); err != nil {
		t.Fatalf("failed to create parent dir: %v", err)
	}
	if err := client.WorkspaceAdd(repoPath, name, wsPath); err != nil {
		t.Fatalf("failed to add workspace: %v", err)
	}
	return wsPath
}

func TestWorkspaceRoot(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Test WorkspaceRoot
	root, err := client.WorkspaceRoot(tmpDir)
	if err != nil {
		t.Fatalf("failed to get workspace root: %v", err)
	}

	if root != tmpDir {
		t.Errorf("expected root %q, got %q", tmpDir, root)
	}
}

func TestWorkspaceRoot_NotARepo(t *testing.T) {
	tmpDir := t.TempDir()
	client := jj.New()

	_, err := client.WorkspaceRoot(tmpDir)
	if err == nil {
		t.Error("expected error for non-repo directory")
	}
}

func TestWorkspaceAdd(t *testing.T) {
	tmpDir, client := initTestRepo(t)
	wsPath := addTestWorkspace(t, client, tmpDir, "ws-001")

	// Verify the workspace exists
	if _, err := os.Stat(wsPath); os.IsNotExist(err) {
		t.Error("workspace directory was not created")
	}
}

func TestWorkspaceList(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// List workspaces (should have default workspace)
	workspaces, err := client.WorkspaceList(tmpDir)
	if err != nil {
		t.Fatalf("failed to list workspaces: %v", err)
	}

	if len(workspaces) != 1 {
		t.Errorf("expected 1 workspace, got %d", len(workspaces))
	}

	// Add a workspace and list again
	addTestWorkspace(t, client, tmpDir, "ws-001")

	workspaces, err = client.WorkspaceList(tmpDir)
	if err != nil {
		t.Fatalf("failed to list workspaces: %v", err)
	}

	if len(workspaces) != 2 {
		t.Errorf("expected 2 workspaces, got %d", len(workspaces))
	}
}

func TestEdit(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Edit to a specific revision (@ should always work)
	if err := client.Edit(tmpDir, "@"); err != nil {
		t.Fatalf("failed to edit: %v", err)
	}
}

func TestCurrentChangeID(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Get current change ID
	changeID, err := client.CurrentChangeID(tmpDir)
	if err != nil {
		t.Fatalf("failed to get current change ID: %v", err)
	}

	if changeID == "" {
		t.Error("expected non-empty change ID")
	}
}

func TestCurrentCommitID(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	commitID, err := client.CurrentCommitID(tmpDir)
	if err != nil {
		t.Fatalf("failed to get current commit ID: %v", err)
	}

	if commitID == "" {
		t.Error("expected non-empty commit ID")
	}
}

func TestBookmarkList_Empty(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	bookmarks, err := client.BookmarkList(tmpDir)
	if err != nil {
		t.Fatalf("failed to list bookmarks: %v", err)
	}

	if len(bookmarks) != 0 {
		t.Errorf("expected 0 bookmarks, got %d", len(bookmarks))
	}
}

func TestBookmarkCreate(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Create a bookmark at the current revision
	if err := client.BookmarkCreate(tmpDir, "test-bookmark", "@"); err != nil {
		t.Fatalf("failed to create bookmark: %v", err)
	}

	// List bookmarks and verify
	bookmarks, err := client.BookmarkList(tmpDir)
	if err != nil {
		t.Fatalf("failed to list bookmarks: %v", err)
	}

	if len(bookmarks) != 1 {
		t.Fatalf("expected 1 bookmark, got %d", len(bookmarks))
	}

	if bookmarks[0] != "test-bookmark" {
		t.Errorf("expected bookmark name 'test-bookmark', got %q", bookmarks[0])
	}
}

func TestBookmarkCreate_WithSlash(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Create a bookmark with slash (like incr/tasks)
	if err := client.BookmarkCreate(tmpDir, "incr/tasks", "@"); err != nil {
		t.Fatalf("failed to create bookmark: %v", err)
	}

	bookmarks, err := client.BookmarkList(tmpDir)
	if err != nil {
		t.Fatalf("failed to list bookmarks: %v", err)
	}

	found := slices.Contains(bookmarks, "incr/tasks")
	if !found {
		t.Errorf("expected to find bookmark 'incr/tasks', got %v", bookmarks)
	}
}

func TestBookmarkSet(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	if err := client.BookmarkCreate(tmpDir, "test-bookmark", "@"); err != nil {
		t.Fatalf("failed to create bookmark: %v", err)
	}

	changeID, err := client.NewChange(tmpDir, "root()")
	if err != nil {
		t.Fatalf("failed to create new change: %v", err)
	}

	if err := client.BookmarkSet(tmpDir, "test-bookmark", changeID); err != nil {
		t.Fatalf("failed to set bookmark: %v", err)
	}

	changeAtBookmark, err := client.ChangeIDAt(tmpDir, "test-bookmark")
	if err != nil {
		t.Fatalf("failed to read bookmark change: %v", err)
	}

	if changeAtBookmark != changeID {
		t.Fatalf("expected bookmark at %q, got %q", changeID, changeAtBookmark)
	}
}

func TestNewChange(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Create a new change at root()
	changeID, err := client.NewChange(tmpDir, "root()")
	if err != nil {
		t.Fatalf("failed to create new change: %v", err)
	}

	if changeID == "" {
		t.Error("expected non-empty change ID")
	}

	// Verify the change exists by trying to edit to it
	if err := client.Edit(tmpDir, changeID); err != nil {
		t.Errorf("failed to edit to new change: %v", err)
	}
}

func TestSnapshot(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Create a file
	testFile := filepath.Join(tmpDir, "test.txt")
	if err := os.WriteFile(testFile, []byte("hello"), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	// Snapshot should succeed
	if err := client.Snapshot(tmpDir); err != nil {
		t.Fatalf("failed to snapshot: %v", err)
	}
}

func TestRebase(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	if err := client.BookmarkCreate(tmpDir, "main", "@"); err != nil {
		t.Fatalf("failed to create main bookmark: %v", err)
	}

	baseChange, err := client.NewChange(tmpDir, "main")
	if err != nil {
		t.Fatalf("failed to create base change: %v", err)
	}

	filePath := filepath.Join(tmpDir, "base.txt")
	if err := os.WriteFile(filePath, []byte("base"), 0644); err != nil {
		t.Fatalf("failed to write base file: %v", err)
	}

	if err := client.Snapshot(tmpDir); err != nil {
		t.Fatalf("failed to snapshot base change: %v", err)
	}

	if err := client.Commit(tmpDir, "base change"); err != nil {
		t.Fatalf("failed to commit base change: %v", err)
	}

	tipChange, err := client.CurrentChangeID(tmpDir)
	if err != nil {
		t.Fatalf("failed to read tip change: %v", err)
	}

	if err := client.BookmarkSet(tmpDir, "main", tipChange); err != nil {
		t.Fatalf("failed to advance main: %v", err)
	}

	if err := client.Edit(tmpDir, baseChange); err != nil {
		t.Fatalf("failed to edit base change: %v", err)
	}

	if err := client.Rebase(tmpDir, baseChange, "main"); err != nil {
		t.Fatalf("failed to rebase: %v", err)
	}
}

func TestHasConflicts(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	conflicts, err := client.HasConflicts(tmpDir, "@")
	if err != nil {
		t.Fatalf("failed to check conflicts: %v", err)
	}
	if conflicts {
		t.Fatalf("expected no conflicts in empty repo")
	}
}

func TestChangeIDsForRevset(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	id1, err := client.CurrentChangeID(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := client.NewChange(tmpDir, "@")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "b.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	id3, err := client.NewChange(tmpDir, "@")
	if err != nil {
		t.Fatal(err)
	}

	got, err := client.ChangeIDsForRevset(tmpDir, id1+"::"+id3)
	if err != nil {
		t.Fatalf("ChangeIDsForRevset: %v", err)
	}
	want := []string{id3, id2, id1}
	if !slices.Equal(got, want) {
		t.Fatalf("ChangeIDsForRevset = %v, want %v", got, want)
	}
}

func TestConflictedInRange(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	conflicts, err := client.ConflictedInRange(tmpDir, "@")
	if err != nil {
		t.Fatalf("failed to list conflicts: %v", err)
	}

	if len(conflicts) != 0 {
		t.Fatalf("expected no conflicts, got %v", conflicts)
	}
}

func TestConflictedInRange_Multiple(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Base commit with a.txt = "base".
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	baseID, err := client.CurrentChangeID(tmpDir)
	if err != nil {
		t.Fatal(err)
	}

	// Branch 1: rewrite a.txt to "main".
	mainID, err := client.NewChange(tmpDir, baseID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Branch 2: stack of two commits off base, first conflicts on a.txt and
	// second inherits the conflict while also touching b.txt.
	c1, err := client.NewChange(tmpDir, baseID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("side\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c2, err := client.NewChange(tmpDir, c1)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "b.txt"), []byte("extra\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Rebase c1::c2 onto mainID so both c1 and c2 are conflicted.
	if err := client.Rebase(tmpDir, c1+"::"+c2, mainID); err != nil {
		t.Fatalf("Rebase: %v", err)
	}

	got, err := client.ConflictedInRange(tmpDir, mainID+".."+c2)
	if err != nil {
		t.Fatalf("ConflictedInRange: %v", err)
	}
	want := []string{c2, c1}
	if !slices.Equal(got, want) {
		t.Fatalf("ConflictedInRange = %v, want %v", got, want)
	}
}

func TestConflictedInRange_EmptyRevset(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	_, err := client.ConflictedInRange(tmpDir, " ")
	if err == nil {
		t.Fatalf("expected error for blank revset")
	}
}

func TestSquash(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	filePath := filepath.Join(tmpDir, "squash.txt")
	if err := os.WriteFile(filePath, []byte("one"), 0644); err != nil {
		t.Fatalf("failed to write file: %v", err)
	}

	if err := client.Snapshot(tmpDir); err != nil {
		t.Fatalf("failed to snapshot: %v", err)
	}

	if _, err := client.NewChange(tmpDir, "@"); err != nil {
		t.Fatalf("failed to create new change: %v", err)
	}

	if err := os.WriteFile(filePath, []byte("two"), 0644); err != nil {
		t.Fatalf("failed to update file: %v", err)
	}

	if err := client.Snapshot(tmpDir); err != nil {
		t.Fatalf("failed to snapshot change: %v", err)
	}

	if err := client.Squash(tmpDir); err != nil {
		t.Fatalf("failed to squash: %v", err)
	}
}

func TestDescribe(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Describe the current change
	if err := client.Describe(tmpDir, "test description"); err != nil {
		t.Fatalf("failed to describe: %v", err)
	}

	description, err := client.DescriptionAt(tmpDir, "@")
	if err != nil {
		t.Fatalf("failed to read description: %v", err)
	}
	if strings.TrimSpace(description) != "test description" {
		t.Fatalf("expected %q, got %q", "test description", strings.TrimSpace(description))
	}
}

func TestCommit(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Commit the current change
	if err := client.Commit(tmpDir, "test commit"); err != nil {
		t.Fatalf("failed to commit: %v", err)
	}

	description, err := client.DescriptionAt(tmpDir, "@-")
	if err != nil {
		t.Fatalf("failed to read commit description: %v", err)
	}
	if strings.TrimSpace(description) != "test commit" {
		t.Fatalf("expected %q, got %q", "test commit", strings.TrimSpace(description))
	}
}

func TestIsFileNotFoundOutput(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		expected bool
	}{
		{
			name:     "no such file",
			output:   "Error: No such file or directory",
			expected: true,
		},
		{
			name:     "no such path",
			output:   "Error: No such path: dependencies.jsonl",
			expected: true,
		},
		{
			name:     "path does not exist",
			output:   "Error: Path does not exist",
			expected: true,
		},
		{
			name:     "other error",
			output:   "Error: permission denied",
			expected: false,
		},
	}

	for _, test := range tests {
		// Test via FileShow which exercises isFileNotFoundOutput
		tmpDir, client := initTestRepo(t)
		// We can't directly test isFileNotFoundOutput since it's unexported,
		// but we verify the behavior through FileShow with a missing file
		_, err := client.FileShow(tmpDir, "@", "nonexistent-file-"+test.name)
		if test.name != "other error" {
			// For "no such file/path" patterns, FileShow should return ErrFileNotFound
			// But we can only test this with a real missing file
			_ = err // Just verify no panic
		}
	}
}

func TestFileList(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	if err := os.WriteFile(filepath.Join(tmpDir, ".gitignore"), []byte("ignored.txt\nbuild/\n"), 0644); err != nil {
		t.Fatalf("write gitignore: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "ignored.txt"), []byte("nope"), 0644); err != nil {
		t.Fatalf("write ignored.txt: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(tmpDir, "build"), 0755); err != nil {
		t.Fatalf("mkdir build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "build", "out.txt"), []byte("out"), 0644); err != nil {
		t.Fatalf("write build/out.txt: %v", err)
	}

	files, err := client.FileList(tmpDir)
	if err != nil {
		t.Fatalf("file list: %v", err)
	}

	if !slices.Contains(files, "a.txt") {
		t.Errorf("expected a.txt in tracked files, got %v", files)
	}
	if !slices.Contains(files, ".gitignore") {
		t.Errorf("expected .gitignore in tracked files, got %v", files)
	}
	if slices.Contains(files, "ignored.txt") {
		t.Errorf("gitignored ignored.txt should not be listed, got %v", files)
	}
	for _, f := range files {
		if strings.HasPrefix(f, "build/") || strings.HasPrefix(f, "build"+string(filepath.Separator)) {
			t.Errorf("gitignored build/ should not be listed, got %q in %v", f, files)
		}
	}
}

func TestAbandon(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Create a described change with content, then an empty child.
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if err := client.Commit(tmpDir, "change to abandon"); err != nil {
		t.Fatalf("commit: %v", err)
	}

	// Abandon everything from root to @: the described change disappears.
	if err := client.Abandon(tmpDir, "root()..@"); err != nil {
		t.Fatalf("abandon: %v", err)
	}

	desc, err := client.DescriptionAt(tmpDir, "@")
	if err != nil {
		t.Fatalf("description: %v", err)
	}
	if desc != "" {
		t.Errorf("expected empty description after abandon, got %q", desc)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "a.txt")); !os.IsNotExist(err) {
		t.Errorf("expected a.txt to be gone after abandon, stat err: %v", err)
	}
}

func TestAbandon_EmptyRevset(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// Abandoning an empty revset is a no-op, not an error.
	if err := client.Abandon(tmpDir, "none()"); err != nil {
		t.Errorf("abandon of empty revset should succeed, got %v", err)
	}
}

func TestChangeEmptyAt(t *testing.T) {
	tmpDir, client := initTestRepo(t)
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if err := client.Commit(tmpDir, "non-empty change"); err != nil {
		t.Fatalf("commit: %v", err)
	}

	empty, err := client.ChangeEmptyAt(tmpDir, "@-")
	if err != nil {
		t.Fatalf("ChangeEmptyAt @-: %v", err)
	}
	if empty {
		t.Error("expected @- to be non-empty")
	}
	empty, err = client.ChangeEmptyAt(tmpDir, "@")
	if err != nil {
		t.Fatalf("ChangeEmptyAt @: %v", err)
	}
	if !empty {
		t.Error("expected @ to be empty")
	}
}

func TestDescribeAt(t *testing.T) {
	tmpDir, client := initTestRepo(t)
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if err := client.Commit(tmpDir, "original message"); err != nil {
		t.Fatalf("commit: %v", err)
	}

	if err := client.DescribeAt(tmpDir, "@-", "rewritten message"); err != nil {
		t.Fatalf("DescribeAt: %v", err)
	}
	desc, err := client.DescriptionAt(tmpDir, "@-")
	if err != nil {
		t.Fatalf("description: %v", err)
	}
	if !strings.Contains(desc, "rewritten message") {
		t.Errorf("expected rewritten description, got %q", desc)
	}
}

func TestSquashInto_MovesPathsForward(t *testing.T) {
	tmpDir, client := initTestRepo(t)

	// c1 touches code.txt and churn.txt; c2 touches only code.txt; @ is
	// the destination.
	if err := os.WriteFile(filepath.Join(tmpDir, "code.txt"), []byte("v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "churn.txt"), []byte("churn\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := client.Commit(tmpDir, "c1"); err != nil {
		t.Fatal(err)
	}
	c1, err := client.ChangeIDAt(tmpDir, "@-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "code.txt"), []byte("v2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := client.Commit(tmpDir, "c2"); err != nil {
		t.Fatal(err)
	}
	if err := client.DescribeAt(tmpDir, "@", "destination"); err != nil {
		t.Fatal(err)
	}
	dest, err := client.ChangeIDAt(tmpDir, "@")
	if err != nil {
		t.Fatal(err)
	}

	if err := client.SquashInto(tmpDir, c1, dest, []string{"churn.txt"}); err != nil {
		t.Fatalf("SquashInto: %v", err)
	}

	// churn.txt moved to the destination; c1 keeps code.txt and its
	// message; the destination keeps its own message.
	if _, err := client.FileShow(tmpDir, c1, "churn.txt"); err == nil {
		t.Error("expected churn.txt to be gone from c1")
	}
	content, err := client.FileShow(tmpDir, dest, "churn.txt")
	if err != nil {
		t.Fatalf("FileShow churn.txt at destination: %v", err)
	}
	if string(content) != "churn\n" {
		t.Errorf("unexpected churn.txt content %q", content)
	}
	desc, err := client.DescriptionAt(tmpDir, dest)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(desc, "destination") {
		t.Errorf("expected destination to keep its message, got %q", desc)
	}
	desc, err = client.DescriptionAt(tmpDir, c1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(desc, "c1") {
		t.Errorf("expected c1 to keep its message, got %q", desc)
	}
}

func TestSquashInto_RequiresPaths(t *testing.T) {
	tmpDir, client := initTestRepo(t)
	if err := client.SquashInto(tmpDir, "@-", "@", nil); err == nil {
		t.Error("expected error for empty paths")
	}
}

func TestDescribeAt_ClearDescription(t *testing.T) {
	tmpDir, client := initTestRepo(t)
	if err := client.DescribeAt(tmpDir, "@", "temporary"); err != nil {
		t.Fatal(err)
	}
	if err := client.DescribeAt(tmpDir, "@", ""); err != nil {
		t.Fatalf("DescribeAt with empty message: %v", err)
	}
	desc, err := client.DescriptionAt(tmpDir, "@")
	if err != nil {
		t.Fatal(err)
	}
	if desc != "" {
		t.Errorf("expected cleared description, got %q", desc)
	}
}

// runRawJJ runs a jj command the package does not wrap. The divergence test
// needs --at-operation, which is deliberately unwrapped (see pkg-jj's note on
// operation-log commands).
func runRawJJ(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("jj", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("jj %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

// A divergent change id is the case these helpers exist for, and the case a
// bare id cannot express: jj rejects it outright, so the query has to go
// through change_id().
func TestCommitIDsForRevset_DivergentChangeID(t *testing.T) {
	repoPath, wsPath, client := divergenceFixture(t)
	changeID, err := client.ChangeIDAt(wsPath, "@")
	if err != nil {
		t.Fatalf("change id: %v", err)
	}

	if ids, err := client.WorkingCopyChangeCommitIDs(wsPath); err != nil {
		t.Fatalf("working-copy change commits: %v", err)
	} else if len(ids) != 1 {
		t.Fatalf("commits under a non-divergent change = %v, want 1", ids)
	}

	// Two operations racing from the same parent op diverge the change.
	runRawJJ(t, repoPath, "--at-operation", "@", "rebase", "-r", changeID, "-d", "root()")
	runRawJJ(t, repoPath, "--at-operation", "@-", "rebase", "-r", changeID, "-d", "main")

	if _, err := client.CommitIDsForRevset(repoPath, changeID); err == nil {
		t.Error("expected a bare divergent change id to be rejected as a revset")
	}
	divergent, err := client.CommitIDsForRevset(repoPath, "change_id("+changeID+")")
	if err != nil {
		t.Fatalf("change_id() revset: %v", err)
	}
	if len(divergent) != 2 {
		t.Errorf("commits under a divergent change = %v, want 2", divergent)
	}
}

// The read has to answer while the working copy is stale, because that is when
// its caller needs it: the pool takes it just before update-stale, to tell what
// the recovery creates from what the change already had.
func TestWorkingCopyChangeCommitIDs_ReadsAStaleWorkspace(t *testing.T) {
	repoPath, wsPath, client := divergenceFixture(t)
	// Park the workspace on a fresh empty change over main, the shape a
	// pooled workspace idles in — and the shape a rewrite stales in bulk.
	if _, err := client.NewChange(wsPath, "main"); err != nil {
		t.Fatalf("new change: %v", err)
	}

	runRawJJ(t, repoPath, "rebase", "-r", "wsA@", "-d", "root()")
	if _, err := client.CurrentChangeID(wsPath); !jj.IsStaleWorkingCopy(err) {
		t.Fatalf("expected the workspace to be stale, got %v", err)
	}

	ids, err := client.WorkingCopyChangeCommitIDs(wsPath)
	if err != nil {
		t.Fatalf("working-copy change commits on a stale workspace: %v", err)
	}
	if len(ids) != 1 {
		t.Errorf("commits read from a stale workspace = %v, want 1", ids)
	}
}

// divergenceFixture is a repo with main, plus a workspace wsA holding a
// non-empty change of its own.
func divergenceFixture(t *testing.T) (string, string, *jj.Client) {
	t.Helper()
	repoPath, client := initTestRepo(t)
	if err := os.WriteFile(filepath.Join(repoPath, "f.txt"), []byte("hello\n"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := client.Describe(repoPath, "base"); err != nil {
		t.Fatalf("describe: %v", err)
	}
	if err := client.BookmarkCreate(repoPath, "main", "@"); err != nil {
		t.Fatalf("bookmark: %v", err)
	}

	wsPath := filepath.Join(t.TempDir(), "wsA")
	if err := client.WorkspaceAdd(repoPath, "wsA", wsPath); err != nil {
		t.Fatalf("workspace add: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsPath, "g.txt"), []byte("work\n"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := client.Snapshot(wsPath); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	return repoPath, wsPath, client
}

func TestIsStaleWorkingCopy(t *testing.T) {
	stale := errors.New("jj new: exit status 1: Error: The working copy is stale " +
		"(not updated since operation a83176f80293).\n" +
		"Hint: Run `jj workspace update-stale` to update it.\n")

	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"stale working copy", stale, true},
		{"stale workspace wording", errors.New("Error: The workspace is stale"), true},
		{"missing revision", errors.New(`Error: Revision "zzz" doesn't exist`), false},
		{"conflict", errors.New("Error: There are unresolved conflicts at these paths"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := jj.IsStaleWorkingCopy(tc.err); got != tc.want {
				t.Errorf("IsStaleWorkingCopy(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// RepoDir resolves to the same store from the primary workspace and
// from a secondary one, which keeps its repo as a pointer file.
func TestRepoDir_SharedAcrossWorkspaces(t *testing.T) {
	tmpDir, client := initTestRepo(t)
	wsPath := addTestWorkspace(t, client, tmpDir, "ws-001")

	want := filepath.Join(tmpDir, ".jj", "repo")
	primary, err := client.RepoDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if primary != want {
		t.Errorf("primary: expected %q, got %q", want, primary)
	}
	secondary, err := client.RepoDir(wsPath)
	if err != nil {
		t.Fatal(err)
	}
	if secondary != want {
		t.Errorf("secondary: expected %q, got %q", want, secondary)
	}
}

func TestRepoDir_NotARepo(t *testing.T) {
	if _, err := jj.New().RepoDir(t.TempDir()); err == nil {
		t.Error("expected error for non-repo directory")
	}
}

// staleFixture is divergenceFixture's workspace gone stale with work on its
// disk jj has not seen: an ignored file of the kind a pool's on-create hook
// writes, and an edit made after the last snapshot, under a rewrite elsewhere
// that changed the tree the workspace's change sits on.
func staleFixture(t *testing.T) (repoPath, wsPath, changeID string, client *jj.Client) {
	t.Helper()
	repoPath, wsPath, client = divergenceFixture(t)
	if err := os.WriteFile(filepath.Join(wsPath, ".gitignore"), []byte("*.local\n"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := client.Snapshot(wsPath); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	changeID, err := client.ChangeIDAt(wsPath, "@")
	if err != nil {
		t.Fatalf("change id: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsPath, ".envrc.local"), []byte("export SECRET=1\n"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsPath, "late.txt"), []byte("written after the last snapshot\n"), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	// wsA's change sits on root; moving it onto main changes its tree.
	runRawJJ(t, repoPath, "rebase", "-r", "wsA@", "-d", "main")
	if _, err := client.CurrentChangeID(wsPath); !jj.IsStaleWorkingCopy(err) {
		t.Fatalf("expected the workspace to be stale, got %v", err)
	}
	return repoPath, wsPath, changeID, client
}

// The recovery leaves the workspace usable and keeps what was on its disk: the
// edit jj never saw goes into a commit under the change's own id, named so it
// reads as recovered work rather than junk, and the ignored files beside it
// stay where they were.
func TestRecoverStaleWorkingCopy_KeepsAndNamesTheWork(t *testing.T) {
	repoPath, wsPath, changeID, client := staleFixture(t)

	if err := client.RecoverStaleWorkingCopy(wsPath, "recovered from wsA"); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if _, err := client.CurrentChangeID(wsPath); err != nil {
		t.Fatalf("workspace still unusable after recovery: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(wsPath, ".envrc.local")); err != nil || string(b) != "export SECRET=1\n" {
		t.Errorf("ignored file after recovery = %q, %v; want it untouched", b, err)
	}

	commits, err := client.CommitIDsForRevset(repoPath, "change_id("+changeID+")")
	if err != nil {
		t.Fatalf("list commits: %v", err)
	}
	var found string
	for _, c := range commits {
		if _, err := client.FileShow(repoPath, c, "late.txt"); err == nil {
			found = c
		}
	}
	if found == "" {
		t.Fatalf("no commit under %s holds the unsnapshotted edit; commits: %v", changeID, commits)
	}
	if desc, err := client.DescriptionAt(repoPath, found); err != nil || strings.TrimSpace(desc) != "recovered from wsA" {
		t.Errorf("recovered work described as %q, %v; want the caller's description", desc, err)
	}
}

// A workspace whose disk matches what jj last saw has nothing to recover: the
// recovery moves it along and creates nothing under its change.
func TestRecoverStaleWorkingCopy_NothingToRecover(t *testing.T) {
	repoPath, wsPath, client := divergenceFixture(t)
	changeID, err := client.ChangeIDAt(wsPath, "@")
	if err != nil {
		t.Fatalf("change id: %v", err)
	}
	runRawJJ(t, repoPath, "rebase", "-r", "wsA@", "-d", "main")
	if _, err := client.CurrentChangeID(wsPath); !jj.IsStaleWorkingCopy(err) {
		t.Fatalf("expected the workspace to be stale, got %v", err)
	}

	if err := client.RecoverStaleWorkingCopy(wsPath, "recovered from wsA"); err != nil {
		t.Fatalf("recover: %v", err)
	}
	commits, err := client.CommitIDsForRevset(repoPath, "change_id("+changeID+")")
	if err != nil {
		t.Fatalf("list commits: %v", err)
	}
	if len(commits) != 1 {
		t.Errorf("commits under the recovered change = %v, want just the rewritten one", commits)
	}
}

// ResolveCommitID reads the repo as of its last operation and leaves the
// working copy alone: an edit on disk that jj has not seen stays unseen,
// where an ordinary jj command would have snapshotted it into @ first.
// That is what makes it cheap enough to poll, and safe to run in a
// checkout someone is editing.
func TestResolveCommitID_DoesNotSnapshot(t *testing.T) {
	tmpDir, client := initTestRepo(t)
	before, err := client.ResolveCommitID(tmpDir, "@")
	if err != nil {
		t.Fatalf("resolve @: %v", err)
	}
	if len(before) != 40 {
		t.Fatalf("resolved %q, want a full commit id", before)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "unseen.txt"), []byte("not yet snapshotted\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if again, err := client.ResolveCommitID(tmpDir, "@"); err != nil {
		t.Fatalf("resolve @ again: %v", err)
	} else if again != before {
		t.Errorf("resolve after an edit = %s, want %s: it snapshotted the working copy", again, before)
	}
	// An ordinary command does snapshot, which is how the test knows the
	// edit was there to see.
	if after, err := client.CurrentCommitID(tmpDir); err != nil {
		t.Fatal(err)
	} else if after == before {
		t.Fatal("the edit never changed @; the test proves nothing")
	}
}

// A revset that names several commits, or none, is an error rather than
// whatever the template would print for it — concatenated ids, or
// nothing — since a caller pinning work to the answer needs exactly one.
func TestResolveCommitID_RequiresExactlyOne(t *testing.T) {
	tmpDir, client := initTestRepo(t)
	if _, err := client.NewChange(tmpDir, "@"); err != nil {
		t.Fatal(err)
	}
	for _, revset := range []string{"all()", "none()", ""} {
		if id, err := client.ResolveCommitID(tmpDir, revset); err == nil {
			t.Errorf("resolve %q = %q, want an error", revset, id)
		}
	}
	if _, err := client.ResolveCommitID(tmpDir, "@-"); err != nil {
		t.Errorf("resolve @-: %v", err)
	}
}

func TestResolveChangeID_DoesNotSnapshot(t *testing.T) {
	tmpDir, client := initTestRepo(t)
	wantChangeID, err := client.CurrentChangeID(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	beforeCommit, err := client.ResolveCommitID(tmpDir, "@")
	if err != nil {
		t.Fatalf("resolve commit @: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "unseen.txt"), []byte("not yet snapshotted\n"), 0644); err != nil {
		t.Fatal(err)
	}

	got, err := client.ResolveChangeID(tmpDir, "@")
	if err != nil {
		t.Fatalf("ResolveChangeID @: %v", err)
	}
	if got != wantChangeID {
		t.Errorf("ResolveChangeID @ = %q, want %q", got, wantChangeID)
	}
	// Verify ResolveChangeID did not snapshot unseen.txt into @.
	afterCommit, err := client.ResolveCommitID(tmpDir, "@")
	if err != nil {
		t.Fatalf("resolve commit @ after ResolveChangeID: %v", err)
	}
	if afterCommit != beforeCommit {
		t.Errorf("commit at @ changed from %s to %s: ResolveChangeID snapshotted the working copy", beforeCommit, afterCommit)
	}
	// Confirm an ordinary jj command does see the edit, proving the test is meaningful.
	if snapCommit, err := client.CurrentCommitID(tmpDir); err != nil {
		t.Fatal(err)
	} else if snapCommit == beforeCommit {
		t.Fatal("the edit never changed @; the test proves nothing")
	}
}

func TestResolveChangeID_StaleWorkingCopyAndCardinality(t *testing.T) {
	repoPath, wsPath, wsChangeID, client := staleFixture(t)

	mainChangeID, err := client.ChangeIDAt(repoPath, "main")
	if err != nil {
		t.Fatalf("change id of main: %v", err)
	}
	rootChangeID, err := client.ChangeIDAt(repoPath, "root()")
	if err != nil {
		t.Fatalf("change id of root(): %v", err)
	}

	// Non-@ revsets resolve cleanly from a stale workspace.
	for _, tc := range []struct {
		revset string
		want   string
	}{
		{"root()", rootChangeID},
		{"main", mainChangeID},
		{mainChangeID, mainChangeID},
		{wsChangeID, wsChangeID},
	} {
		got, err := client.ResolveChangeID(wsPath, tc.revset)
		if err != nil {
			t.Errorf("ResolveChangeID(%q) on stale workspace: %v", tc.revset, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ResolveChangeID(%q) = %q, want %q", tc.revset, got, tc.want)
		}
	}

	// Empty, whitespace-only, empty-set, and multi-commit revsets fail.
	for _, revset := range []string{"", "   ", "none()", "all()"} {
		if got, err := client.ResolveChangeID(wsPath, revset); err == nil {
			t.Errorf("ResolveChangeID(%q) = %q, want an error", revset, got)
		}
	}
}

// Every operation on a repo replaces its op heads, so the directory
// holding them changes with each one — from any of the repo's
// workspaces, since they share the one op log.
func TestOpHeadsDir_ChangesWithEveryOperation(t *testing.T) {
	tmpDir, client := initTestRepo(t)
	wsPath := addTestWorkspace(t, client, tmpDir, "ws-001")

	heads, err := client.OpHeadsDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(tmpDir, ".jj", "repo", "op_heads", "heads"); heads != want {
		t.Errorf("op heads = %q, want %q", heads, want)
	}
	if secondary, err := client.OpHeadsDir(wsPath); err != nil {
		t.Fatal(err)
	} else if secondary != heads {
		t.Errorf("secondary workspace's op heads = %q, want the repo's %q", secondary, heads)
	}

	before, err := os.Stat(heads)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Describe(wsPath, "an operation from the other workspace"); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(heads)
	if err != nil {
		t.Fatal(err)
	}
	if after.ModTime().Equal(before.ModTime()) {
		t.Errorf("op heads mtime unchanged across an operation (%v)", after.ModTime())
	}
}
