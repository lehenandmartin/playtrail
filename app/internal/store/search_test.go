package store

import "testing"

func TestSearchRanksStartOfNameFirst(t *testing.T) {
	st := open(t)
	add(t, st, "The Band", "Tune", 100) // contains "band", plays 1
	add(t, st, "Bandit", "Ander", 200)  // starts with "band", plays 1
	for i := int64(0); i < 5; i++ {
		add(t, st, "The Band", "Tune", 1000+i*1000) // popular, but only contains it
	}
	hits, err := st.Search("  BAND ", 6)
	if err != nil {
		t.Fatal(err)
	}
	var artists []string
	for _, h := range hits {
		if h.Kind == "artist" {
			artists = append(artists, h.Title)
		}
	}
	if len(artists) != 2 || artists[0] != "Bandit" {
		t.Fatalf("artists = %v, want Bandit first (name starts with the term)", artists)
	}
	if h, _ := st.Search("100%_", 6); len(h) != 0 {
		t.Fatalf("wildcards must be literal, got %v", h)
	}
}

func TestSearchTheWayPeopleType(t *testing.T) {
	st := open(t)
	add(t, st, "Kid Cudi", "Day 'N' Nite", 100)
	add(t, st, "Kid Cudi", "Erase Me", 200)
	add(t, st, "Someone Else", "Day Tripper", 300)
	add(t, st, "Ed", "÷", 400)
	tracks := func(q string) (out []string) {
		t.Helper()
		hits, err := st.Search(q, 6)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			if h.Kind == "track" {
				out = append(out, h.Title)
			}
		}
		return out
	}
	for _, q := range []string{"Day N Nite", "day 'n' nite", "daynnite", "nite day", "kid cudi day", "day n nite kid cudi"} {
		if got := tracks(q); len(got) != 1 || got[0] != "Day 'N' Nite" {
			t.Errorf("%q finds %v", q, got)
		}
	}
	if got := tracks("kid cudi"); len(got) != 0 { // only the artist, not everything it made
		t.Errorf("the artist's name finds tracks %v", got)
	}
	if got := tracks("÷"); len(got) != 1 {
		t.Errorf("a name of only signs finds %v", got)
	}
	for _, sort := range []string{"plays", "az"} {
		if got, err := st.ListSorted("track", "day n nite", sort, 60, 0); err != nil || len(got) != 1 {
			t.Errorf("library filter = %v, %v", got, err)
		}
	}
	if got, err := st.PeriodList("track", "day n nite", "plays", 1, 60, 0); err != nil || len(got) != 1 {
		t.Errorf("library filter with a period = %v, %v", got, err)
	}
	if got, _, err := st.PictureItems(true, "kid-cudi", 60, 0); err != nil || len(got) == 0 {
		t.Errorf("pictures window = %v, %v", got, err)
	}
}
