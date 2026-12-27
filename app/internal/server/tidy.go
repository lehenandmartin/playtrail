package server

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Merging and restoring first save the whole database in backups/, so they can be undone. Those copies hold everything,
// also what is deleted later, so only the newest few are kept and none for longer than a month.
const (
	keepCopies = 3
	keepFor    = 30 * 24 * time.Hour
	copyStamp  = "20060102-150405.000"
)

var safetyName = regexp.MustCompile(`^before-(?:merge|restore|artist-split)-(\d{8}-\d{6}\.\d{3})\.db$`)

// picturesOf ends the name of the folder with the pictures of a safety copy. Only a restore replaces them all.
const picturesOf = ".images"

// halfCopy starts the name of a safety copy that is not finished yet.
const halfCopy = ".tmp-copy-"

// safetyCopy saves the database as it is now and lets go of the oldest copies; why is "merge", "restore" or "artist-split".
func (s *Server) safetyCopy(why string) (path string, err error) {
	if path, err = s.saveCopy(why); err != nil {
		return "", err
	}
	s.tidyCopies(time.Now()) // only now: the new copy is there
	return path, nil
}

// saveCopy only saves. The copy gets its name once it is whole, so a half one never counts.
func (s *Server) saveCopy(why string) (path string, err error) {
	dir := filepath.Join(s.Cfg.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := "before-" + why + "-" + time.Now().Format(copyStamp) + ".db"
	half := filepath.Join(dir, halfCopy+name)
	defer os.Remove(half)
	if _, err := s.St.DB.Exec(`VACUUM INTO ?`, half); err != nil {
		return "", err
	}
	if err := wholeDB(half); err != nil {
		return "", err
	}
	path = filepath.Join(dir, name)
	return path, os.Rename(half, path)
}

// wholeDB checks a database that was just written, and makes sure it is on the disk.
var wholeDB = func(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var ok string
	if err := db.QueryRow(`PRAGMA quick_check(1)`).Scan(&ok); err != nil {
		return err
	}
	if ok != "ok" {
		return fmt.Errorf("the copy is damaged: %s", ok)
	}
	return nil
}

// tidyCopies deletes the safety copies that are no longer kept. Other files in the folder are left alone.
func (s *Server) tidyCopies(now time.Time) {
	dir := filepath.Join(s.Cfg.DataDir, "backups")
	files, err := os.ReadDir(dir)
	if err != nil {
		return // no copies yet
	}
	type old struct {
		name string
		at   time.Time
	}
	var copies []old
	for _, f := range files {
		if m := safetyName.FindStringSubmatch(f.Name()); m != nil && f.Type().IsRegular() {
			if at, err := time.ParseInLocation(copyStamp, m[1], time.Local); err == nil {
				copies = append(copies, old{f.Name(), at})
			}
		}
	}
	slices.SortFunc(copies, func(a, b old) int { return b.at.Compare(a.at) }) // newest first
	for i, c := range copies {
		if i < keepCopies && now.Sub(c.at) < keepFor {
			continue
		}
		if err := errors.Join(os.RemoveAll(filepath.Join(dir, c.name+picturesOf)), os.Remove(filepath.Join(dir, c.name))); err != nil {
			s.Log.Error("deleting an old safety copy failed", "err", err)
		}
	}
}

// Tidy runs before the server answers its first request: it deletes old safety copies and what a backup or restore
// left behind when the server stopped halfway.
func (s *Server) Tidy() {
	s.tidyCopies(time.Now())
	s.dropOldPictures(time.Now())
	half, _ := filepath.Glob(filepath.Join(s.Cfg.DataDir, "backups", halfCopy+"*"))
	for _, p := range half {
		if err := os.Remove(p); err != nil {
			s.Log.Error("deleting a half safety copy failed", "err", err)
		}
	}
	files, err := os.ReadDir(s.Cfg.DataDir)
	if err != nil {
		return
	}
	for _, f := range files {
		if f.IsDir() && (strings.HasPrefix(f.Name(), ".tmp-export-") || strings.HasPrefix(f.Name(), ".tmp-restore-")) {
			if err := os.RemoveAll(filepath.Join(s.Cfg.DataDir, f.Name())); err != nil {
				s.Log.Error("deleting a leftover folder failed", "err", err)
			}
		}
	}
}

// RunTidy keeps doing that for a server that runs for months.
func (s *Server) RunTidy(stop <-chan struct{}) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			s.tidyCopies(time.Now())
			s.dropOldPictures(time.Now())
		}
	}
}
