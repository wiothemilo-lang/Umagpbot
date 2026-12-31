package domain

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestLegacyTrainingPointsPreserved(t *testing.T) {
	for points := 0; points <= 1024; points++ {
		p := Profile{Training: map[string]int{"A": points, "B": 17}}
		p.Init()
		stats := p.Attributes["A"]
		if stats.Total() != points || p.TrainingPoints() != points+17 || p.Attributes["B"].Total() != 17 {
			t.Fatal(points, stats)
		}
		for _, key := range TrainingFocus {
			if stats[key] < points/5 || stats[key] > (points+4)/5 {
				t.Fatal(points, key, stats[key])
			}
		}
	}
	p := NewProfile()
	p.Training["A"] = 15
	p.Attributes["A"] = TrainingStats{"Power": 15}
	p.Init()
	if p.Attributes["A"]["Power"] != 15 || p.Attributes["A"].Weakest() != "Speed" {
		t.Fatal(p.Attributes)
	}
	p.Shards["A"] = 10
	p.StarLevels["A"] = 4
	p.Pity = 13
	raw, err := json.Marshal(p)
	var copy Profile
	if err != nil || json.Unmarshal(raw, &copy) != nil || copy.Attributes["A"]["Power"] != 15 || copy.Shards["A"] != 10 || copy.Stars("A") != 4 || copy.Pity != 13 {
		t.Fatal(err, string(raw))
	}
}

func TestFeaturedCharactersAndUpgradeRules(t *testing.T) {
	p := NewProfile()
	p.Owned = []string{Pool1[0], Pool2[0], Pool3[0], Pool3[1], Pool2[1], Pool1[2], Pool1[3], Pool3[2]}
	p.Favorites = []string{Pool1[2], Pool1[2], "absent"}
	p.StarLevels[Pool1[0]] = 5
	p.StarLevels[Pool2[1]] = 4
	p.StarLevels[Pool3[0]] = 1
	p.Shards[Pool1[0]] = 500
	p.Shards[Pool2[1]] = 60
	if !p.CanUpgrade(Pool2[1]) || p.CanUpgrade(Pool1[0]) || p.Stars(Pool3[0]) != 3 || BaseStars(Pool1[0]) != 1 {
		t.Fatal(p)
	}
	if got := p.Featured(); !slices.Equal(got, []string{Pool1[2], Pool1[0], Pool2[1], Pool3[0], Pool3[1], Pool3[2]}) {
		t.Fatal(got)
	}
	for current, want := range []int{0, 5, 15, 30, 60, 0, 0} {
		if got := UpgradeCost(current); got != want {
			t.Fatal(current, got)
		}
	}
	for stars, want := range []int{0, 1, 3, 10, 0} {
		if got := DuplicateShards(stars); got != want {
			t.Fatal(stars, got)
		}
	}
}
