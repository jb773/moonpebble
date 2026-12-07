package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Watched folder, like Dawarich's: drop files in and they are imported.
// In the add-on this is /share/moonpebble, reachable over HA's Samba share.
//
//	/share/moonpebble/<user-name>/takeout.zip  -> imported for that user (lower case, hyphens)
//	/share/moonpebble/track.gpx                -> imported, unassigned
//
// Finished files move to imported/ (or failed/ with a .error note).
func (s *Server) watchFolder(ctx context.Context) {
	dir := s.cfg.WatchDir
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("watch: %v", err)
		return
	}
	log.Printf("watching %s for imports", dir)
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		s.scanWatchDir(dir)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) scanWatchDir(dir string) {
	batch := "folder-" + strconv.FormatInt(time.Now().Unix(), 36) // what one pass finds belongs together
	users, _ := s.st.Users()
	userFor := map[string]string{}
	// Folders are named in lower case with hyphens, no spaces ("sam-smith");
	// "Sam Smith" or "sam_smith" are read the same way. Each person's folder
	// is made, so it is there to drop files into over Samba.
	// Two people whose names read the same get folders of their own (see userDirNames); the plain shared
	// name then belongs to nobody, so a file dropped there is never given to the wrong one of them.
	names := userDirNames(users)
	ambiguous := map[string]bool{}
	seen := map[string]int64{}
	for _, u := range users {
		if n := dirName(u.Name); seen[n] != 0 && seen[n] != u.ID {
			ambiguous[n] = true
		} else {
			seen[n] = u.ID
		}
	}
	for _, u := range users {
		id := strconv.FormatInt(u.ID, 10)
		if n := dirName(u.Name); !ambiguous[n] && n != "unnamed" {
			userFor[n] = id
		}
		userFor[names[u.ID]] = id
		if u.Person != "" {
			if _, taken := userFor[dirName(strings.TrimPrefix(u.Person, "person."))]; !taken {
				userFor[dirName(strings.TrimPrefix(u.Person, "person."))] = id
			}
		}
		if n := names[u.ID]; n != "imported" && n != "failed" && n != "export" {
			os.MkdirAll(filepath.Join(dir, n), 0o755)
		}
	}
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if d.IsDir() {
			if rel != "." && (parts[0] == "imported" || parts[0] == "failed" || parts[0] == "export" || len(parts) > 1) {
				return filepath.SkipDir
			}
			return nil
		}
		if len(parts) > 2 {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".error") {
			return nil
		}
		// Skip files still being copied in.
		if info, err := d.Info(); err != nil || time.Since(info.ModTime()) < 20*time.Second {
			return nil
		}
		user := ""
		if len(parts) == 2 {
			user = userFor[dirName(parts[0])]
		}
		if isBackupZip(path) {
			// The share folder is reachable only by whoever the Home Assistant admin gave Samba access to,
			// so a backup dropped there is restored, but always noted in the log.
			log.Printf("watch: %s is a Moonpebble backup; restoring it (dropped in the share folder)", rel)
		}
		s.importMu.Lock()
		res, err := s.importFileWith(path, name, user, "", ImportOptions{Thin: s.app().ThinImports, Batch: batch})
		s.importMu.Unlock()
		target := "imported"
		if err != nil {
			target = "failed"
			log.Printf("watch: %s: %v", rel, err)
		} else {
			log.Printf("watch: %s -> %s (%d points)", rel, res.Source, res.Points)
		}
		dest := filepath.Join(dir, target, time.Now().Format("20060102-150405")+"-"+name)
		os.MkdirAll(filepath.Dir(dest), 0o755)
		if os.Rename(path, dest) != nil {
			os.Remove(path)
		}
		if err != nil {
			os.WriteFile(dest+".error", []byte(err.Error()+"\n"), 0o644)
		}
		return nil
	})
}
