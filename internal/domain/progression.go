package domain

import "slices"

const (
	ProgressionVersion = 1
	PityLimit          = 60
	MaxStars           = 5
	TrainingCost       = 100
)

var TrainingFocus = [...]string{"Speed", "Stamina", "Power", "Guts", "Wisdom"}

// The existing training totals remain the source for ranking and achievements.
// The new fields live together so a pre-v2.1 profile can be upgraded in place.
type Progression struct {
	Version    int                      `json:"version"`
	Pity       int                      `json:"pity"`
	Shards     map[string]int           `json:"shards"`
	StarLevels map[string]int           `json:"star_levels"`
	Attributes map[string]TrainingStats `json:"attributes"`
}

type TrainingStats map[string]int

func (g *Progression) init(totals map[string]int) {
	if g.Version == 0 {
		g.Version = ProgressionVersion
	}
	if g.Shards == nil {
		g.Shards = make(map[string]int)
	}
	if g.StarLevels == nil {
		g.StarLevels = make(map[string]int)
	}
	if g.Attributes == nil {
		g.Attributes = make(map[string]TrainingStats)
	}
	for name, total := range totals {
		if total > 0 && g.Attributes[name] == nil {
			g.Attributes[name] = splitPoints(total)
		}
	}
}

func splitPoints(total int) TrainingStats {
	stats := make(TrainingStats, len(TrainingFocus))
	for i, key := range TrainingFocus {
		stats[key] = total / len(TrainingFocus)
		if i < total%len(TrainingFocus) {
			stats[key]++
		}
	}
	return stats
}

func (s TrainingStats) Total() int {
	total := 0
	for _, key := range TrainingFocus {
		total += s[key]
	}
	return total
}

func (s TrainingStats) Weakest() string {
	weakest := TrainingFocus[0]
	for _, key := range TrainingFocus[1:] {
		if s[key] < s[weakest] {
			weakest = key
		}
	}
	return weakest
}

// BaseStars describes a Scout pull, independently of the owner's upgrades.
func BaseStars(name string) int {
	if slices.Contains(Pool1, name) {
		return 1
	}
	if slices.Contains(Pool2, name) {
		return 2
	}
	return 3
}

func (g Progression) Stars(name string) int {
	return min(MaxStars, max(BaseStars(name), g.StarLevels[name]))
}

func UpgradeCost(current int) int {
	switch current {
	case 1:
		return 5
	case 2:
		return 15
	case 3:
		return 30
	case 4:
		return 60
	}
	return 0
}

func (g Progression) CanUpgrade(name string) bool {
	cost := UpgradeCost(g.Stars(name))
	return cost > 0 && g.Shards[name] >= cost
}

func DuplicateShards(stars int) int {
	switch stars {
	case 1:
		return 1
	case 2:
		return 3
	case 3:
		return 10
	}
	return 0
}

// CreditPull only updates per-character shards and the current streak. It is
// also used to credit documented old pulls without replaying their transactions.
func (g *Progression) CreditPull(name string, stars int, fresh bool) int {
	if stars == 3 {
		g.Pity = 0
	} else {
		g.Pity = min(g.Pity+1, PityLimit-1)
	}
	if fresh {
		return 0
	}
	amount := DuplicateShards(stars)
	g.Shards[name] += amount
	return amount
}

// Featured returns the same six names for portrait loading and card drawing.
func (p Profile) Featured() []string {
	owned := slices.Clone(p.Owned)
	slices.SortStableFunc(owned, func(a, b string) int { return p.Stars(b) - p.Stars(a) })
	out := make([]string, 0, 6)
	for _, list := range [][]string{p.Favorites, owned} {
		for _, name := range list {
			if !slices.Contains(out, name) && slices.Contains(p.Owned, name) {
				out = append(out, name)
			}
			if len(out) == 6 {
				return out
			}
		}
	}
	return out
}
