package server

import (
	"net/http"
	"slices"

	"playtrail/internal/store"
)

// listDuplicates shows what looks double, so the owner can pick what to merge.
func (s *Server) listDuplicates(w http.ResponseWriter, r *http.Request) {
	d, err := s.St.FindDuplicates()
	if err != nil {
		s.Log.Error("finding duplicates", "err", err)
		jsonErr(w, 500, "Finding duplicates failed")
		return
	}
	jsonOK(w, d)
}

// mergeDuplicates merges groups of one kind: the first id of a group is kept, the rest is merged into it.
// A safety copy of the database goes into backups/ first. Groups that no longer exist are skipped.
func (s *Server) mergeDuplicates(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind   string
		Groups [][]int64
	}
	if !decode(w, r, &in) {
		return
	}
	if !slices.Contains([]string{"artist", "album", "track"}, in.Kind) || len(in.Groups) == 0 || len(in.Groups) > 1000 {
		jsonErr(w, 400, "This is not possible")
		return
	}
	s.RestoreMu.RLock()
	defer s.RestoreMu.RUnlock()
	if _, err := s.safetyCopy("merge"); err != nil {
		s.Log.Error("safety copy before merge", "err", err)
		jsonErr(w, 500, "Creating the safety copy failed, nothing was merged")
		return
	}
	merged, skipped, ids := 0, 0, []int64{}
	for _, g := range in.Groups {
		if len(g) < 2 || len(g) > 50 {
			skipped++
			continue
		}
		for _, from := range g[1:] {
			id, err := s.St.Merge(in.Kind, from, g[0], store.MergeOptions{})
			if err != nil {
				skipped++
				continue
			}
			merged, ids = merged+1, append(ids, id)
		}
	}
	if merged > 0 {
		s.Changed()
	}
	jsonOK(w, map[string]any{"merged": merged, "skipped": skipped, "merges": ids})
}

// notDuplicates remembers that a group is not the same thing (undo takes that back), or with reset suggests everything again.
func (s *Server) notDuplicates(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind  string
		IDs   []int64
		Undo  bool
		Reset bool
	}
	if !decode(w, r, &in) {
		return
	}
	s.RestoreMu.RLock()
	defer s.RestoreMu.RUnlock()
	var err error
	if in.Reset {
		err = s.St.ForgetNotDupes()
	} else {
		err = s.St.NotDupes(in.Kind, in.IDs, in.Undo)
	}
	if err != nil {
		s.curateErr(w, "not duplicates", err)
		return
	}
	jsonOK(w, map[string]any{"ok": true})
}
