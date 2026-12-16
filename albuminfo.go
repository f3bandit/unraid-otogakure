// Otogakure: release years and genres for albums whose files don't carry them, looked up on MusicBrainz
// (musicbrainz.org, open data, no key). Kept in Otogakure's own data only: the music files are never changed.
// A song's own tags always win. Only confident matches are used (album title, artist and track count agree);
// anything unsure is left blank, and a wrong match can be fixed on the album's page.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type AlbumInfo struct {
	Group   string    `json:"group,omitempty"` // MusicBrainz release group id
	Year    int       `json:"year,omitempty"`
	Genres  []string  `json:"genres,omitempty"`
	Status  string    `json:"status"`           // found, none (no confident match), error
	Manual  bool      `json:"manual,omitempty"` // set or cleared by hand: never looked up again
	Checked time.Time `json:"checked"`
}

type albumInfos struct {
	mu   sync.Mutex
	m    map[string]*AlbumInfo
	file string
}

var (
	infos     *albumInfos
	enriching atomic.Bool
	mbMu      sync.Mutex
	mbLast    time.Time
	mbClient  = &http.Client{Timeout: 20 * time.Second}
)

func loadAlbumInfos(dataDir string) *albumInfos {
	a := &albumInfos{m: map[string]*AlbumInfo{}, file: filepath.Join(dataDir, "albuminfo.json")}
	if b, err := os.ReadFile(a.file); err == nil {
		json.Unmarshal(b, &a.m)
	}
	return a
}

func (a *albumInfos) get(k string) (*AlbumInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	x, ok := a.m[k]
	if !ok {
		return nil, false
	}
	c := *x
	return &c, true
}

func (a *albumInfos) set(k string, x *AlbumInfo) {
	a.mu.Lock()
	a.m[k] = x
	b, _ := json.MarshalIndent(a.m, "", " ")
	a.mu.Unlock()
	if err := os.WriteFile(a.file+".tmp", b, 0644); err == nil {
		os.Rename(a.file+".tmp", a.file)
	}
}

func albumKey(artist, album string) string { return norm(artist) + "\x00" + norm(album) }

// applyInfo puts the looked-up years and genres on songs whose own tags have none.
func (l *Library) applyInfo() {
	if infos == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, t := range l.tracks {
		if t.Album == "" {
			continue
		}
		x, ok := infos.get(albumKey(albumArtist(t), t.Album))
		found := ok && x.Status == "found"
		if t.Year == 0 || t.YearInfo {
			t.Year, t.YearInfo = 0, false
			if found && x.Year > 0 {
				t.Year, t.YearInfo = x.Year, true
			}
		}
		if t.Genre == "" || t.GenreInfo {
			t.Genre, t.GenreInfo = "", false
			if found && len(x.Genres) > 0 {
				t.Genre, t.GenreInfo = strings.Join(x.Genres, ", "), true
			}
		}
	}
}

// enrich looks up the albums that haven't been looked up yet (one request a second, as MusicBrainz asks).
func (a *App) enrich() {
	if infos == nil || !enriching.CompareAndSwap(false, true) {
		return
	}
	defer enriching.Store(false)
	type alb struct {
		artist, album string
		tracks        int
		needs         bool
	}
	albs := map[string]*alb{}
	for _, t := range a.lib.All() {
		if t.Album == "" {
			continue
		}
		k := albumKey(albumArtist(t), t.Album)
		x := albs[k]
		if x == nil {
			x = &alb{artist: albumArtist(t), album: t.Album}
			albs[k] = x
		}
		x.tracks++
		if t.Year == 0 || t.Genre == "" || t.YearInfo || t.GenreInfo {
			x.needs = true
		}
	}
	n := 0
	for k, x := range albs {
		if !x.needs {
			continue
		}
		if old, ok := infos.get(k); ok && (old.Manual || old.Status == "found" ||
			(old.Status == "none" && time.Since(old.Checked) < 30*24*time.Hour) ||
			(old.Status == "error" && time.Since(old.Checked) < 30*time.Minute)) {
			continue
		}
		info := lookupAlbum(x.artist, x.album, x.tracks)
		infos.set(k, info)
		if info.Status == "found" {
			n++
		}
	}
	a.lib.applyInfo()
	a.lib.save()
	if n > 0 {
		logf("album info: found years and genres for %d albums on MusicBrainz", n)
	}
}

// mbGet asks MusicBrainz, at most one request every 1.5 seconds; when it says it's busy (503), it waits longer
// and tries again.
func mbGet(path string, v any) error {
	var err error
	for try := 0; try < 5; try++ {
		mbMu.Lock()
		gap := 1500 * time.Millisecond << try // 1.5 s, then 3, 6, 12, 24 s after a busy answer
		if d := time.Until(mbLast.Add(gap)); d > 0 {
			time.Sleep(d)
		}
		mbLast = time.Now()
		mbMu.Unlock()
		var busy bool
		busy, err = mbOnce(path, v)
		if !busy {
			return err
		}
	}
	return err
}

func mbOnce(path string, v any) (busy bool, err error) {
	req, _ := http.NewRequest("GET", "https://musicbrainz.org/ws/2/"+path, nil)
	req.Header.Set("User-Agent", "Otogakure/"+version+" ( https://github.com/f3bandit )")
	req.Header.Set("Accept", "application/json")
	resp, err := mbClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 503 || resp.StatusCode == 429 {
		return true, fmt.Errorf("musicbrainz is busy (%s)", resp.Status)
	}
	if resp.StatusCode != 200 {
		return false, fmt.Errorf("musicbrainz: %s", resp.Status)
	}
	return false, json.NewDecoder(resp.Body).Decode(v)
}

var luceneSpecial = regexp.MustCompile(`([+\-&|!(){}\[\]^"~*?:\\/])`)

func lq(s string) string { return `"` + luceneSpecial.ReplaceAllString(s, `\$1`) + `"` }

// bare: a title without bracketed edition notes, for comparing ("Hysteria (Deluxe)" = "Hysteria").
var reBrackets = regexp.MustCompile(`\s*[\(\[][^\)\]]*[\)\]]`)

func bare(s string) string { return norm(reBrackets.ReplaceAllString(s, "")) }

type mbRelease struct {
	Title        string `json:"title"`
	Score        int    `json:"score"`
	TrackCount   int    `json:"track-count"`
	ArtistCredit []struct {
		Name string `json:"name"`
	} `json:"artist-credit"`
	ReleaseGroup struct {
		ID          string `json:"id"`
		PrimaryType string `json:"primary-type"`
	} `json:"release-group"`
}

func lookupAlbum(artist, album string, tracks int) *AlbumInfo {
	info := &AlbumInfo{Status: "none", Checked: time.Now()}
	try := func(q string, needType bool) (string, error) {
		var res struct {
			Releases []mbRelease `json:"releases"`
		}
		if err := mbGet("release/?fmt=json&limit=10&query="+url.QueryEscape(q), &res); err != nil {
			return "", err
		}
		for _, r := range res.Releases {
			credit := ""
			for _, c := range r.ArtistCredit {
				credit += c.Name + " "
			}
			if r.Score < 85 || bare(r.Title) != bare(album) || !strings.Contains(norm(credit), norm(firstArtist(artist))) {
				continue
			}
			if needType && !typeFits(r.ReleaseGroup.PrimaryType, tracks) {
				continue
			}
			return r.ReleaseGroup.ID, nil
		}
		return "", nil
	}
	base := "release:" + lq(reBrackets.ReplaceAllString(album, "")) + " AND artist:" + lq(firstArtist(artist))
	group, err := try(base+" AND tracks:"+strconv.Itoa(tracks), false)
	if err == nil && group == "" {
		group, err = try(base, true)
	}
	if err != nil {
		info.Status = "error"
		logf("album info %s - %s: %v", artist, album, err)
		return info
	}
	if group == "" {
		return info
	}
	if err := fillGroup(info, group); err != nil {
		info.Status = "error"
		logf("album info %s - %s: %v", artist, album, err)
	}
	return info
}

// fillGroup reads a release group's first release year and its main genres.
func fillGroup(info *AlbumInfo, group string) error {
	var g struct {
		Date   string `json:"first-release-date"`
		Genres []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"genres"`
	}
	if err := mbGet("release-group/"+url.PathEscape(group)+"?fmt=json&inc=genres", &g); err != nil {
		return err
	}
	info.Group, info.Status = group, "found"
	if len(g.Date) >= 4 {
		info.Year, _ = strconv.Atoi(g.Date[:4])
	}
	sort.SliceStable(g.Genres, func(i, j int) bool { return g.Genres[i].Count > g.Genres[j].Count })
	for _, x := range g.Genres {
		if x.Count > 0 && len(info.Genres) < 3 {
			info.Genres = append(info.Genres, x.Name)
		}
	}
	return nil
}

// typeFits: without a track-count match, the release type must fit the number of songs.
func typeFits(t string, tracks int) bool {
	switch strings.ToLower(t) {
	case "album":
		return tracks >= 6
	case "ep":
		return tracks >= 2 && tracks <= 8
	case "single":
		return tracks <= 4
	}
	return false
}

func firstArtist(s string) string {
	if i := strings.IndexAny(s, ",;&/"); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

var reGroupID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// albumInfoAPI: GET ?artist=&album= shows an album's match; POST {artist, album, link} fixes it:
// link is a MusicBrainz release-group link (or id), "none" for no match, or "" to look it up again.
func (a *App) albumInfoAPI(w http.ResponseWriter, r *http.Request) {
	var q struct{ Artist, Album, Link string }
	if r.Method == "POST" {
		json.NewDecoder(r.Body).Decode(&q)
	} else {
		q.Artist, q.Album = r.URL.Query().Get("artist"), r.URL.Query().Get("album")
	}
	if q.Album == "" {
		fail(w, fmt.Errorf("which album?"))
		return
	}
	k := albumKey(q.Artist, q.Album)
	if r.Method == "POST" {
		switch link := strings.TrimSpace(q.Link); {
		case link == "none":
			infos.set(k, &AlbumInfo{Status: "none", Manual: true, Checked: time.Now()})
		case link == "":
			n := 0
			for _, t := range a.lib.All() {
				if albumKey(albumArtist(t), t.Album) == k {
					n++
				}
			}
			infos.set(k, lookupAlbum(q.Artist, q.Album, n))
		default:
			id := reGroupID.FindString(strings.ToLower(link))
			if id == "" || (strings.Contains(link, "/") && !strings.Contains(link, "release-group")) {
				fail(w, fmt.Errorf("paste a MusicBrainz release-group link (musicbrainz.org/release-group/...)"))
				return
			}
			info := &AlbumInfo{Manual: true, Checked: time.Now()}
			if err := fillGroup(info, id); err != nil {
				fail(w, err)
				return
			}
			infos.set(k, info)
		}
		a.lib.applyInfo()
		a.lib.save()
	}
	x, ok := infos.get(k)
	if !ok {
		x = &AlbumInfo{Status: "pending"}
	}
	writeJSON(w, 200, x)
}
