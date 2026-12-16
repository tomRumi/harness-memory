package store

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"github.com/tomRumi/harness-memory/internal/md"
	"github.com/tomRumi/harness-memory/internal/wiki"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// DetID derives a stable id from the text, laid out like a UUID: sha1 over the parts joined by NUL
// so the same note always has the same id.
func DetID(prefix string, parts ...string) string {
	h := sha1.Sum([]byte(strings.Join(append([]string{prefix}, parts...), "\x00")))
	x := fmt.Sprintf("%x", h)
	return x[:8] + "-" + x[8:12] + "-" + x[12:16] + "-" + x[16:20] + "-" + x[20:32]
}

// Writer says who a write is made by when an access token makes it (nil: open mode, no author, no status). A staged
// writer's notes wait for a check (status unverified) and it may replace or retire only notes that still wait and
// carry its own author name.
type Writer struct {
	Author string
	Staged bool
}

// Unverified is the status of a note that has not been checked.
const Unverified = "unverified"

// Learn is LearnAs in open mode.
func (s *Store) Learn(ctx context.Context, text, proj, kind, supersedes string) (string, error) {
	return s.LearnAs(ctx, text, proj, kind, supersedes, nil)
}

// LearnAs deposits one note and returns its id plus a short remark for the caller. It is idempotent: the same text
// returns the same id and changes nothing (the remark then says if the stored note is unverified).
func (s *Store) LearnAs(ctx context.Context, text, proj, kind, supersedes string, w *Writer) (out string, err error) {
	proj, err = project(proj)
	if err != nil {
		return "", err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("refusing to store an empty learning")
	}
	if !hasLetterOrDigit(text) {
		return "", fmt.Errorf("nothing to remember: the text has no letter or digit")
	}
	if err := s.checkSecret(proj, text, kind); err != nil {
		return "", err
	}
	id := DetID("mem", text) // from the full text: two notes that differ only after the cut are two notes
	cut := ""
	if r := []rune(text); len(r) > MaxNote {
		text = string(r[:MaxNote-3]) + "…"
		cut = fmt.Sprintf(" || cut to %d characters", MaxNote)
	}
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "learning"
	}
	rel := "notes/" + proj + "/" + id + ".md"
	err = s.Do(func(tx *Tx) error {
		out = id + cut
		if raw, err := os.ReadFile(filepath.Join(s.Repo, rel)); err == nil {
			s.Event("learn_dup", id, proj, "")
			if md.Parse(raw).Str("status") == Unverified {
				out += " || already stored, and it is unverified: it has not been checked yet"
			}
			note, err := s.supersede(tx, strings.TrimSpace(supersedes), proj, id, w)
			if err != nil {
				return err
			}
			out += note
			tx.Finish(ctx, "")
			return nil
		}
		fm := map[string]any{"kind": kind, "created": time.Now().UTC().Format(time.RFC3339Nano), "source": "learn"}
		if w != nil {
			fm["author"] = w.Author
			if w.Staged {
				fm["status"] = Unverified
			}
		}
		if err := tx.Write(rel, md.Render(fm, text)); err != nil {
			return err
		}
		note, err := s.supersede(tx, strings.TrimSpace(supersedes), proj, id, w)
		if err != nil {
			return err
		}
		out = id + cut + note
		tx.Event("learn", id, proj, kind)
		tx.Finish(ctx, "")
		return nil
	})
	if err != nil {
		return "", err
	}
	return out, nil
}

// supersede deletes the single note whose id starts with prefix (inside tx) and returns the remark for the caller. A
// staged writer may replace only an unverified note of its own.
func (s *Store) supersede(tx *Tx, prefix, proj, newID string, w *Writer) (string, error) {
	if prefix == "" {
		return "", nil
	}
	if len(prefix) < MinIDPrefix {
		return fmt.Sprintf(" || supersedes=%q is too short (give at least 4 characters of the id) — nothing was marked as replaced", prefix), nil
	}
	ids, err := s.DB.NodesByPrefix(prefix, proj)
	if err != nil {
		return "", err
	}
	var notes []string
	for _, n := range ids {
		if strings.HasPrefix(n, "notes/") && n != "notes/"+proj+"/"+newID {
			notes = append(notes, n)
		}
	}
	if len(notes) != 1 {
		return fmt.Sprintf(" || supersedes=%q matched no single note — nothing was marked as replaced", prefix), nil
	}
	if why := stagedRefusal(s.Repo, notes[0], w, "replace"); why != "" {
		return fmt.Sprintf(" || supersedes=%q: %s — nothing was marked as replaced", prefix, why), nil
	}
	if err := tx.Delete(notes[0], proj, "supersede", "->"+newID); errors.Is(err, ErrNotCommitted) {
		return fmt.Sprintf(" || nothing was replaced, %s: %v; it is still there", ShortID(notes[0]), err), nil
	} else if err != nil {
		return "", err
	}
	return " || replaced " + ShortID(notes[0]) + " (deleted; its text is in the git history)", nil
}

func hasLetterOrDigit(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// ShortID is the first 8 characters of the last part of a node id or file name: the id recall prints.
func ShortID(nodeID string) string {
	b := filepath.Base(strings.TrimSuffix(nodeID, ".md"))
	if len(b) > 8 {
		return b[:8]
	}
	return b
}

// AddFact stores a durable fact in facts/<project>/<id>.md.
func (s *Store) AddFact(ctx context.Context, text, proj, category string, trust float64) (string, error) {
	proj, err := project(proj)
	if err != nil {
		return "", err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("refusing to store an empty fact")
	}
	if err := s.checkSecret(proj, text, category); err != nil {
		return "", err
	}
	if category == "" {
		category = "general"
	}
	if trust <= 0 || trust > 1 {
		trust = 0.5
	}
	id := DetID("fact", text)
	rel := "facts/" + proj + "/" + id + ".md"
	err = s.Do(func(tx *Tx) error {
		if _, err := os.Stat(filepath.Join(s.Repo, rel)); err == nil {
			return nil
		}
		fm := map[string]any{"category": category, "trust": trust, "created": time.Now().UTC().Format(time.RFC3339Nano)}
		if err := tx.Write(rel, md.Render(fm, text)); err != nil {
			return err
		}
		tx.Event("fact_add", id, proj, category)
		tx.Finish(ctx, "")
		return nil
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// resolve finds the single note or fact whose id starts with prefix. ok is false and msg says why otherwise.
func (s *Store) resolve(prefix, proj string) (id string, msg string) {
	prefix = strings.TrimSpace(prefix)
	if len(prefix) < MinIDPrefix {
		return "", fmt.Sprintf("no single memory note matches %q (give at least 4 characters of the id recall prints) — nothing changed", prefix)
	}
	ids, err := s.DB.NodesByPrefix(prefix, proj)
	if err != nil || len(ids) != 1 {
		return "", fmt.Sprintf("no single memory note matches %q — nothing changed. Call recall first and use the id it prints.", prefix)
	}
	return ids[0], ""
}

// stagedRefusal says why a staged writer may not change the node, or "" when it may (any other writer may). The file is
// read for status and author. verb is "replace" or "retire".
func stagedRefusal(repo, id string, w *Writer, verb string) string {
	if w == nil || !w.Staged {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(id)+".md"))
	var fm md.Doc
	if err == nil {
		fm = md.Parse(raw)
	}
	if fm.Str("status") != Unverified {
		return "a staged token may " + verb + " only unverified notes, and this one is verified or is a fact"
	}
	if fm.Str("author") != w.Author {
		return "this unverified note was written by another agent, and a staged token may " + verb + " only its own notes. " +
			"Learn a new note instead, and ask the owner to verify or retire the old one"
	}
	return ""
}

// Retire is RetireAs for a caller that may retire anything.
func (s *Store) Retire(ctx context.Context, prefix, reason, proj string) (string, error) {
	return s.RetireAs(ctx, prefix, reason, proj, nil)
}

// RetireAs deletes a note or fact. The file is removed and the node leaves the index; the text is first put in a commit
// (see Tx.Delete), and when that is not possible nothing is deleted and the answer says why. A staged caller may
// delete only an unverified note of its own.
func (s *Store) RetireAs(ctx context.Context, prefix, reason, proj string, w *Writer) (string, error) {
	proj, err := wiki.OptionalProject(proj)
	if err != nil {
		return "", err
	}
	out := ""
	err = s.Do(func(tx *Tx) error {
		id, msg := s.resolve(prefix, proj)
		if msg != "" {
			out = msg
			return nil
		}
		var p string
		if err := s.DB.QueryRow(`SELECT project FROM nodes WHERE id=?`, id).Scan(&p); err != nil {
			return err
		}
		if why := stagedRefusal(s.Repo, id, w, "retire"); why != "" {
			out = "not retired " + ShortID(id) + ": " + why + " — nothing was removed"
			return nil
		}
		reason = wiki.Cut(reason, 200)
		if err := tx.Delete(id, p, "retire", reason); errors.Is(err, ErrNotCommitted) {
			out = "not retired " + ShortID(id) + ": " + err.Error() + "; it is still there"
			return nil
		} else if err != nil {
			return err
		}
		tx.Finish(ctx, "")
		out = "deleted " + ShortID(id)
		if reason != "" {
			out += " (" + wiki.Cut(reason, 80) + ")"
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return out, nil
}

// Verify marks the note whose id starts with prefix as checked: it removes status from the frontmatter and leaves every
// other byte of the file alone. A note that is already active, or an id that matches no single note, changes nothing.
func (s *Store) Verify(ctx context.Context, prefix, proj string) (string, error) {
	proj, err := wiki.OptionalProject(proj)
	if err != nil {
		return "", err
	}
	out := ""
	err = s.Do(func(tx *Tx) error {
		id, msg := s.resolve(prefix, proj)
		if msg != "" {
			out = msg
			return nil
		}
		rel := id + ".md"
		raw, err := os.ReadFile(filepath.Join(s.Repo, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		if md.Parse(raw).Str("status") != Unverified {
			out = ShortID(id) + " is already active — nothing changed"
			return nil
		}
		data, err := md.DeleteKey(raw, "status")
		if err != nil {
			return err
		}
		if err := tx.Write(rel, data); err != nil {
			return err
		}
		tx.Event("verify", id, strings.Split(id, "/")[1], "")
		tx.Finish(ctx, "")
		out = "verified " + ShortID(id)
		return nil
	})
	return out, err
}

// Purge deletes every note, fact and wiki page of project proj, in one commit: what a caller asks for when
// the project itself is being deleted. Each file is removed only after its text is in a commit (Tx.Delete), so git history keeps it;
// the working tree and the index no longer hold the project. A project with nothing in it changes nothing.
func (s *Store) Purge(ctx context.Context, proj string) (string, error) {
	proj, err := wiki.OptionalProject(proj)
	if err != nil {
		return "", err
	}
	if proj == "" {
		return "", errors.New("give the project to purge; nothing was removed")
	}
	n := 0
	err = s.Do(func(tx *Tx) error {
		rows, err := s.DB.Query(`SELECT id FROM nodes WHERE project=? ORDER BY id`, proj)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			if err := tx.Delete(id, proj, "purge", "the project was deleted"); err != nil {
				return fmt.Errorf("%s was not removed, so nothing was: %w", id, err)
			}
			n++
		}
		tx.Finish(ctx, "purge "+proj)
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("purged %s: %d notes, facts and pages removed", proj, n), nil
}
