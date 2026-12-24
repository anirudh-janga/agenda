package core

import (
	"database/sql"
	"strings"
)

// codeLetters is how many letters of a title are considered for its code.
const codeLetters = 40

// unfit are codes that nobody wants to read out in a meeting.
var unfit = map[string]bool{"ASS": true, "COK": true, "CUM": true, "DIK": true, "FAG": true, "FUC": true, "FUK": true,
	"KKK": true, "NGR": true, "NIG": true, "SEX": true, "SHT": true, "TIT": true, "WTF": true}

// makeCode makes a code of three letters from a title. It takes letters in the
// order they have there, preferably the first ones of words: "Move to Postgres"
// is MTP and "Alpha" is ALP. When a title has no free combination, the code
// only starts like the title if it can.
func makeCode(title string, taken map[string]bool) string {
	free := func(code string) bool { return !taken[code] && !unfit[code] }
	var letters []byte
	var starts []int // 1 for the first letter of a word
	inWord := false
	for _, r := range strings.ToUpper(title) {
		if r < 'A' || r > 'Z' {
			// An apostrophe does not end a word, and neither does a letter that
			// codes cannot have.
			inWord = inWord && (r == '\'' || r == '’' || r > 0x7f)
			continue
		}
		if len(letters) == codeLetters {
			break
		}
		start := 1
		if inWord {
			start = 0
		}
		letters, starts, inWord = append(letters, byte(r)), append(starts, start), true
	}
	for want := 3; want >= 0; want-- {
		for i := range letters {
			for j := i + 1; j < len(letters); j++ {
				for k := j + 1; k < len(letters); k++ {
					code := string([]byte{letters[i], letters[j], letters[k]})
					if starts[i]+starts[j]+starts[k] == want && free(code) {
						return code
					}
				}
			}
		}
	}

	// Count on from the start of the title, which changes the last letter first.
	const all = 26 * 26 * 26
	first := 0
	for i := range 3 {
		first *= 26
		if i < len(letters) {
			first += int(letters[i] - 'A')
		}
	}
	for i := range all {
		n := (first + i) % all
		if code := string([]byte{byte('A' + n/26/26), byte('A' + n/26%26), byte('A' + n%26)}); free(code) {
			return code
		}
	}
	return "" // more plans than codes; they go without
}

// nameNewPlans gives a code to every plan that has none. The write lock that tx
// holds keeps two plans from getting the same one.
func nameNewPlans(tx *sql.Tx) error {
	taken, titles, ids := map[string]bool{}, []string{}, []int64{}
	err := query(tx, func(r *sql.Rows) error {
		var id int64
		var title, code string
		if err := r.Scan(&id, &title, &code); err != nil {
			return err
		}
		if code != "" {
			taken[code] = true
			return nil
		}
		ids, titles = append(ids, id), append(titles, title)
		return nil
	}, "SELECT id, title, code FROM plans ORDER BY id")
	if err != nil {
		return err
	}
	for i, id := range ids {
		code := makeCode(titles[i], taken)
		taken[code] = true
		if _, err := tx.Exec("UPDATE plans SET code = ? WHERE id = ?", code, id); err != nil {
			return err
		}
	}
	return nil
}
