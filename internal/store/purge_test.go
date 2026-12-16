package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A project's purge removes its notes and pages from the tree and the index, keeps their text in git, and leaves
// every other project alone.
func TestPurgeRemovesOneProjectAndKeepsItsTextInGit(t *testing.T) {
	st, repo := slowStore(t)
	ctx := context.Background()
	gone, _ := st.Learn(ctx, "A note of the project that is deleted.", "doomed", "", "")
	kept, _ := st.Learn(ctx, "A note of another project.", "other", "", "")
	os.MkdirAll(filepath.Join(repo, "wiki", "doomed"), 0o755)
	os.WriteFile(filepath.Join(repo, "wiki", "doomed", "Pump.md"), []byte("# Pump\n\nA page of the deleted project.\n"), 0o644)
	if err := st.DB.Upsert(repo, "wiki/doomed/Pump.md"); err != nil {
		t.Fatal(err)
	}
	out, err := st.Purge(ctx, "doomed")
	if err != nil || !strings.Contains(out, "2 notes") {
		t.Fatalf("%q %v", out, err)
	}
	var n int
	st.DB.QueryRow(`SELECT count(*) FROM nodes WHERE project='doomed'`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d nodes of the purged project are still indexed", n)
	}
	for _, rel := range []string{"notes/doomed/" + gone + ".md", "wiki/doomed/Pump.md"} {
		if _, err := os.Stat(filepath.Join(repo, rel)); !os.IsNotExist(err) {
			t.Fatalf("%s is still on disk", rel)
		}
	}
	st.Commit.Flush()
	if !strings.Contains(gitOut(t, repo, "log", "-p", "--all", "--", "notes/doomed/"+gone+".md"), "project that is deleted") {
		t.Fatal("the purged note's text is in no commit")
	}
	if _, err := os.Stat(filepath.Join(repo, "notes", "other", kept+".md")); err != nil {
		t.Fatal("the other project's note went too")
	}
	if out, err := st.Purge(ctx, "doomed"); err != nil || !strings.Contains(out, "0 notes") {
		t.Fatalf("a second purge: %q %v", out, err)
	}
}
