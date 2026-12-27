package server

import (
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"playtrail/internal/artwork"
	"playtrail/internal/store"
)

// Choosing pictures: the list in Settings → Library → Pictures and the suggestions, which the Edit window also shows.

// undoFor is how long a replaced picture is kept.
const undoFor = time.Hour

// pictureItems lists artists and albums without a picture, or with ?all all of them.
func (s *Server) pictureItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	items, total, err := s.St.PictureItems(q.Has("all"), q.Get("q"), limit, max(offset, 0))
	if err != nil {
		s.Log.Error("listing pictures", "err", err)
		jsonErr(w, 500, "Something went wrong")
		return
	}
	jsonOK(w, map[string]any{"items": items, "total": total})
}

// suggestions looks for pictures to choose from at the sources that are switched on.
func (s *Server) suggestions(w http.ResponseWriter, r *http.Request) {
	kind, id := r.PathValue("kind"), pathID(r)
	if (kind != "artist" && kind != "album") || id <= 0 || s.Art == nil {
		jsonErr(w, 400, "This is not possible")
		return
	}
	offers, partly, err := s.Art.Suggest(r.Context(), kind, id)
	if err != nil {
		if r.Context().Err() == nil {
			jsonErr(w, 404, "Not found")
		}
		return
	}
	if offers == nil {
		offers = []artwork.Offer{}
	}
	jsonOK(w, map[string]any{"items": offers, "partly": partly, "off": !s.Art.Searching()})
}

// suggested serves the small version of a suggestion, so the browser never contacts the source itself.
func (s *Server) suggested(w http.ResponseWriter, r *http.Request) {
	if s.Art != nil {
		if b, ok := s.Art.Preview(r.PathValue("id")); ok {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Cache-Control", "private, max-age=3600")
			w.Write(b)
			return
		}
	}
	http.NotFound(w, r)
}

// usePicture gives an item a picture someone chose. The old one stays for undoFor, so undoPicture can put it back.
func (s *Server) usePicture(w http.ResponseWriter, kind string, id int64, picture string) {
	prev, decided := s.St.Image(kind, id), s.St.PictureDecision(kind, id)
	if err := s.St.SetImage(kind, id, picture); err != nil {
		s.St.DeleteUnreferencedImage(s.Art.Dir, picture)
		jsonErr(w, 500, "Saving failed")
		return
	}
	if err := s.St.DecidePicture(kind, id, store.PictureChosen); err != nil {
		s.Log.Error("remembering a chosen picture", "err", err)
	}
	if prev != "" && prev != picture {
		if err := s.St.RetirePicture(kind, id, prev, time.Now()); err != nil {
			s.Log.Error("keeping a replaced picture", "err", err)
		}
	}
	s.dropOldPictures(time.Now())
	s.Changed()
	jsonOK(w, map[string]any{"ok": true, "image": picture, "undo": undoPicture{prev, decided}})
}

func (s *Server) dropOldPictures(now time.Time) {
	if err := s.St.DropRetired(filepath.Join(s.Cfg.DataDir, "images"), now.Add(-undoFor)); err != nil {
		s.Log.Error("deleting replaced pictures", "err", err)
	}
}

// undoPicture is what an item had before a choice.
type undoPicture struct {
	Image   string `json:"image"`
	Decided string `json:"decided"`
}

// putBack undoes a choice.
func (s *Server) putBack(w http.ResponseWriter, kind string, id int64, to undoPicture) {
	now := s.St.Image(kind, id)
	if to.Image != "" && to.Image != now && !s.St.WasPicture(kind, id, to.Image) || to.Decided != "" && to.Decided != store.PictureChosen && to.Decided != store.PictureNone && to.Decided != store.PictureKept {
		jsonErr(w, 409, "The earlier picture is no longer there")
		return
	}
	err := s.St.SetImage(kind, id, to.Image)
	if err == nil {
		err = s.St.DecidePicture(kind, id, to.Decided)
	}
	if err != nil {
		jsonErr(w, 500, "Saving failed")
		return
	}
	if now != "" && now != to.Image {
		s.St.DeleteUnreferencedImage(s.Art.Dir, now)
	}
	s.Changed()
	jsonOK(w, map[string]any{"ok": true, "image": to.Image})
}

// keepDrawn keeps the drawn cover: the item leaves the list and is not looked up by itself any more.
func (s *Server) keepDrawn(w http.ResponseWriter, kind string, id int64) {
	was := undoPicture{s.St.Image(kind, id), s.St.PictureDecision(kind, id)}
	if was.Image != "" {
		jsonErr(w, 409, "This already has a picture")
		return
	}
	if err := s.St.DecidePicture(kind, id, store.PictureNone); err != nil {
		jsonErr(w, 500, "Saving failed")
		return
	}
	s.Changed()
	jsonOK(w, map[string]any{"ok": true, "undo": was})
}

// acceptErr says why a suggestion could not be used.
func acceptErr(err error) string {
	if errors.Is(err, artwork.ErrGone) {
		return "This suggestion has expired"
	}
	return userImageErr(err)
}
