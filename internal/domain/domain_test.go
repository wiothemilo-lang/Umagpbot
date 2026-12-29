package domain

import (
	"testing"
	"time"
)

func TestDateAndProfiles(t *testing.T) {
	if got := Date(time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC)); got != "2026-12-30" {
		t.Fatal(got)
	}
	p := NewProfile()
	if p.Carats != 15000 || p.Training == nil {
		t.Fatal(p)
	}
	p.Progress(time.Date(2026, 12, 29, 0, 0, 0, 0, VN), "scout", 10)
	p.Claimed["scout"] = true
	p.Progress(time.Date(2026, 12, 30, 0, 0, 0, 0, VN), "work", 1)
	if p.Quest["scout"] != 0 || p.Claimed["scout"] || p.Quest["work"] != 1 {
		t.Fatal(p)
	}
	if got := Clip("日本語 Việt 🏇", 3); got != "日本語" {
		t.Fatal(got)
	}
}
func TestToggle(t *testing.T) {
	v, added, err := Toggle(nil, "Gold Ship", 1)
	if err != nil || !added {
		t.Fatal(v, err)
	}
	if _, _, err = Toggle(v, "Oguri Cap", 1); err == nil {
		t.Fatal("limit ignored")
	}
	v, added, err = Toggle(v, "Gold Ship", 1)
	if err != nil || added || len(v) != 0 {
		t.Fatal(v, err)
	}
}

func TestDiscordUnicodeLimits(t *testing.T) {
	if got := ClipUTF16("🏇🏇A", 3); got != "🏇" {
		t.Fatal(got)
	}
	if got := ClipUTF16("日本語", 2); got != "日本" {
		t.Fatal(got)
	}
	if got := ClipUTF16("Việt", 100); got != "Việt" {
		t.Fatal(got)
	}
}
