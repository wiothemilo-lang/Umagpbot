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

func TestClipKeepsGraphemeClusters(t *testing.T) {
	const family = "👨‍👩‍👧‍👦"
	const flag = "🇻🇳"
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"e\u0301x", 1, "e\u0301"}, // combining mark cannot be split
		{"e\u0301x", 2, "e\u0301"}, // next cluster does not fit
		{"ae\u0301b", 2, "a"},      // never cut before the combining mark
		{"a❤️b", 2, "a"},           // variation selector stays with the heart
		{"a👍🏽b", 2, "a"},           // emoji modifier is part of the cluster
		{"ab" + family, 4, "ab"},   // ZWJ family is atomic
		{family + "x", 3, family},  // fallback keeps the first cluster whole
		{"x" + flag + "y", 2, "x"}, // regional-indicator flag is atomic
		{flag + "z", 1, flag},      // fallback keeps the flag whole
		{"a\r\nb", 3, "a\r\n"},     // CRLF pair is not split
		{"abc", 0, ""},             // non-positive limit is empty
		{"日本語 Việt 🏇", 3, "日本語"},   // unchanged ASCII/CJK behavior
	}
	for _, tc := range cases {
		if got := Clip(tc.in, tc.n); got != tc.want {
			t.Errorf("Clip(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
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
