// Otogakure: profiles. Each person gets a profile with their own music folder on the NAS and
// their own playlists. Set up on the web page's settings (folder chosen with a folder browser).
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const sharesRoot = "/mnt/user" // music must be in a share, so the speakers can read it over SMB

type Profile struct {
	Name   string `json:"name"`
	Folder string `json:"folder"` // e.g. /mnt/user/UNRAID/Music/Mom
}

type ProfileStore struct {
	mu   sync.RWMutex
	list []Profile
	file string
}

var profStore *ProfileStore

func newProfileStore(dataDir string) *ProfileStore {
	p := &ProfileStore{file: filepath.Join(dataDir, "profiles.json")}
	if b, err := os.ReadFile(p.file); err == nil {
		json.Unmarshal(b, &p.list)
	}
	return p
}

func (p *ProfileStore) List() []Profile {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]Profile{}, p.list...)
}

func (p *ProfileStore) Names() []string {
	var n []string
	for _, x := range p.List() {
		n = append(n, x.Name)
	}
	return n
}

// inShares: a real folder under /mnt/user/<share>/..., with no way out of it.
func inShares(folder string) (string, error) {
	f := filepath.Clean(folder)
	rel, err := filepath.Rel(sharesRoot, f)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("pick a folder inside a share (under %s)", sharesRoot)
	}
	if st, err := os.Stat(f); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%s is not a folder", f)
	}
	return f, nil
}

// Set replaces the profile list after checking every entry.
func (p *ProfileStore) Set(list []Profile) error {
	seen := map[string]bool{}
	for i := range list {
		list[i].Name = strings.TrimSpace(list[i].Name)
		if list[i].Name == "" {
			return fmt.Errorf("every profile needs a name")
		}
		if seen[strings.ToLower(list[i].Name)] {
			return fmt.Errorf("two profiles are called %q", list[i].Name)
		}
		seen[strings.ToLower(list[i].Name)] = true
		f, err := inShares(list[i].Folder)
		if err != nil {
			return fmt.Errorf("%s: %v", list[i].Name, err)
		}
		list[i].Folder = f
	}
	for i := range list {
		for j := range list {
			if i != j && (samePath(list[i].Folder, list[j].Folder) || insidePath(list[i].Folder, list[j].Folder)) {
				return fmt.Errorf("%s and %s use the same music (one folder is inside the other); give each its own folder",
					list[i].Name, list[j].Name)
			}
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name) })
	b, _ := json.MarshalIndent(list, "", " ")
	if err := os.WriteFile(p.file+".tmp", b, 0644); err != nil {
		return err
	}
	if err := os.Rename(p.file+".tmp", p.file); err != nil {
		return err
	}
	p.mu.Lock()
	p.list = list
	p.mu.Unlock()
	return nil
}

// roots: the folders to index and the profile each belongs to. No profiles: the music folder
// from the settings, for everyone.
func roots(c Config) map[string]string {
	ps := profStore.List()
	if len(ps) == 0 {
		return map[string]string{c.MusicPath: ""}
	}
	out := map[string]string{}
	for _, x := range ps {
		out[x.Folder] = x.Name
	}
	return out
}

// ---- web page: profiles and the folder browser --------------------------------------------

func (a *App) profilesAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		var list []Profile
		if err := json.NewDecoder(r.Body).Decode(&list); err != nil {
			fail(w, err)
			return
		}
		before := profStore.List()
		if err := profStore.Set(list); err != nil {
			fail(w, err)
			return
		}
		for _, old := range before {
			for _, nw := range profStore.List() {
				if samePath(old.Folder, nw.Folder) && old.Name != nw.Name {
					a.pl.RenameProfile(old.Name, nw.Name)
				}
			}
		}
		go a.refresh(true)
	}
	writeJSON(w, 200, profStore.List())
}

// folders lists the subfolders of a folder under /mnt/user, for picking a profile's folder.
func (a *App) folders(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("path")
	if dir == "" {
		dir = sharesRoot
	}
	dir = filepath.Clean(dir)
	if rel, err := filepath.Rel(sharesRoot, dir); err != nil || strings.HasPrefix(rel, "..") {
		fail(w, fmt.Errorf("only folders under %s", sharesRoot))
		return
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		fail(w, err)
		return
	}
	subs := []string{}
	for _, e := range ents {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			subs = append(subs, e.Name())
		}
	}
	sort.Slice(subs, func(i, j int) bool { return strings.ToLower(subs[i]) < strings.ToLower(subs[j]) })
	parent := ""
	if dir != sharesRoot {
		parent = filepath.Dir(dir)
	}
	writeJSON(w, 200, map[string]any{"path": dir, "parent": parent, "folders": subs})
}
