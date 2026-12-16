// Otogakure: playlists, kept in the data folder (appdata) as plain JSON.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Playlist struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Profile string   `json:"profile,omitempty"` // whose playlist it is
	Tracks  []string `json:"tracks"`            // track ids, in order
	Created int64    `json:"created"`
	Updated int64    `json:"updated"`
}

type Playlists struct {
	mu   sync.Mutex
	list map[string]*Playlist
	file string
}

func newPlaylists(dataDir string) *Playlists {
	p := &Playlists{list: map[string]*Playlist{}, file: filepath.Join(dataDir, "playlists.json")}
	if b, err := os.ReadFile(p.file); err == nil {
		var ps []*Playlist
		if json.Unmarshal(b, &ps) == nil {
			for _, x := range ps {
				p.list[x.ID] = x
			}
		}
	}
	return p
}

func (p *Playlists) saveLocked() error {
	ps := make([]*Playlist, 0, len(p.list))
	for _, x := range p.list {
		ps = append(ps, x)
	}
	b, _ := json.MarshalIndent(ps, "", " ")
	tmp := p.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, p.file)
}

// RenameProfile moves a renamed profile's playlists to its new name.
func (p *Playlists) RenameProfile(from, to string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, x := range p.list {
		if x.Profile == from {
			x.Profile = to
			n++
		}
	}
	if n > 0 {
		if err := p.saveLocked(); err != nil {
			logf("playlists: %v", err)
		}
	}
}

func (p *Playlists) All(profile string) []Playlist {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Playlist, 0, len(p.list))
	for _, x := range p.list {
		if x.Profile == profile {
			out = append(out, *x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// find by id, or by name (exact, then forgiving: "gym" finds "Gym Mix" when it's the only one).
func (p *Playlists) findLocked(profile, key string) (*Playlist, error) {
	mine := []*Playlist{}
	for _, x := range p.list {
		if x.Profile == profile {
			mine = append(mine, x)
		}
	}
	for _, x := range mine {
		if x.ID == key {
			return x, nil
		}
	}
	n := norm(key)
	for _, x := range mine {
		if norm(x.Name) == n {
			return x, nil
		}
	}
	var hit []*Playlist
	for _, x := range mine {
		if nn := norm(x.Name); n != "" && (strings.Contains(nn, n) || strings.Contains(n, nn)) {
			hit = append(hit, x)
		}
	}
	if len(hit) == 1 {
		return hit[0], nil
	}
	var names []string
	for _, x := range mine {
		names = append(names, x.Name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, fmt.Errorf("there are no playlists yet")
	}
	return nil, fmt.Errorf("no playlist called %q. Playlists: %s", key, strings.Join(names, ", "))
}

func (p *Playlists) Get(profile, key string) (Playlist, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x, err := p.findLocked(profile, key)
	if err != nil {
		return Playlist{}, err
	}
	return *x, nil
}

func (p *Playlists) Create(profile, name string, tracks []string) (Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Playlist{}, fmt.Errorf("a playlist needs a name")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range p.list {
		if x.Profile == profile && norm(x.Name) == norm(name) {
			return Playlist{}, fmt.Errorf("there is already a playlist called %q", x.Name)
		}
	}
	now := time.Now().Unix()
	x := &Playlist{ID: randomHex(6), Name: name, Profile: profile, Tracks: dedupe(nil, tracks), Created: now, Updated: now}
	p.list[x.ID] = x
	return *x, p.saveLocked()
}

func dedupe(have, add []string) []string {
	seen := map[string]bool{}
	for _, t := range have {
		seen[t] = true
	}
	out := append([]string{}, have...)
	for _, t := range add {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// Edit applies one change: rename, add (tracks, skipping ones already in it), remove (positions,
// 0-based), move (from -> to), or set (the whole list, for reordering).
func (p *Playlists) Edit(profile, key, op string, name string, tracks []string, positions []int, from, to int) (Playlist, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x, err := p.findLocked(profile, key)
	if err != nil {
		return Playlist{}, err
	}
	switch op {
	case "rename":
		name = strings.TrimSpace(name)
		if name == "" {
			return Playlist{}, fmt.Errorf("a playlist needs a name")
		}
		for _, y := range p.list {
			if y != x && y.Profile == profile && norm(y.Name) == norm(name) {
				return Playlist{}, fmt.Errorf("there is already a playlist called %q", y.Name)
			}
		}
		x.Name = name
	case "add":
		x.Tracks = dedupe(x.Tracks, tracks)
	case "remove":
		drop := map[int]bool{}
		for _, i := range positions {
			drop[i] = true
		}
		var keep []string
		for i, t := range x.Tracks {
			if !drop[i] {
				keep = append(keep, t)
			}
		}
		x.Tracks = keep
	case "move":
		if from < 0 || from >= len(x.Tracks) || to < 0 || to >= len(x.Tracks) {
			return Playlist{}, fmt.Errorf("no song at that position")
		}
		t := x.Tracks[from]
		x.Tracks = append(x.Tracks[:from], x.Tracks[from+1:]...)
		x.Tracks = append(x.Tracks[:to], append([]string{t}, x.Tracks[to:]...)...)
	case "set":
		x.Tracks = dedupe(nil, tracks)
	default:
		return Playlist{}, fmt.Errorf("unknown change %q", op)
	}
	x.Updated = time.Now().Unix()
	return *x, p.saveLocked()
}

func (p *Playlists) Delete(profile, key string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x, err := p.findLocked(profile, key)
	if err != nil {
		return "", err
	}
	delete(p.list, x.ID)
	return x.Name, p.saveLocked()
}
