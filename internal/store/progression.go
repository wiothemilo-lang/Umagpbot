package store

import (
	"encoding/json"
	"slices"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
)

// Upgrade only the profile being used. The marker and the credits are in the
// caller's transaction, so a rollback or restart can never grant them twice.
// The original pull rows, totals, balance, rankings and ledger are untouched.
func (t *Tx) creditHistory(id string, p *domain.Profile) error {
	rows, err := t.Query("SELECT payload FROM pulls WHERE user_id=? ORDER BY id", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		// A missing is_new is not proof of a duplicate. A gap in the
		// chronological record breaks the streak, but not other valid credits.
		var batch []struct {
			Name  string `json:"name"`
			Stars int    `json:"stars"`
			New   *bool  `json:"is_new"`
		}
		if json.Unmarshal([]byte(raw), &batch) != nil || (len(batch) != 1 && len(batch) != 10) {
			p.Pity = 0
			continue
		}
		for _, pull := range batch {
			if pull.Name == "" || pull.Stars < 1 || pull.Stars > 3 || !slices.Contains(p.Owned, pull.Name) {
				p.Pity = 0
				continue
			}
			p.CreditPull(pull.Name, pull.Stars, pull.New == nil || *pull.New)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	// Patch only the new object, preserving any unrelated historical fields.
	_, err = t.Exec(`UPDATE users SET profile=json_set(profile,'$.progression',json(?)) WHERE id=?`, string(Encode(p.Progression)), id)
	return err
}
