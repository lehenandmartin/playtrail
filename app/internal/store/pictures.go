package store

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Settings → Library → Pictures: the list to choose pictures from, and what someone decided there.

// What someone decided about the picture of an item. Nothing replaces such a picture by itself any more.
const (
	PictureChosen = "chosen" // this picture
	PictureNone   = "none"   // no picture: keep the drawn one
	PictureKept   = "kept"   // from before choices were written down: it may be someone's own, so Navidrome leaves it
)

// ownPicture is the SQL for that decision about item x; its kind is filled in.
func ownPicture(kind string) string {
	return `(SELECT v FROM settings WHERE k='own_picture:` + kind + `:'||x.id)`
}

func ownPictureKey(kind string, id int64) string { return fmt.Sprintf("own_picture:%s:%d", kind, id) }

// PictureDecision returns PictureChosen, PictureNone or "" when nobody decided anything.
func (s *Store) PictureDecision(kind string, id int64) string {
	return s.Setting(ownPictureKey(kind, id), "")
}

// DecidePicture remembers a decision; "" forgets it.
func (s *Store) DecidePicture(kind string, id int64, what string) error {
	if _, err := imageTable(kind); err != nil {
		return err
	}
	if what == "" {
		return s.DeleteSetting(ownPictureKey(kind, id))
	}
	return s.SetSetting(ownPictureKey(kind, id), what)
}

// KeepCovers runs once: earlier versions did not write down which covers someone chose, so the ones there are stay.
func (s *Store) KeepCovers() error {
	const done = "covers_kept_v1"
	if s.Setting(done, "") != "" {
		return nil
	}
	_, err := s.DB.Exec(`INSERT OR IGNORE INTO settings(k,v) SELECT 'own_picture:album:'||id,? FROM albums WHERE image!='' UNION ALL SELECT ?,'1'`, PictureKept, done)
	return err
}

// PictureItem is an artist or album in the list.
type PictureItem struct {
	Kind  string `json:"kind"`
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Sub   string `json:"sub,omitempty"` // the artist of an album
	Image string `json:"image,omitempty"`
	Count int    `json:"count"`
}

// PictureItems lists artists and albums together, most listened first: the ones without a picture, or with all every one.
// q searches names, and for an album also its artist. total is how many there are without limit.
func (s *Store) PictureItems(all bool, q string, limit, offset int) (items []PictureItem, total int, err error) {
	q = typed(q)
	where := func(kind string) string {
		w := `1`
		if !all {
			w = `(x.image IS NULL OR x.image='') AND coalesce(` + ownPicture(kind) + `,'')!='none'`
		}
		if q != "" {
			names := `x.id IN (SELECT item_id FROM aliases WHERE kind='` + kind + `' AND lgmatch(key,?1)<9)`
			if kind == "album" {
				names += ` OR x.id IN (SELECT aa.album_id FROM album_artists aa JOIN aliases a ON a.kind='artist' AND a.item_id=aa.artist_id WHERE lgmatch(a.key,?1)<9)`
			}
			w += ` AND (` + names + `)`
		}
		return w
	}
	rows, err := s.DB.Query(`SELECT *, count(*) OVER () FROM (
		SELECT 'artist' kind, x.id id, x.name title, '' sub, coalesce(x.image,'') image, coalesce(p.c,0) c FROM artists x
			LEFT JOIN (SELECT ta.artist_id i, sum(ts.plays) c FROM track_artists ta JOIN track_stats ts ON ts.track_id=ta.track_id GROUP BY 1) p ON p.i=x.id
			WHERE `+where("artist")+`
		UNION ALL
		SELECT 'album', x.id, x.title, `+albumArtist+`, coalesce(x.image,''), coalesce(p.c,0) FROM albums x
			LEFT JOIN (SELECT t.album_id i, sum(ts.plays) c FROM tracks t JOIN track_stats ts ON ts.track_id=t.id GROUP BY 1) p ON p.i=x.id
			WHERE `+where("album")+`
		) ORDER BY c DESC, title COLLATE LGFOLD, kind, id LIMIT ?2 OFFSET ?3`,
		q, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items = []PictureItem{}
	for rows.Next() {
		var it PictureItem
		if err := rows.Scan(&it.Kind, &it.ID, &it.Title, &it.Sub, &it.Image, &it.Count, &total); err != nil {
			return nil, 0, err
		}
		items = append(items, it)
	}
	return items, total, rows.Err()
}

// A picture someone replaced stays for a while, so it can be put back.

const oldPicture = "old_picture:" // + picture id: "<kind>:<item id> <unix time>"

// RetirePicture marks a replaced picture of an item, to be deleted by DropRetired.
func (s *Store) RetirePicture(kind string, id int64, image string, at time.Time) error {
	return s.SetSetting(oldPicture+image, fmt.Sprintf("%s:%d %d", kind, id, at.Unix()))
}

// WasPicture reports whether image was the picture of this item and still exists.
func (s *Store) WasPicture(kind string, id int64, image string) bool {
	return strings.HasPrefix(s.Setting(oldPicture+image, ""), fmt.Sprintf("%s:%d ", kind, id))
}

// DropRetired deletes the pictures that were replaced before the given time.
func (s *Store) DropRetired(dir string, before time.Time) error {
	rows, err := s.DB.Query(`SELECT k,v FROM settings WHERE k LIKE 'old\_picture:%' ESCAPE '\'`)
	if err != nil {
		return err
	}
	var gone []string
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return err
		}
		_, at, _ := strings.Cut(v, " ")
		if t, _ := strconv.ParseInt(at, 10, 64); t < before.Unix() {
			gone = append(gone, strings.TrimPrefix(k, oldPicture))
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, img := range gone {
		if err := s.DeleteSetting(oldPicture + img); err != nil {
			return err
		}
		s.DeleteUnreferencedImage(dir, img)
	}
	return nil
}
