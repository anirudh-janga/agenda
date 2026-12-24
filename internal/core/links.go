package core

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Repository is where the code of a plan lives. The zero value means unknown.
type Repository struct {
	URL    string `json:"url" jsonschema:"such as https://github.com/owner/name or git@github.com:owner/name.git"`
	Branch string `json:"branch,omitempty" jsonschema:"the branch that work starts from and is merged into"`
}

// Link kinds.
const (
	LinkPullRequest = "pull_request"
	LinkCommit      = "commit"
	LinkIssue       = "issue"
	LinkDocument    = "document"
	LinkOther       = "other"
)

// Link points to something about a plan, or about one story of it.
type Link struct {
	ID      int64     `json:"id"`
	StoryID int64     `json:"story_id,omitempty"`
	Kind    string    `json:"kind"`
	Title   string    `json:"title"`
	URL     string    `json:"url"`
	AddedBy string    `json:"added_by"`
	AddedAt time.Time `json:"added_at"`
}

// NewLink describes a link to add.
type NewLink struct {
	StoryID int64  `json:"story_id,omitempty" jsonschema:"the story the link belongs to"`
	PlanID  int64  `json:"plan_id,omitempty" jsonschema:"for a link about the plan as a whole"`
	URL     string `json:"url" jsonschema:"an http or https address, without passwords or tokens"`
	Title   string `json:"title,omitempty" jsonschema:"what it is; defaults to the address"`
	Kind    string `json:"kind,omitempty" jsonschema:"pull_request, commit, issue, document or other; guessed from the address when left out"`
}

// scpStyle is how git writes SSH addresses: git@github.com:owner/name.git
var scpStyle = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[^\s:][^\s]*$`)

func (r *Repository) validate() error {
	r.URL, r.Branch = strings.TrimSpace(r.URL), strings.TrimSpace(r.Branch)
	if r.URL == "" {
		if r.Branch != "" {
			return errors.New("a branch needs a repository url")
		}
		return nil
	}
	if scpStyle.MatchString(r.URL) {
		return nil
	}
	return checkURL(r.URL, "https", "http", "ssh")
}

// checkURL accepts an address with one of the schemes. Secrets in it would be
// shown to every agent.
func checkURL(s string, schemes ...string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || strings.ContainsAny(s, " \t\r\n") {
		return fmt.Errorf("%q is not a complete address", s)
	}
	for _, scheme := range schemes {
		if u.Scheme != scheme {
			continue
		}
		if _, secret := u.User.Password(); secret || u.User != nil && scheme != "ssh" {
			return errors.New("leave user names, passwords and tokens out of the address")
		}
		return nil
	}
	return fmt.Errorf("the address has to start with %s://", strings.Join(schemes, ":// or "))
}

// guessKind tells common pages of code hosts apart by their path.
func guessKind(address string) string {
	for _, k := range []struct{ part, kind string }{
		{"/pull/", LinkPullRequest}, {"/merge_requests/", LinkPullRequest},
		{"/commit/", LinkCommit}, {"/issues/", LinkIssue},
	} {
		if strings.Contains(address, k.part) {
			return k.kind
		}
	}
	return LinkOther
}

func (n *NewLink) validate() error {
	n.URL, n.Title = strings.TrimSpace(n.URL), strings.TrimSpace(n.Title)
	if (n.PlanID == 0) == (n.StoryID == 0) {
		return errors.New("give either plan_id or story_id")
	}
	if err := checkURL(n.URL, "https", "http"); err != nil {
		return err
	}
	n.Title = cmp.Or(n.Title, n.URL)
	switch n.Kind = cmp.Or(n.Kind, guessKind(n.URL)); n.Kind {
	case LinkPullRequest, LinkCommit, LinkIssue, LinkDocument, LinkOther:
		return nil
	}
	return fmt.Errorf("kind must be pull_request, commit, issue, document or other, not %q", n.Kind)
}

// AddLink adds a link to a plan or a story, finished or not. Adding the same
// address again updates its title and kind.
func (s *Store) AddLink(ctx context.Context, actor string, n NewLink) (*Link, error) {
	if err := n.validate(); err != nil {
		return nil, err
	}
	l := &Link{StoryID: n.StoryID, Kind: n.Kind, Title: n.Title, URL: n.URL}
	err := s.write(ctx, func(tx *sql.Tx) error {
		planID := n.PlanID
		var err error
		if n.StoryID != 0 {
			planID, err = planOfStory(tx, n.StoryID)
		} else {
			_, err = planStatus(tx, planID)
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(`INSERT INTO links (plan_id, story_id, kind, title, url, added_by, added_at)
			VALUES (?, NULLIF(?, 0), ?, ?, ?, ?, ?)
			ON CONFLICT DO UPDATE SET kind = excluded.kind, title = excluded.title
			RETURNING id, added_by, added_at`, planID, n.StoryID, n.Kind, n.Title, n.URL, actor, s.now().UnixMilli()).
			Scan(&l.ID, &l.AddedBy, millis{&l.AddedAt}); err != nil {
			return err
		}
		return errors.Join(s.touchPlan(tx, planID), s.log(tx, planID, n.StoryID, actor, "link_added", linkText("Linked", n.Title, n.URL)))
	})
	return l, err
}

func linkText(what, title, address string) string {
	if title == address {
		return what + " " + address
	}
	return fmt.Sprintf("%s %s: %s", what, title, address)
}

// RemoveLink removes a link. The history keeps it.
func (s *Store) RemoveLink(ctx context.Context, actor string, id int64) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		var planID, storyID int64
		var title, address string
		if err := tx.QueryRow("DELETE FROM links WHERE id = ? RETURNING plan_id, COALESCE(story_id, 0), title, url", id).
			Scan(&planID, &storyID, &title, &address); err != nil {
			return notFound(err, "link", id)
		}
		return errors.Join(s.touchPlan(tx, planID), s.log(tx, planID, storyID, actor, "link_removed", linkText("Removed the link", title, address)))
	})
}

// SetRepository records where the code of a plan lives. The zero Repository
// clears it.
func (s *Store) SetRepository(ctx context.Context, actor string, planID int64, r Repository) (*Plan, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	return s.changePlan(ctx, func(tx *sql.Tx) (int64, error) {
		if _, err := planStatus(tx, planID); err != nil {
			return 0, err
		}
		text := "Cleared the repository"
		if r.URL != "" {
			text = strings.TrimSpace(fmt.Sprintf("Set the repository to %s %s", r.URL, r.Branch))
		}
		return planID, errors.Join(setRepository(tx, planID, r), s.touchPlan(tx, planID),
			s.log(tx, planID, 0, actor, "repository_set", text))
	})
}

func setRepository(tx *sql.Tx, planID int64, r Repository) error {
	_, err := tx.Exec("UPDATE plans SET repository = ?, branch = ? WHERE id = ?", r.URL, r.Branch, planID)
	return err
}
