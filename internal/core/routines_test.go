package core

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func daily(name string) NewRoutine {
	return NewRoutine{Name: name, Schedule: "0 9 * * *", Timezone: "America/New_York", To: "bob", Prompt: "Do " + name}
}

// at sets the store's clock.
func at(t *testing.T, s *Store, stamp string) {
	t.Helper()
	now, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return now }
}

func fires(t *testing.T, s *Store, want int) {
	t.Helper()
	if n := must[int](t)(s.FireDue(t.Context())); n != want {
		t.Fatalf("fired %d, want %d", n, want)
	}
}

func ackAll(t *testing.T, s *Store, name string) []*Message {
	t.Helper()
	in := must[[]*Message](t)(s.Inbox(t.Context(), name, 0))
	for _, m := range in {
		if err := s.Ack(t.Context(), name, []int64{m.ID}, "done"); err != nil {
			t.Fatal(err)
		}
	}
	return in
}

func TestRoutineFiresOnTimeInItsZone(t *testing.T) {
	s := newStore(t)
	at(t, s, "2026-03-07T10:00:00Z")
	r := must[*Routine](t)(s.CreateRoutine(t.Context(), "ann", daily("x")))
	if got := r.NextRun.UTC().Format(time.RFC3339); got != "2026-03-07T14:00:00Z" {
		t.Errorf("next run %s", got)
	}
	at(t, s, "2026-03-07T13:59:59Z")
	fires(t, s, 0)
	at(t, s, "2026-03-07T14:00:00Z")
	fires(t, s, 1)
	fires(t, s, 0)
	if in := ackAll(t, s, "bob"); len(in) != 1 || in[0].Body != "Do x" || in[0].Sender != System {
		t.Errorf("unexpected inbox %+v", in)
	}
	// Clocks go forward on 8 March; 9:00 stays 9:00.
	r = must[[]*Routine](t)(s.Routines(t.Context()))[0]
	if got := r.NextRun.UTC().Format(time.RFC3339); got != "2026-03-08T13:00:00Z" {
		t.Errorf("next run after the clock change %s", got)
	}
	if r.Runs[0].Status != RunAcked || r.Runs[0].AckNote != "done" {
		t.Errorf("unexpected run %+v", r.Runs[0])
	}
}

func TestDowntimeFiresOnceAndSaysSo(t *testing.T) {
	s := newStore(t)
	at(t, s, "2026-01-01T00:00:00Z")
	must[*Routine](t)(s.CreateRoutine(t.Context(), "ann", daily("x")))
	at(t, s, "2026-01-20T20:00:00Z")
	fires(t, s, 1)
	if in := ackAll(t, s, "bob"); len(in) != 1 || !strings.Contains(in[0].Body, "due Thu 1 Jan 09:00 EST") {
		t.Errorf("unexpected inbox %+v", in)
	}
	fires(t, s, 0)
}

func TestRunsDoNotPileUp(t *testing.T) {
	s := newStore(t)
	at(t, s, "2026-01-01T00:00:00Z")
	must[*Routine](t)(s.CreateRoutine(t.Context(), "ann", daily("x")))
	at(t, s, "2026-01-01T15:00:00Z")
	fires(t, s, 1)
	for day := 2; day < 2+runHistory+3; day++ { // longer than the loaded history
		at(t, s, time.Date(2026, 1, day, 15, 0, 0, 0, time.UTC).Format(time.RFC3339))
		fires(t, s, 0)
	}
	if in := ackAll(t, s, "bob"); len(in) != 1 {
		t.Errorf("%d messages piled up", len(in))
	}
	at(t, s, "2026-01-20T15:00:00Z")
	fires(t, s, 1)
	runs := must[[]*Routine](t)(s.Routines(t.Context()))[0].Runs
	if len(runs) != runHistory || runs[0].Status != RunSent || runs[1].Status != RunSkipped {
		t.Errorf("unexpected runs %+v %+v", runs[0], runs[1])
	}
}

func TestSchedulersDoNotFireTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agenda.db")
	stores := []*Store{open(t, path), open(t, path), open(t, path)}
	for _, s := range stores {
		at(t, s, "2026-01-01T00:00:00Z")
	}
	must[*Routine](t)(stores[0].CreateRoutine(t.Context(), "ann", daily("x")))
	var wg sync.WaitGroup
	for _, s := range stores {
		at(t, s, "2026-01-01T15:00:00Z")
		wg.Go(func() {
			if _, err := s.FireDue(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if in := ackAll(t, stores[0], "bob"); len(in) != 1 {
		t.Errorf("fired %d times", len(in))
	}
}

func TestPauseEditDelete(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	at(t, s, "2026-01-01T00:00:00Z")
	r := must[*Routine](t)(s.CreateRoutine(ctx, "ann", daily("x")))
	yes, no, noon, bad := true, false, "0 12 * * *", "nope"
	must[*Routine](t)(s.EditRoutine(ctx, r.ID, RoutineEdit{Paused: &yes}))
	at(t, s, "2026-01-05T00:00:00Z")
	fires(t, s, 0)
	if _, err := s.EditRoutine(ctx, r.ID, RoutineEdit{Schedule: &bad}); err == nil {
		t.Error("a bad schedule was accepted while paused")
	}
	r = must[*Routine](t)(s.EditRoutine(ctx, r.ID, RoutineEdit{Paused: &no, Schedule: &noon}))
	if got := r.NextRun.UTC().Format(time.RFC3339); r.Paused || got != "2026-01-05T17:00:00Z" {
		t.Errorf("resuming should not catch up on what was paused: %s", got)
	}
	must[*Routine](t)(s.RunRoutine(ctx, r.ID))
	if err := s.DeleteRoutine(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	wantErr(t, s.DeleteRoutine(ctx, r.ID), "no routine")
	if len(ackAll(t, s, "bob")) != 1 {
		t.Error("deleting a routine removed its message")
	}
}

func TestInvalidRoutines(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	must[*Routine](t)(s.CreateRoutine(ctx, "ann", daily("taken")))
	for want, breakIt := range map[string]func(*NewRoutine){
		"already called":  func(n *NewRoutine) { n.Name = "taken" },
		"schedule":        func(n *NewRoutine) { n.Schedule = "61 * * * *" },
		"separately":      func(n *NewRoutine) { n.Schedule = "TZ=UTC" },
		"never comes due": func(n *NewRoutine) { n.Schedule = "0 0 31 2 *" },
		"once a minute":   func(n *NewRoutine) { n.Schedule = "@every 5s" },
		"timezone":        func(n *NewRoutine) { n.Timezone = "Mars/Base" },
		"one agent":       func(n *NewRoutine) { n.To = Everyone },
		"prompt is":       func(n *NewRoutine) { n.Prompt = "" },
	} {
		n := daily("new")
		breakIt(&n)
		_, err := s.CreateRoutine(ctx, "ann", n)
		wantErr(t, err, want)
	}
}
