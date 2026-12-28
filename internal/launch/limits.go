package launch

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/anirudh-janga/agenda/internal/core"
)

const (
	// lookEvery is how often a window's screen is read. A limit counts once two
	// looks in a row find the same screen: an agent that is still working only
	// mentions limits in passing.
	lookEvery = 10 * time.Second
	// margin is added to the reset time, which agents show to the minute.
	margin = time.Minute
	// ownResume is how much longer to leave an agent that continues by itself.
	ownResume = 5 * time.Minute
	// unknownReset is how long to wait when the agent does not say.
	unknownReset = 30 * time.Minute
	// retryPause keeps attempts apart when a limit turns out to be still there.
	retryPause = 15 * time.Minute
	// tailLines is how much of the end of the screen counts as current.
	tailLines = 40
)

// resumed starts the message that sends an agent back to work. A limit shown
// before it on the screen is an old one.
const resumed = "The usage limit has reset."

func resumePrompt(w *core.Window) string {
	return fmt.Sprintf("%s Go on with story %d where you stopped, and do only what you were asked to. If you are not sure where that was, call claim_story with story_id %d.",
		resumed, w.StoryID, w.StoryID)
}

// limit is what a screen says about a usage limit.
type limit struct {
	until time.Time // zero when the screen does not say
	own   bool      // the agent waits and continues by itself
}

// The wording of each agent. Claude Code's is in its documentation:
// https://code.claude.com/docs/en/errors
var (
	claudeLimit = regexp.MustCompile(`(?i)you['’]ve hit your [a-z0-9. ]{1,24} limit · resets (` + clock + `)`)
	claudeWaits = regexp.MustCompile(`(?i)usage limit reached · limit resets (` + clock + `)`)
	codexLimit  = regexp.MustCompile(`(?i)you['’]ve hit your usage limit\b.{0,250}?try again (?:later|at (?:([a-z]{3} \d{1,2})(?:st|nd|rd|th), (\d{4}) )?(\d{1,2}:\d{2} [ap]m))`)
	agyLimit    = regexp.MustCompile(`(?i)quota reached\b.{0,250}?resets in (` + span + `)`)
	// OpenCode retries by itself and counts down.
	opencodeRetry = regexp.MustCompile(`(?i)\[retrying in (` + span + `)`)
	working       = regexp.MustCompile(`(?i)esc to interrupt`)
	// claudeMenu is open when Claude Code asks what to do about a limit.
	claudeMenu = regexp.MustCompile(`(?i)wait here, then continue automatically`)
)

const (
	clock = `(?:[a-z]{3},? )?(?:[a-z]{3} \d{1,2}(?:,| at)? )?\d{1,2}(?::\d{2})? ?[ap]m(?: \([a-z_/+-]+\))?`
	span  = `(?:\d+ ?[dhms] ?)+`
)

// readLimit finds the limit that the end of a screen shows, if there is one.
func readLimit(tail string, now time.Time) (limit, bool) {
	if i := strings.LastIndex(tail, resumed); i >= 0 {
		tail = tail[i:]
	}
	if working.MatchString(tail) {
		return limit{}, false
	}
	if m := last(opencodeRetry, tail); m != nil {
		d := duration(m[1])
		// Short pauses are ordinary.
		return limit{until: now.Add(d), own: true}, d >= time.Minute
	}
	if m := last(claudeWaits, tail); m != nil {
		return limit{until: clockTime(m[1], now), own: true}, true
	}
	if m := last(claudeLimit, tail); m != nil {
		return limit{until: clockTime(m[1], now)}, true
	}
	if m := last(agyLimit, tail); m != nil {
		return limit{until: now.Add(duration(m[1]))}, true
	}
	if m := last(codexLimit, tail); m != nil {
		switch {
		case m[3] == "":
			return limit{}, true
		case m[1] == "": // Codex leaves out the date when it is today
			t, _ := time.ParseInLocation("3:04 PM", strings.ToUpper(m[3]), now.Location())
			return limit{until: on(now, t)}, true
		}
		t, err := time.ParseInLocation("Jan 2 2006 3:04 PM", title(m[1])+" "+m[2]+" "+strings.ToUpper(m[3]), now.Location())
		if err != nil {
			t = time.Time{}
		}
		return limit{until: t}, true
	}
	return limit{}, false
}

func last(re *regexp.Regexp, s string) []string {
	all := re.FindAllStringSubmatch(s, -1)
	if len(all) == 0 {
		return nil
	}
	return all[len(all)-1]
}

var spanPart = regexp.MustCompile(`(?i)(\d+) ?([dhms])`)

func duration(s string) (d time.Duration) {
	units := map[string]time.Duration{"d": 24 * time.Hour, "h": time.Hour, "m": time.Minute, "s": time.Second}
	for _, m := range spanPart.FindAllStringSubmatch(s, -1) {
		n, _ := strconv.Atoi(m[1])
		d += time.Duration(n) * units[strings.ToLower(m[2])]
	}
	return min(d, 31*24*time.Hour)
}

var clockPart = regexp.MustCompile(`(?i)^(?:(sun|mon|tue|wed|thu|fri|sat),? )?(?:([a-z]{3} \d{1,2})(?:,| at)? )?(\d{1,2})(?::(\d{2}))? ?([ap]m)(?: \((.+)\))?$`)

// clockTime turns "3:45pm", "Mon 12:00am" or "Dec 24, 3pm" into the moment it
// stands for. The message may have been on the screen for a while, so a time
// that is only far ahead when read as the next one has already passed.
func clockTime(s string, now time.Time) time.Time {
	m := clockPart.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}
	}
	if m[6] != "" {
		if zone, err := time.LoadLocation(m[6]); err == nil {
			now = now.In(zone)
		}
	}
	minutes := m[4]
	if minutes == "" {
		minutes = "00"
	}
	at, err := time.Parse("3:04 PM", m[3]+":"+minutes+" "+strings.ToUpper(m[5]))
	if err != nil {
		return time.Time{}
	}
	if m[2] != "" {
		day, err := time.Parse("Jan 2", title(m[2]))
		if err != nil {
			return time.Time{}
		}
		t := time.Date(now.Year(), day.Month(), day.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
		if now.Sub(t) > 180*24*time.Hour { // in January, about a reset seen in December or the other way round
			t = t.AddDate(1, 0, 0)
		}
		return t
	}
	t := on(now, at)
	if m[1] != "" {
		for !strings.EqualFold(t.Format("Mon"), m[1]) || t.Before(now) {
			t = t.AddDate(0, 0, 1)
		}
		if t.Sub(now) > 6*24*time.Hour {
			t = t.AddDate(0, 0, -7)
		}
		return t
	}
	if t.Before(now) {
		t = t.AddDate(0, 0, 1)
	}
	if t.Sub(now) > 12*time.Hour {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

func on(day, clock time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), clock.Hour(), clock.Minute(), 0, 0, day.Location())
}

func title(s string) string { return strings.ToUpper(s[:1]) + strings.ToLower(s[1:]) }

// flatten joins the end of a screen into one line, without the frames that
// agents draw around text, so that wrapped messages can be matched.
func flatten(screen string) string {
	var lines []string
	for l := range strings.Lines(screen) {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	lines = lines[max(0, len(lines)-tailLines):]
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r >= 0x2500 && r <= 0x259f || r == '⎿' { // lines, corners and blocks
			return ' '
		}
		return r
	}, strings.Join(lines, " "))), " ")
}

// still is a screen without what moves while an agent only waits: digits and
// animations.
func still(tail string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) {
			return r
		}
		return -1
	}, tail)
}

// look is what a window showed the last time.
type look struct {
	at    time.Time
	still string
}

// watchLimit records when an agent has run into a usage limit, and sends it
// back to work once the limit resets.
func (l *Launcher) watchLimit(ctx context.Context, w *core.Window, story *core.Story) error {
	if story.Assignee != w.Agent || story.Status != core.StoryInProgress && story.Status != core.StoryVerifying {
		delete(l.looks, w.ID)
		if w.LimitedUntil.IsZero() {
			return nil
		}
		return l.store.WindowRecovered(ctx, w)
	}
	now := l.now()
	before := l.looks[w.ID]
	if now.Sub(before.at) < lookEvery {
		return nil
	}
	term := l.backend(w)
	screen, err := term.capture(ctx, w)
	if err != nil {
		return err
	}
	tail := flatten(screen)
	l.looks[w.ID] = look{now, still(tail)}
	found, limited := readLimit(tail, now)
	if !limited {
		if w.LimitedUntil.IsZero() {
			return nil
		}
		return l.store.WindowRecovered(ctx, w) // it went on, or the person helped
	}
	if before.still != still(tail) {
		return nil
	}

	if w.LimitedUntil.IsZero() {
		until := found.until
		switch {
		case until.IsZero():
			until = now.Add(unknownReset)
		case found.own:
			until = until.Add(ownResume)
		default:
			until = until.Add(margin)
		}
		if again := w.ResumedAt.Add(retryPause); !w.ResumedAt.IsZero() && until.Before(again) {
			until = again
		}
		return l.store.WindowLimited(ctx, w, until)
	}
	if !l.resume || now.Before(w.LimitedUntil) {
		return nil
	}
	if found.own && found.until.After(now) {
		// It has set itself a later time. The next look records that.
		return l.store.WindowRecovered(ctx, w)
	}
	mine, err := l.store.WindowResumed(ctx, w, now)
	if err != nil || !mine {
		return err
	}
	if claudeMenu.MatchString(tail) {
		// Otherwise the text would pick something from the menu.
		if err := term.press(ctx, w, "Escape"); err != nil {
			return err
		}
	}
	return term.submit(ctx, w, resumePrompt(w))
}
