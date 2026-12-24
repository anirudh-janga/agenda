package core

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func subjects(list []*Message) string {
	var out []string
	for _, m := range list {
		out = append(out, m.Subject)
	}
	return strings.Join(out, "; ")
}

func seen(t *testing.T, s *Store, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := s.Seen(t.Context(), name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConversationSurvivesRestart(t *testing.T) {
	path, ctx := filepath.Join(t.TempDir(), "agenda.db"), t.Context()
	s := open(t, path)
	seen(t, s, "ann", "bob")
	m := must[[]*Message](t)(s.Send(ctx, "ann", NewMessage{To: "bob", Subject: "Hi", Body: "ready?"}))[0]

	s = open(t, path) // bob reads, then crashes before acking
	if got := must[[]*Message](t)(s.Inbox(ctx, "bob", 0)); len(got) != 1 || got[0].ReadAt.IsZero() {
		t.Fatalf("unexpected inbox %+v", got)
	}
	s = open(t, path)
	if got := must[[]*Message](t)(s.Inbox(ctx, "bob", 0)); len(got) != 1 || got[0].ID != m.ID {
		t.Fatal("an unacked message was not delivered again")
	}
	wantErr(t, s.Ack(ctx, "ann", []int64{m.ID}, ""), "no message")
	for _, note := range []string{"on it", "ignored"} {
		if err := s.Ack(ctx, "bob", []int64{m.ID}, note); err != nil {
			t.Fatal(err)
		}
	}
	if got := must[[]*Message](t)(s.Inbox(ctx, "bob", 0)); len(got) != 0 {
		t.Error("an acked message was delivered again")
	}
	if got := must[[]*Message](t)(s.Messages(ctx, "ann", 10)); got[0].AckedAt.IsZero() || got[0].AckNote != "on it" {
		t.Errorf("the sender cannot see the ack: %+v", got[0])
	}
	r := must[[]*Message](t)(s.Send(ctx, "bob", NewMessage{ReplyTo: m.ID, Body: "yes"}))[0]
	if r.Recipient != "ann" || r.Subject != "Re: Hi" {
		t.Errorf("unexpected reply %+v", r)
	}
	_, err := s.Send(ctx, "eve", NewMessage{ReplyTo: m.ID, Body: "me too"})
	wantErr(t, err, "no message")
}

func TestBroadcastHasOneAckPerRecipient(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	seen(t, s, "old")
	s.now = func() time.Time { return time.Now().Add(recentAgent + time.Hour) }
	seen(t, s, "ann", "bob", "carol")
	sent := must[[]*Message](t)(s.Send(ctx, "ann", NewMessage{To: Everyone, Subject: "s", Body: "b"}))
	if len(sent) != 2 || sent[0].Recipient != "bob" || sent[1].Recipient != "carol" {
		t.Fatalf("unexpected recipients: %+v", sent)
	}
	if err := s.Ack(ctx, "bob", []int64{sent[0].ID}, ""); err != nil {
		t.Fatal(err)
	}
	if len(must[[]*Message](t)(s.Inbox(ctx, "carol", 0))) != 1 {
		t.Error("one recipient's ack affected another")
	}
}

func TestMessagesAreOnlyBetweenAgents(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	_, err := s.Send(ctx, "ann", NewMessage{To: User, Subject: "s", Body: "b"})
	wantErr(t, err, "block_story")
	_, err = s.Send(ctx, User, NewMessage{To: "ann", Subject: "s", Body: "b"})
	wantErr(t, err, "only agents send messages")
	_, err = s.CreateRoutine(ctx, "ann", NewRoutine{Name: "n", Schedule: "@daily", Timezone: "UTC", To: User, Prompt: "p"})
	wantErr(t, err, "one agent")

	// The person can own a plan without getting messages about it.
	must[*Plan](t)(s.CreatePlan(ctx, User, twoWaves()))
	seen(t, s, "w")
	must[*Brief](t)(s.BlockStory(ctx, "w", must[*Brief](t)(s.ClaimNext(ctx, "w", 0)).Story.ID, "need a key"))
	if in := must[[]*Message](t)(s.Inbox(ctx, User, 0)); len(in) != 0 {
		t.Errorf("the person got %q", subjects(in))
	}
}

func TestThePlanShowsWhatNeedsThePerson(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	n := twoWaves()
	n.Activate = false
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", n))
	needs := func(when string, want int) {
		t.Helper()
		if got := must[*Plan](t)(s.Plan(ctx, p.ID)).NeedsPerson(); got != want {
			t.Errorf("%s, %d things need the person, want %d", when, got, want)
		}
	}
	needs("as a draft", 1)
	must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanActive))
	needs("when active", 0)

	st := p.Waves[0].Stories[0]
	w, _, err := s.ReserveWindow(ctx, User, st.ID, "claude", 9)
	if err != nil {
		t.Fatal(err)
	}
	needs("with an agent at work", 0)
	if err := s.WindowClosed(ctx, w); err != nil {
		t.Fatal(err)
	}
	needs("with the agent gone", 1)
	s.now = func() time.Time { return time.Now().Add(time.Minute) }
	seen(t, s, w.Agent) // it went on somewhere else
	needs("with the agent back", 0)
	must[*Brief](t)(s.BlockStory(ctx, w.Agent, st.ID, "need a key"))
	needs("when blocked", 1)
	must[*Plan](t)(s.SetPlanStatus(ctx, User, p.ID, PlanPaused))
	needs("when paused", 0)
}

func TestOldMessagesToThePersonAreClosed(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	r := must[*Routine](t)(s.CreateRoutine(ctx, "ann", NewRoutine{Name: "n", Schedule: "@daily", Timezone: "UTC", To: "bob", Prompt: "p"}))
	must[[]*Message](t)(s.Send(ctx, "ann", NewMessage{To: "bob", Subject: "s", Body: "b"}))
	for _, q := range []string{"UPDATE routines SET recipient = 'user'", "UPDATE messages SET recipient = 'user'"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	migration, err := migrations.ReadFile("migrations/008_agent_messages.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	if m := must[[]*Message](t)(s.Messages(ctx, "", 1))[0]; m.AckedAt.IsZero() || time.Since(m.AckedAt).Abs() > time.Minute {
		t.Errorf("the message is still open: %+v", m)
	}
	if !must[[]*Routine](t)(s.Routines(ctx))[0].Paused {
		t.Error("the reminder is not paused")
	}
	_, err = s.RunRoutine(ctx, r.ID)
	wantErr(t, err, "one agent")
	bob := "bob"
	resumed := false
	if r = must[*Routine](t)(s.EditRoutine(ctx, r.ID, RoutineEdit{To: &bob, Paused: &resumed})); r.Paused {
		t.Error("an agent cannot take the reminder over")
	}
}

func TestInboxWaitsForAMessage(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	go func() {
		time.Sleep(100 * time.Millisecond)
		s.Send(ctx, "ann", NewMessage{To: "bob", Subject: "late", Body: "b"})
	}()
	start := time.Now()
	if got := must[[]*Message](t)(s.Inbox(ctx, "bob", 10*time.Second)); subjects(got) != "late" || time.Since(start) > 5*time.Second {
		t.Errorf("got %q after %s", subjects(got), time.Since(start))
	}
}

func TestAgendaAnswers(t *testing.T) {
	s, _ := activePlan(t)
	ctx := t.Context()
	for body, want := range map[string]string{"Status": `Plan 1 "Plan" is active with 0 of 3 stories finished, in wave 1 "One".`, "hello": "automatically"} {
		m := must[[]*Message](t)(s.Send(ctx, "ann", NewMessage{To: System, Subject: "q", Body: body}))[0]
		if m.AckedAt.IsZero() {
			t.Error("agenda did not ack")
		}
		in := must[[]*Message](t)(s.Inbox(ctx, "ann", 0))
		if len(in) != 1 || in[0].Sender != System || !strings.Contains(in[0].Body, want) {
			t.Errorf("unexpected answer to %q: %+v", body, in)
		}
		if err := s.Ack(ctx, "ann", []int64{in[0].ID}, ""); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAgendaAnnouncesWhatHappens(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	seen(t, s, "w", "x", "bystander")
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", twoWaves()))
	a := must[*Brief](t)(s.ClaimNext(ctx, "w", 0)).Story
	must[*Brief](t)(s.BlockStory(ctx, "w", a.ID, "need a key"))
	must[*Brief](t)(s.ReleaseStory(ctx, User, a.ID, "use this one"))
	must[*Brief](t)(s.ClaimStory(ctx, "w", a.ID, false))
	finish(t, s, "w", a)
	b := must[*Brief](t)(s.ClaimNext(ctx, "w", 0)).Story
	must[*Brief](t)(s.ClaimStory(ctx, "x", b.ID, true))
	must[*Brief](t)(s.CancelStory(ctx, User, b.ID, "no"))
	must[*Brief](t)(s.CancelStory(ctx, User, p.Waves[1].Stories[0].ID, "no"))

	for name, want := range map[string]string{
		"w":         `Wave 1 "One" is open; Story 1 was released; Story 2 was taken over; Wave 2 "Two" is open`,
		"x":         `Wave 1 "One" is open; Story 2 was cancelled; Wave 2 "Two" is open`,
		"bystander": `Wave 1 "One" is open`,
		"planner":   "Story 1 is blocked; Plan 1 is done",
		User:        "",
	} {
		if got := subjects(must[[]*Message](t)(s.Inbox(ctx, name, 0))); got != want {
			t.Errorf("%s got  %q\nwant %q", name, got, want)
		}
	}
}

func TestAgentNames(t *testing.T) {
	s := newStore(t)
	for _, name := range []string{"", "Ann", "a b", User, System, Everyone} {
		if s.Seen(t.Context(), name) == nil {
			t.Errorf("%q was accepted", name)
		}
	}
	seen(t, s, "claude-1.a_b")
}

func TestAgentsShowTheirWork(t *testing.T) {
	s, _ := activePlan(t)
	ctx := t.Context()
	seen(t, s, "w")
	must[*Brief](t)(s.ClaimNext(ctx, "w", 0))
	must[[]*Message](t)(s.Send(ctx, "ann", NewMessage{To: "w", Subject: "s", Body: "b"}))
	a := must[[]*Agent](t)(s.Agents(ctx))
	if len(a) != 1 || a[0].Waiting != 1 || a[0].Stories[0] != "1 a (in_progress)" {
		t.Errorf("unexpected agents %+v", a[0])
	}
}
