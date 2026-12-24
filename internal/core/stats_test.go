package core

import (
	"fmt"
	"testing"
	"time"
)

func TestStats(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	if st := must[*Stats](t)(s.Stats(ctx)); st.Calls.Calls != 0 || st.Since != "" || st.Sent != 0 {
		t.Errorf("a new database has stats: %+v", st)
	}
	now := time.Date(2026, 3, 1, 23, 59, 0, 0, time.Local)
	s.now = func() time.Time { return now }
	count := func(agent, tool string, refused bool) {
		t.Helper()
		if err := s.CountCall(ctx, agent, tool, refused); err != nil {
			t.Fatal(err)
		}
	}
	count("ann", "claim_story", false)
	count("ann", "claim_story", true)
	now = now.Add(2 * time.Minute)
	count("ann", "add_note", false)
	count("bob", "claim_story", false)

	for _, name := range []string{"ann", "bob"} {
		if err := s.Seen(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	must[[]*Message](t)(s.Send(ctx, "ann", NewMessage{To: "bob", Subject: "hi", Body: "there"}))
	must[[]*Message](t)(s.Send(ctx, "bob", NewMessage{To: "ann", Subject: "hi", Body: "too"}))
	in := must[[]*Message](t)(s.Inbox(ctx, "bob", 0))
	if err := s.Ack(ctx, "bob", []int64{in[0].ID}, ""); err != nil {
		t.Fatal(err)
	}

	st := must[*Stats](t)(s.Stats(ctx))
	got := fmt.Sprintln(st.Calls, st.Since, st.Tools, st.Callers, st.Days, st.Sent, st.Unacked)
	want := "{ 4 1} 2026-03-01 [{claim_story 3 1} {add_note 1 0}] [{ann 3 1} {bob 1 0}] [{2026-03-02 2 0} {2026-03-01 2 1}] 2 1\n"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
