package launch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anirudh-janga/agenda/internal/core"
)

func TestReadLimit(t *testing.T) {
	now := time.Date(2026, 12, 22, 13, 0, 0, 0, time.Local) // a Tuesday
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, time.Local) }
	for _, c := range []struct {
		name, screen string
		found, own   bool
		until        time.Time
	}{
		{"claude", "● Working on it\n  ⎿  You've hit your session limit · resets 3:45pm\n\n╭──────╮\n│ >    │\n╰──────╯", true, false, at(22, 15, 45)},
		{"claude, whole hour", "You’ve hit your Opus limit · resets 5pm", true, false, at(22, 17, 0)},
		{"claude, past midnight", "You've hit your session limit · resets 12:30am", true, false, at(23, 0, 30)},
		{"claude, already over", "You've hit your session limit · resets 12:45pm", true, false, at(22, 12, 45)},
		{"claude, weekly", "You've hit your weekly limit · resets Mon 12:00am", true, false, at(28, 0, 0)},
		{"claude, dated", "You've hit your weekly limit · resets Dec 26, 9am", true, false, at(26, 9, 0)},
		{"claude waits", "You've hit your session limit · resets 3:45pm\n> \nUsage limit reached · limit resets 3:45pm\nContinuing automatically at 3:45pm · esc to cancel", true, true, at(22, 15, 45)},
		{"claude wraps up", "Usage limit reached · wrapping up · limit resets 3:45pm · clau.de/wrap-up", false, false, time.Time{}},
		{"claude warns", "You've used 85% of your session limit · resets 3:45pm", false, false, time.Time{}},
		{"claude, spending", "You've hit your monthly spend limit", false, false, time.Time{}},
		{"codex today", "■ You’ve hit your usage limit. Upgrade to Pro (https://chatgpt.com/explore/pro), visit\nhttps://chatgpt.com/settings/usage to purchase more credits or try again at 3:45 PM.", true, false, at(22, 15, 45)},
		{"codex later", "You’ve hit your usage limit. Try again at Dec 23rd, 2026 9:05 AM.", true, false, at(23, 9, 5)},
		{"codex, no time", "You’ve hit your usage limit. Try again later.", true, false, time.Time{}},
		{"antigravity", "Individual quota reached. Contact your administrator to enable overages.\nResets in 1h18m40s.", true, false, now.Add(time.Hour + 18*time.Minute + 40*time.Second)},
		{"opencode", "  ┃  Build · m fake\n  ╹▀▀▀▀▀▀\n   ■■⬝⬝⬝⬝ Rate limit reached for requests [retrying in 1h 59m attempt #1]    esc interrupt", true, true, now.Add(119 * time.Minute)},
		{"opencode, short", "Rate limit reached [retrying in 9s attempt #2]   esc interrupt", false, false, time.Time{}},
		{"working", "You've hit your session limit · resets 3:45pm\n✻ Thinking… (esc to interrupt)", false, false, time.Time{}},
		{"after going on", "You've hit your session limit · resets 12:45pm\n> The usage limit has reset. Go on with story 3 where you stopped.\n● On it.", false, false, time.Time{}},
		{"hit again", "> The usage limit has reset. Go on with story 3.\nYou've hit your session limit · resets 5:45pm", true, false, at(22, 17, 45)},
		{"nothing", "$ go test ./...\nok", false, false, time.Time{}},
	} {
		got, found := readLimit(flatten(c.screen), now)
		if found != c.found || found && (got.own != c.own || !got.until.Equal(c.until)) {
			t.Errorf("%s: got %v %+v, want %v own=%v %v", c.name, found, got, c.found, c.own, c.until)
		}
	}
}

// limited starts an agent and lets a clock that the test moves drive the rest.
func limited(t *testing.T) (f fixture, wait func(time.Duration), sent func() int, until func() time.Time) {
	f = setup(t, "first")
	clock := time.Date(2026, 12, 22, 13, 0, 0, 0, time.Local)
	f.now = func() time.Time { return clock }
	if _, err := f.start(0, ""); err != nil {
		t.Fatal(err)
	}
	wait = func(d time.Duration) {
		t.Helper()
		clock = clock.Add(d)
		f.sync()
		clock = clock.Add(lookEvery)
		f.sync()
	}
	sent = func() int { return strings.Count(f.calls(), "send --submit") }
	until = func() time.Time {
		t.Helper()
		open, err := f.store.Windows(t.Context())
		if err != nil || len(open) != 1 {
			t.Fatal(open, err)
		}
		return open[0].LimitedUntil
	}
	return f, wait, sent, until
}

func TestAnAgentGoesOnWhenItsLimitResets(t *testing.T) {
	f, wait, sent, until := limited(t)
	f.show("You've hit your session limit · resets 3:45pm")
	wait(0)
	if want := time.Date(2026, 12, 22, 15, 46, 0, 0, time.Local); !until().Equal(want) {
		t.Fatalf("limited until %v, want %v", until(), want)
	}
	agents, err := f.store.Agents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range agents {
		if a.Name == "claude-1" && a.LimitedUntil.IsZero() {
			t.Error("the agent does not show its limit")
		}
	}
	wait(2 * time.Hour)
	if sent() != 0 {
		t.Fatal("sent on before the reset")
	}
	wait(46 * time.Minute)
	if sent() != 1 || !strings.Contains(f.calls(), resumed+" Go on with story 1") {
		t.Fatalf("sent %d times, limited until %v", sent(), until())
	}

	// The message had no effect: the screen is as before. Try again, but not at once.
	wait(time.Minute)
	if sent() != 1 {
		t.Error("tried again at once")
	}
	wait(retryPause)
	if sent() != 2 {
		t.Errorf("sent %d times, want a second attempt", sent())
	}
}

func TestAgentsThatGoOnByThemselvesAreLeftAlone(t *testing.T) {
	f, wait, sent, until := limited(t)
	f.show("Usage limit reached · limit resets 3:45pm\nContinuing automatically at 3:45pm · esc to cancel")
	wait(0)
	wait(2*time.Hour + 46*time.Minute)
	if sent() != 0 || until().IsZero() {
		t.Errorf("sent %d times, limited until %v", sent(), until())
	}
	f.show("Usage limit reset · Continuing automatically\n✻ Working… (esc to interrupt)")
	wait(time.Minute)
	if sent() != 0 || !until().IsZero() {
		t.Errorf("sent %d times, limited until %v", sent(), until())
	}
}

func TestAStuckWaitIsEnded(t *testing.T) {
	f, wait, sent, _ := limited(t)
	f.show("You've hit your weekly limit · resets 3:45pm\n❯ Wait here, then continue automatically at 3:45pm")
	wait(0)
	wait(3 * time.Hour)
	if sent() != 1 || !strings.Contains(f.calls(), "send-key") {
		t.Errorf("sent %d times:\n%s", sent(), f.calls())
	}
}

func TestAChangingScreenIsNotALimit(t *testing.T) {
	f, _, sent, until := limited(t)
	clock := f.now()
	f.now = func() time.Time { return clock }
	for _, word := range []string{"alpha", "beta", "gamma"} {
		f.show("You've hit your session limit · resets 1:01pm\n" + word)
		clock = clock.Add(lookEvery)
		f.sync()
	}
	if sent() != 0 || !until().IsZero() {
		t.Errorf("sent %d times, limited until %v", sent(), until())
	}
}

func TestLimitsCanBeOnlyShown(t *testing.T) {
	f, wait, sent, until := limited(t)
	f.resume = false
	f.show("You've hit your session limit · resets 1:30pm")
	wait(0)
	wait(time.Hour)
	if sent() != 0 || until().IsZero() {
		t.Errorf("sent %d times, limited until %v", sent(), until())
	}
}

func TestTwoAgendasSendOnce(t *testing.T) {
	f, wait, _, _ := limited(t)
	f.show("You've hit your session limit · resets 1:30pm")
	wait(0)
	open, err := f.store.Windows(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first, err1 := f.store.WindowResumed(t.Context(), open[0], f.now())
	second, err2 := f.store.WindowResumed(t.Context(), open[0], f.now())
	if !first || second || err1 != nil || err2 != nil {
		t.Errorf("claimed %v and %v, %v %v", first, second, err1, err2)
	}
}

func TestAFinishedStoryIsNotDisturbed(t *testing.T) {
	f, wait, sent, until := limited(t)
	f.show("You've hit your session limit · resets 1:30pm")
	wait(0)
	if _, err := f.store.CancelStory(t.Context(), core.User, f.story(0).ID, "no longer needed"); err != nil {
		t.Fatal(err)
	}
	wait(time.Hour)
	if _, err := os.Stat(filepath.Join(f.dir, "screen")); err != nil || sent() != 0 || !until().IsZero() {
		t.Errorf("sent %d times, limited until %v", sent(), until())
	}
}
