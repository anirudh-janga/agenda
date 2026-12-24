package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anirudh-janga/agenda/internal/core"
)

// planLinkRows puts the repository and links of a plan under one row, if it has
// any.
func planLinkRows(a *app, plan *core.Plan) []row {
	if plan.Repository.URL == "" && len(plan.Links) == 0 {
		return nil
	}
	key := makeKey(linksKey, plan.ID)
	rows := []row{{key: key, depth: 1, branch: len(plan.Links) > 0, mark: cyan.Render(middleDot), title: "Repository and links",
		facts: dots(oneLine(plan.Repository.URL), oneLine(plan.Repository.Branch), linked(plan.Links))}}
	if a.isOpen(key) {
		for _, l := range plan.Links {
			rows = append(rows, linkRow(l, 2))
		}
	}
	return rows
}

func linkRow(l *core.Link, depth int) row {
	address := oneLine(l.URL)
	if l.URL == l.Title {
		address = ""
	}
	return row{key: makeKey(linkKey, l.ID), depth: depth, mark: cyan.Render(middleDot),
		title: oneLine(l.Title), facts: dots(linkKind(l), address)}
}

func linkKind(l *core.Link) string {
	if l.Kind == core.LinkOther {
		return "link"
	}
	return strings.ReplaceAll(l.Kind, "_", " ")
}

// linked counts links, or is empty when there are none.
func linked(links []*core.Link) string {
	if len(links) == 0 {
		return ""
	}
	return count(len(links), "link")
}

// holder names the agent that has a story, or had it last, and its model.
func holder(st *core.Story) string {
	c := core.Contributor{Agent: st.Assignee}
	for _, other := range st.Contributors {
		if other.Agent == st.Assignee {
			c.Model = other.Model
		}
	}
	return c.String()
}

// findLink returns a link, its plan, and its story if it belongs to one.
func (a *app) findLink(id int64) (*core.Plan, *core.Story, *core.Link) {
	for _, plan := range a.data.plans {
		for _, l := range plan.Links {
			if l.ID == id {
				return plan, nil, l
			}
		}
		for _, w := range plan.Waves {
			for _, st := range w.Stories {
				for _, l := range st.Links {
					if l.ID == id {
						return plan, st, l
					}
				}
			}
		}
	}
	return nil, nil, nil
}

func listLinks(r core.Repository, links []*core.Link, d *doc) {
	if r.URL != "" {
		d.heading("Repository")
		d.text(plain, r.URL)
		if r.Branch != "" {
			d.text(dim, "branch "+r.Branch)
		}
	}
	if len(links) == 0 {
		return
	}
	d.heading("Links")
	for _, l := range links {
		d.entry(cyan.Render(middleDot), l.Title, linkKind(l), "added by "+l.AddedBy)
		if l.URL != l.Title {
			d.item("  ", plain, l.URL)
		}
	}
}

func linkDetail(a *app, st *core.Story, l *core.Link, d *doc) {
	d.text(bold, l.Title)
	d.facts(linkKind(l), "added by "+oneLine(l.AddedBy), ago(l.AddedAt, a.now))
	d.section("Address", l.URL)
	if st != nil {
		d.section("Part of", storyName(st))
	}
}

// linkForm adds a link to the selected story, or else to the plan.
func (a *app) linkForm(selected string) tea.Cmd {
	plan, st := a.find(selected)
	if plan == nil {
		return a.say("Select a plan or a story to add a link to it.")
	}
	n, to := core.NewLink{PlanID: plan.ID}, plan.Title
	if st != nil {
		n, to = core.NewLink{StoryID: st.ID}, storyName(st)
	}
	var cmd tea.Cmd
	a.form, cmd = newForm("Link for "+oneLine(to), "The address of a pull request, commit, issue or document. The title may stay empty.",
		func(fields []string, _ string) tea.Cmd {
			n.URL, n.Title = fields[0], fields[1]
			return a.do("Added the link", func() error {
				_, err := a.Store.AddLink(a.ctx, core.User, n)
				return err
			})
		}).field("Address", "").field("Title", "").withoutBody().openAt(0)
	return cmd
}

func (a *app) repositoryForm(selected string) tea.Cmd {
	plan, _ := a.find(selected)
	if plan == nil {
		return a.say("Select a plan to set its repository.")
	}
	var cmd tea.Cmd
	a.form, cmd = newForm("Repository of "+oneLine(plan.Title), "Where the code lives, and the branch that work starts from. Empty both to clear it.",
		func(fields []string, _ string) tea.Cmd {
			return a.do("Saved the repository", func() error {
				_, err := a.Store.SetRepository(a.ctx, core.User, plan.ID, core.Repository{URL: fields[0], Branch: fields[1]})
				return err
			})
		}).field("Address", plan.Repository.URL).field("Branch", plan.Repository.Branch).withoutBody().openAt(0)
	return cmd
}

func (a *app) removeLink(selected string) tea.Cmd {
	kind, id := parseKey(selected)
	_, _, l := a.findLink(id)
	if kind != linkKey || l == nil {
		return a.say("Select a link to remove it.")
	}
	return a.do(fmt.Sprintf("Removed the link %s", oneLine(l.Title)), func() error {
		return a.Store.RemoveLink(a.ctx, core.User, id)
	})
}
