package core

import (
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"testing"
)

// checkCodes fails unless every story has a code that is unique in the plan.
func checkCodes(t *testing.T, p *Plan) (codes []string) {
	t.Helper()
	seen := map[string]bool{}
	for _, w := range p.Waves {
		for _, st := range w.Stories {
			if !regexp.MustCompile("^[B-DF-HJ-NP-TV-XZ]{3}$").MatchString(st.Code) || seen[st.Code] {
				t.Errorf("story %q has the code %q", st.Title, st.Code)
			}
			seen[st.Code] = true
			codes = append(codes, st.Code)
		}
	}
	return codes
}

func TestStoryCodes(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	n := twoWaves()
	for i := range 200 {
		n.Waves[0].Stories = append(n.Waves[0].Stories, story(fmt.Sprint(i)))
	}
	p := must[*Plan](t)(s.CreatePlan(ctx, "planner", n))
	before := checkCodes(t, p)

	// More stories keep the codes of the others.
	p = must[*Plan](t)(s.AddWaves(ctx, "planner", p.ID, []NewWave{{Title: "Three", Stories: []NewStory{story("x"), story("y")}}}))
	after := checkCodes(t, p)
	if len(after) != len(before)+2 || fmt.Sprint(after[:len(before)]) != fmt.Sprint(before) {
		t.Errorf("codes changed:\n%v\n%v", before, after)
	}
}

func TestStoryCodeFindsTheLastOneFree(t *testing.T) {
	s, p := activePlan(t)
	free := p.Waves[1].Stories[0]
	err := s.write(t.Context(), func(tx *sql.Tx) error {
		for i := range maxCodes {
			if codeAt(i) == "KTX" {
				continue
			}
			if _, err := tx.Exec("INSERT INTO stories (wave_id, position, title, goal, details, code) VALUES (?, ?, '', '', '', ?)",
				p.Waves[0].ID, i+100, codeAt(i)); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("UPDATE stories SET code = 'BBB' WHERE position < 100"); err != nil {
			return err
		}
		if code, err := newCode(tx, p.Waves[1].ID); err != nil || code != "KTX" {
			t.Errorf("got %q, %v", code, err)
		}
		if _, err := tx.Exec("UPDATE stories SET code = 'KTX' WHERE id = ?", free.ID); err != nil {
			return err
		}
		_, err := newCode(tx, p.Waves[1].ID)
		wantErr(t, err, "too many stories")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Stories from before codes get one too.
func TestCodesOfPastStories(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agenda.db")
	db := must[*sql.DB](t)(sql.Open("sqlite", path))
	files := must[[]string](t)(fs.Glob(migrations, "migrations/*.sql"))
	run := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, name := range files[:10] {
		run(string(must[[]byte](t)(migrations.ReadFile(name))))
	}
	run("PRAGMA user_version = 10")
	for plan := 1; plan <= 2; plan++ {
		run(fmt.Sprintf("INSERT INTO plans (id, title, goal, context, kind, status, created_by, created_at, updated_at) VALUES (%d, 'P', 'g', '', 'software', 'active', 'planner', 1, 1)", plan))
		for wave := range 2 {
			run(fmt.Sprintf("INSERT INTO waves (id, plan_id, position, title, goal) VALUES (%d, %d, %d, 'W', '')", plan*10+wave, plan, wave+1))
			for i := range 50 {
				run(fmt.Sprintf("INSERT INTO stories (wave_id, position, title, goal, details) VALUES (%d, %d, 'S', 'g', 'd')", plan*10+wave, i+1))
			}
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s := open(t, path)
	for id := int64(1); id <= 2; id++ {
		if n := len(checkCodes(t, must[*Plan](t)(s.Plan(t.Context(), id)))); n != 100 {
			t.Errorf("plan %d has %d stories", id, n)
		}
	}
}
