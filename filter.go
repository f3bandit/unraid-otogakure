// Otogakure: searching the library by text, artist, album, genre, year and year range.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

type Filter struct {
	Query    string // words found in the title, artist or album
	Artist   string
	Album    string
	Genre    string
	YearFrom int // 0 = no lower limit
	YearTo   int // 0 = no upper limit
}

func (f Filter) empty() bool {
	return f.Query == "" && f.Artist == "" && f.Album == "" && f.Genre == "" && f.YearFrom == 0 && f.YearTo == 0
}

// matchName: forgiving match of a spoken/typed name against a tag value (word-wise containment).
func matchName(want, have string) bool {
	w, h := norm(want), norm(have)
	if w == "" {
		return true
	}
	if strings.Contains(h, w) {
		return true
	}
	for _, x := range strings.Fields(w) {
		if !strings.Contains(h, x) {
			return false
		}
	}
	return true
}

// Filter returns the songs matching every given condition, in library order.
func (l View) Filter(f Filter) []*Track {
	var out []*Track
	for _, t := range l.All() {
		if f.Artist != "" && !matchName(f.Artist, t.Artist) && !matchName(f.Artist, t.AlbumArt) {
			continue
		}
		if f.Album != "" && !matchName(f.Album, t.Album) {
			continue
		}
		if f.Genre != "" && !matchGenre(f.Genre, t.Genre) {
			continue
		}
		if f.YearFrom != 0 && (t.Year == 0 || t.Year < f.YearFrom) {
			continue
		}
		if f.YearTo != 0 && (t.Year == 0 || t.Year > f.YearTo) {
			continue
		}
		if f.Query != "" && !matchName(f.Query, t.Title+" "+t.Artist+" "+t.AlbumArt+" "+t.Album) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// genres in tags are often lists ("Rock; Pop Punk") or close variants ("Hip-Hop" / "hip hop").
func matchGenre(want, have string) bool {
	w := strings.ReplaceAll(norm(want), " ", "")
	for _, g := range splitGenres(have) {
		if strings.Contains(strings.ReplaceAll(norm(g), " ", ""), w) {
			return true
		}
	}
	return false
}

func splitGenres(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == ',' || r == '/' || r == '|' || r == '\x00' })
}

// Genres: each genre and how many songs carry it.
func (l View) Genres() map[string]int {
	out := map[string]int{}
	for _, t := range l.All() {
		for _, g := range splitGenres(t.Genre) {
			if g = strings.TrimSpace(g); g != "" {
				out[g]++
			}
		}
	}
	return out
}

func (l View) Years() map[int]int {
	out := map[int]int{}
	for _, t := range l.All() {
		if t.Year > 0 {
			out[t.Year]++
		}
	}
	return out
}

func filterFromQuery(r *http.Request) Filter {
	q := r.URL.Query()
	f := Filter{Query: q.Get("q"), Artist: q.Get("artist"), Album: q.Get("album"), Genre: q.Get("genre")}
	f.YearFrom, _ = strconv.Atoi(q.Get("from"))
	f.YearTo, _ = strconv.Atoi(q.Get("to"))
	if y, err := strconv.Atoi(q.Get("year")); err == nil {
		f.YearFrom, f.YearTo = y, y
	}
	return f
}

func (a *App) browse(w http.ResponseWriter, r *http.Request) {
	v, ok := a.view(w, r)
	if !ok {
		return
	}
	f := filterFromQuery(r)
	res := v.Filter(f)
	if res == nil {
		res = []*Track{}
	}
	writeJSON(w, 200, res)
}

func (a *App) facets(w http.ResponseWriter, r *http.Request) {
	type kv struct {
		Name  string `json:"name"`
		Songs int    `json:"songs"`
	}
	v, ok := a.view(w, r)
	if !ok {
		return
	}
	genres := []kv{}
	for g, n := range v.Genres() {
		genres = append(genres, kv{g, n})
	}
	sort.Slice(genres, func(i, j int) bool { return strings.ToLower(genres[i].Name) < strings.ToLower(genres[j].Name) })
	var years []int
	for y := range v.Years() {
		years = append(years, y)
	}
	sort.Ints(years)
	writeJSON(w, 200, map[string]any{"genres": genres, "years": years})
}

// filterArgs: the filter fields the voice tools take.
func filterArgs(args map[string]any) Filter {
	f := Filter{Artist: argStr(args, "artist"), Album: argStr(args, "album"), Genre: argStr(args, "genre")}
	num := func(k string) int {
		switch v := args[k].(type) {
		case float64:
			return int(v)
		case string:
			n, _ := strconv.Atoi(v)
			return n
		}
		return 0
	}
	f.YearFrom, f.YearTo = num("year_from"), num("year_to")
	if y := num("year"); y != 0 {
		f.YearFrom, f.YearTo = y, y
	}
	return f
}

// filterProps: the filter parameters added to the tools that find music.
var filterProps = map[string]any{
	"artist":    map[string]any{"type": "string", "description": "only songs by this artist"},
	"album":     map[string]any{"type": "string", "description": "only songs from this album"},
	"genre":     map[string]any{"type": "string", "description": "only songs of this genre, e.g. rock"},
	"year":      map[string]any{"type": "integer", "description": "only songs from this year"},
	"year_from": map[string]any{"type": "integer", "description": "only songs from this year or later (e.g. 2000 for the 2000s)"},
	"year_to":   map[string]any{"type": "integer", "description": "only songs from this year or earlier (e.g. 2009 for the 2000s)"},
}

// findTracks: the music a tool call names. With a query and no filters: the best search hit
// (an artist, album or song). With filters: every song matching them (and the query as words).
func (a *App) findTracks(v View, args map[string]any) ([]*Track, string, error) {
	f := filterArgs(args)
	q := argStr(args, "query")
	if f.empty() {
		switch strings.ToLower(strings.TrimSpace(q)) {
		case "music", "some music", "everything", "anything", "something", "all", "all music", "my music":
			ts := v.All()
			if len(ts) == 0 {
				return nil, "", errorf("there's no music in this profile yet")
			}
			return ts, "all the music", nil
		}
		if q == "" {
			return nil, "", errorf("say what to find: a name, or an artist, album, genre or year")
		}
		return a.pickTracks(v, args)
	}
	f.Query = q
	ts := v.Filter(f)
	if len(ts) == 0 {
		return nil, "", errorf("no songs on the NAS match %s", describeFilter(f))
	}
	return ts, describeFilter(f), nil
}

func errorf(format string, a ...any) error { return fmt.Errorf(format, a...) }

// withFilters adds the filter parameters to a tool's parameter schema.
func withFilters(t Tool) Tool {
	props := t.Parameters["properties"].(map[string]any)
	for k, v := range filterProps {
		props[k] = v
	}
	if req, ok := t.Parameters["required"].([]string); ok {
		var keep []string
		for _, r := range req {
			if r != "query" { // with filters, a name isn't needed
				keep = append(keep, r)
			}
		}
		if len(keep) == 0 {
			delete(t.Parameters, "required")
		} else {
			t.Parameters["required"] = keep
		}
	}
	return t
}

var profileProp = map[string]any{"type": "string", "description": "whose music: a profile name (see list_profiles). If the user hasn't said and it isn't known from where they are, ask them which profile."}

// setupTools gives the music tools their profile and filter options (run once, after every file's tools are listed).
func setupTools() {
	tools = append(tools, Tool{"list_profiles", "List the music profiles (each person's own music and playlists).", obj(map[string]any{})})
	for _, t := range tools {
		if !toolsWithoutMusic[t.Name] {
			t.Parameters["properties"].(map[string]any)["profile"] = profileProp
		}
	}
	for i, t := range tools {
		switch t.Name {
		case "play_music", "search_music", "create_playlist", "add_to_playlist":
			tools[i] = withFilters(t)
		}
	}
}

func describeFilter(f Filter) string {
	var p []string
	if f.Genre != "" {
		p = append(p, f.Genre)
	}
	p = append(p, "songs")
	if f.Query != "" {
		p = append(p, "matching \""+f.Query+"\"")
	}
	if f.Artist != "" {
		p = append(p, "by "+f.Artist)
	}
	if f.Album != "" {
		p = append(p, "from the album "+f.Album)
	}
	switch {
	case f.YearFrom != 0 && f.YearFrom == f.YearTo:
		p = append(p, "from "+strconv.Itoa(f.YearFrom))
	case f.YearFrom != 0 && f.YearTo != 0:
		p = append(p, "from "+strconv.Itoa(f.YearFrom)+" to "+strconv.Itoa(f.YearTo))
	case f.YearFrom != 0:
		p = append(p, "from "+strconv.Itoa(f.YearFrom)+" on")
	case f.YearTo != 0:
		p = append(p, "up to "+strconv.Itoa(f.YearTo))
	}
	return strings.Join(p, " ")
}
