package core

import (
	"database/sql"
	"errors"
	"math/rand/v2"
)

// codeLetters has no vowels, so that codes do not spell words.
const codeLetters = "BCDFGHJKLMNPQRSTVWXZ"

// maxCodes is how many codes of three letters there are.
const maxCodes = len(codeLetters) * len(codeLetters) * len(codeLetters)

// newCode picks a code that no story has yet in the plan of this wave. The
// write lock that tx holds keeps it free until the story is inserted.
func newCode(tx *sql.Tx, waveID int64) (string, error) {
	taken := map[string]bool{}
	err := query(tx, func(r *sql.Rows) error {
		var code string
		err := r.Scan(&code)
		taken[code] = true
		return err
	}, `SELECT code FROM stories WHERE wave_id IN
		(SELECT id FROM waves WHERE plan_id = (SELECT plan_id FROM waves WHERE id = ?))`, waveID)
	if err != nil {
		return "", err
	}
	first := rand.IntN(maxCodes)
	for i := range maxCodes {
		if code := codeAt((first + i) % maxCodes); !taken[code] {
			return code, nil
		}
	}
	return "", errors.New("the plan has too many stories; continue in a new plan")
}

func codeAt(n int) string {
	const base = len(codeLetters)
	return string([]byte{codeLetters[n/base/base], codeLetters[n/base%base], codeLetters[n%base]})
}
