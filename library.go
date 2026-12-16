// Otogakure: the music library index (tags read from the files on the NAS).
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/dhowden/tag"
)

type Track struct {
	ID       string `json:"id"`
	Path     string `json:"path"`              // relative to /mnt/user: <share>/<folders>/<file>
	Profile  string `json:"profile,omitempty"` // whose music it is (the profile folder it is in)
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	AlbumArt string `json:"albumArtist,omitempty"`
	Album    string `json:"album"`
	Genre    string `json:"genre,omitempty"`
	Year     int    `json:"year,omitempty"`
	Disc     int    `json:"disc,omitempty"`
	No       int    `json:"track,omitempty"`
	Mime     string `json:"mime"`
	Art      bool   `json:"art,omitempty"`
	Size     int64  `json:"size"`
	MTime    int64  `json:"mtime"`
	Skip     string `json:"skip,omitempty"`  // why the speakers can't play it
	HiRes    bool   `json:"hires,omitempty"` // above 24-bit/48 kHz: played from a converted copy
	Secs     int    `json:"secs,omitempty"`  // length (FLAC), told to the speakers for the converted copies
	// YearInfo/GenreInfo: the year or genre came from MusicBrainz (albuminfo.go), not the file's own tags
	YearInfo  bool `json:"yearInfo,omitempty"`
	GenreInfo bool `json:"genreInfo,omitempty"`
}

type Library struct {
	mu       sync.RWMutex
	tracks   map[string]*Track
	scanning bool
	lastScan time.Time
	file     string
}

var audioMime = map[string]string{
	".mp3": "audio/mpeg", ".flac": "audio/flac", ".m4a": "audio/mp4", ".mp4": "audio/mp4", ".aac": "audio/aac",
	".ogg": "application/ogg", ".oga": "application/ogg", ".wav": "audio/wav", ".aif": "audio/aiff", ".aiff": "audio/aiff",
	".wma": "audio/x-ms-wma",
}

func newLibrary(dataDir string) *Library {
	l := &Library{tracks: map[string]*Track{}, file: filepath.Join(dataDir, "library.json")}
	if b, err := os.ReadFile(l.file); err == nil {
		var ts []*Track
		if json.Unmarshal(b, &ts) == nil {
			for _, t := range ts {
				l.tracks[t.ID] = t
			}
		}
	}
	return l
}

func trackID(rel string) string {
	h := fnv.New64a()
	h.Write([]byte(rel))
	return strconv.FormatUint(h.Sum64(), 36)
}

// Scan reads tags from new and changed files and drops removed ones. With profiles, only each
// profile's own folder under the music folder is read; other folders are left out.
func (l *Library) Scan(dirs map[string]string) error {
	l.mu.Lock()
	if l.scanning {
		l.mu.Unlock()
		return fmt.Errorf("already scanning")
	}
	l.scanning = true
	old := l.tracks
	l.mu.Unlock()
	defer func() { l.mu.Lock(); l.scanning = false; l.lastScan = time.Now(); l.mu.Unlock() }()

	found := map[string]*Track{}
	var err error
	for dir, profile := range dirs {
		if e := l.scanDir(dir, profile, old, found); e != nil {
			err = e
		}
	}
	l.mu.Lock()
	l.tracks = found
	l.mu.Unlock()
	l.save()
	return err
}

func (l *Library) scanDir(dir, profile string, old, found map[string]*Track) error {
	return filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		mime, ok := audioMime[strings.ToLower(filepath.Ext(p))]
		if !ok {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(sharesRoot, p)
		id := trackID(rel)
		if t, ok := old[id]; ok && t.Size == info.Size() && t.MTime == info.ModTime().Unix() && t.Profile == profile &&
			(t.Mime != "audio/flac" || t.Secs > 0) {
			found[id] = t
			return nil
		}
		t := readTrack(p, rel, id, mime, info)
		t.Profile = profile
		found[id] = t
		return nil
	})
}

func readTrack(p, rel, id, mime string, info os.FileInfo) *Track {
	t := &Track{ID: id, Path: rel, Mime: mime, Size: info.Size(), MTime: info.ModTime().Unix()}
	if f, err := os.Open(p); err == nil {
		if m, err := tag.ReadFrom(f); err == nil {
			t.Title, t.Artist, t.Album, t.AlbumArt, t.Genre, t.Year = m.Title(), m.Artist(), m.Album(), m.AlbumArtist(), m.Genre(), m.Year()
			t.No, _ = m.Track()
			t.Disc, _ = m.Disc()
			t.Art = m.Picture() != nil
		}
		if mime == "audio/flac" {
			f.Seek(0, io.SeekStart)
			t.Skip, t.HiRes, t.Secs = flacLimit(f)
		}
		f.Close()
	}
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	if t.Title == "" {
		t.Title = base
	}
	dir := filepath.Dir(rel)
	if t.Artist == "" {
		t.Artist = filepath.Base(filepath.Dir(dir))
		if t.Artist == "." {
			t.Artist = "Unknown artist"
		}
	}
	if t.Album == "" && dir != "." {
		t.Album = filepath.Base(dir)
	}
	if !t.Art {
		t.Art = folderArt(filepath.Dir(p)) != ""
	}
	return t
}

// flacLimit: Sonos plays FLAC up to 24-bit / 48 kHz; anything above is listed but not sent.
func flacLimit(r io.Reader) (string, bool, int) {
	var hdr [4 + 4 + 18]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil || string(hdr[:4]) != "fLaC" {
		return "", false, 0
	}
	si := hdr[8:]
	v := binary.BigEndian.Uint64(si[10:18])
	rate := v >> 44
	bits := (v>>36)&0x1f + 1
	secs := 0
	if rate > 0 {
		secs = int((v & 0xfffffffff) / rate)
	}
	if rate > 48000 || bits > 24 {
		if _, _, err := targetRate(uint32(rate)); err != nil {
			return fmt.Sprintf("%d-bit/%g kHz can't be converted for Sonos", bits, float64(rate)/1000), false, secs
		}
		return "", true, secs
	}
	return "", false, secs
}

func folderArt(dir string) string {
	for _, n := range []string{"cover.jpg", "folder.jpg", "cover.png", "folder.png", "front.jpg", "album.jpg", "Cover.jpg", "Folder.jpg"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return filepath.Join(dir, n)
		}
	}
	return ""
}

func (l *Library) save() {
	l.mu.RLock()
	ts := make([]*Track, 0, len(l.tracks))
	for _, t := range l.tracks {
		ts = append(ts, t)
	}
	l.mu.RUnlock()
	b, _ := json.Marshal(ts)
	os.MkdirAll(filepath.Dir(l.file), 0755)
	tmp := l.file + ".tmp"
	if os.WriteFile(tmp, b, 0644) == nil {
		os.Rename(tmp, l.file)
	}
}

func (l *Library) Get(id string) *Track {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.tracks[id]
}

func (l *Library) All() []*Track {
	l.mu.RLock()
	out := make([]*Track, 0, len(l.tracks))
	for _, t := range l.tracks {
		out = append(out, t)
	}
	l.mu.RUnlock()
	sortTracks(out)
	return out
}

// View is the music one profile sees ("" = all of it).
type View struct {
	l       *Library
	profile string
}

func (l *Library) View(profile string) View { return View{l, profile} }

func (v View) All() []*Track {
	all := v.l.All()
	if v.profile == "" {
		return all
	}
	out := all[:0:0]
	for _, t := range all {
		if t.Profile == v.profile {
			out = append(out, t)
		}
	}
	return out
}

func sortTracks(ts []*Track) {
	sort.SliceStable(ts, func(i, j int) bool {
		a, b := ts[i], ts[j]
		if aa, bb := albumArtist(a), albumArtist(b); aa != bb {
			return strings.ToLower(aa) < strings.ToLower(bb)
		}
		if a.Album != b.Album {
			return strings.ToLower(a.Album) < strings.ToLower(b.Album)
		}
		if a.Disc != b.Disc {
			return a.Disc < b.Disc
		}
		if a.No != b.No {
			return a.No < b.No
		}
		return a.Path < b.Path
	})
}

func albumArtist(t *Track) string {
	if t.AlbumArt != "" {
		return t.AlbumArt
	}
	return t.Artist
}

// norm: lower case, letters and digits only, "&" as "and", for forgiving matching of spoken names.
func norm(s string) string {
	s = strings.ReplaceAll(strings.ToLower(s), "&", " and ")
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

type Album struct {
	Name   string   `json:"name"`
	Artist string   `json:"artist"`
	Year   int      `json:"year,omitempty"`
	Art    string   `json:"art,omitempty"` // track id whose art stands for the album
	Tracks []*Track `json:"tracks,omitempty"`
}

func (l View) Albums() []*Album {
	by := map[string]*Album{}
	var order []string
	for _, t := range l.All() {
		k := strings.ToLower(albumArtist(t) + "\x00" + t.Album)
		a, ok := by[k]
		if !ok {
			a = &Album{Name: t.Album, Artist: albumArtist(t), Year: t.Year}
			by[k] = a
			order = append(order, k)
		}
		if a.Art == "" && t.Art {
			a.Art = t.ID
		}
		a.Tracks = append(a.Tracks, t)
	}
	out := make([]*Album, 0, len(order))
	for _, k := range order {
		out = append(out, by[k])
	}
	return out
}

// Artists: each artist with their track count (credited artists, split on ", " and " & " too).
func (l View) Artists() map[string]int {
	out := map[string]int{}
	for _, t := range l.All() {
		out[albumArtist(t)]++
	}
	return out
}

type Hit struct {
	Kind   string   `json:"kind"` // artist, album, song
	Name   string   `json:"name"`
	Artist string   `json:"artist,omitempty"`
	Score  int      `json:"score"`
	Tracks []*Track `json:"-"`
}

// Search finds artists, albums and songs matching a spoken or typed query, best first.
func (l View) Search(q string, kind string) []Hit {
	nq := norm(q)
	if nq == "" {
		return nil
	}
	words := strings.Fields(nq)
	score := func(s string) int {
		ns := norm(s)
		switch {
		case ns == nq:
			return 100
		case strings.HasPrefix(ns, nq):
			return 80
		case strings.Contains(ns, nq):
			return 60
		}
		n := 0
		for _, w := range words {
			if strings.Contains(ns, w) {
				n++
			}
		}
		if n == len(words) {
			return 40
		}
		return 0
	}
	var hits []Hit
	if kind == "" || kind == "any" || kind == "artist" {
		artists := map[string][]*Track{}
		for _, t := range l.All() {
			for _, a := range splitArtists(t.Artist, albumArtist(t)) {
				artists[a] = append(artists[a], t)
			}
		}
		for a, ts := range artists {
			if s := score(a); s > 0 {
				hits = append(hits, Hit{Kind: "artist", Name: a, Score: s + 3, Tracks: ts})
			}
		}
	}
	if kind == "" || kind == "any" || kind == "album" {
		for _, a := range l.Albums() {
			s := score(a.Name)
			if s2 := score(a.Artist + " " + a.Name); s2 > s {
				s = s2
			}
			if s > 0 {
				hits = append(hits, Hit{Kind: "album", Name: a.Name, Artist: a.Artist, Score: s + 2, Tracks: a.Tracks})
			}
		}
	}
	if kind == "" || kind == "any" || kind == "song" {
		for _, t := range l.All() {
			s := score(t.Title)
			if s2 := score(t.Title + " " + t.Artist); s2 > s {
				s = s2
			}
			if s > 0 {
				hits = append(hits, Hit{Kind: "song", Name: t.Title, Artist: t.Artist, Score: s, Tracks: []*Track{t}})
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	return hits
}

func splitArtists(names ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		for _, p := range strings.FieldsFunc(n, func(r rune) bool { return r == ',' || r == ';' || r == '&' || r == '/' }) {
			p = strings.TrimSpace(p)
			if p != "" && !seen[strings.ToLower(p)] {
				seen[strings.ToLower(p)] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// sonosURI: the file as the speakers reach it on the SMB share (/mnt/user/<share>/... is \\nas\<share>\...).
func sonosURI(c Config, t *Track) string {
	if t.HiRes {
		return "http://" + c.ShareHost + ":" + c.ArtPort + "/stream/" + t.ID + ".flac"
	}
	parts := strings.Split(filepath.ToSlash(t.Path), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "x-file-cifs://" + c.ShareHost + "/" + strings.Join(parts, "/")
}

func (t *Track) File() string { return filepath.Join(sharesRoot, t.Path) }
