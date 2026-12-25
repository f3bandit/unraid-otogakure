// Otogakure: the web page's API and the tools the voice LLM uses (through Sharingan).
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dhowden/tag"
)

type App struct {
	sonos *Sonos
	lib   *Library
	pl    *Playlists
	share string // music library status
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	writeJSON(w, 400, map[string]string{"error": err.Error()})
}

// ---- sign-in -------------------------------------------------------------------------------

var sessionKey = randomHex(16) // new on every start: a restart signs everyone out

func sessionValue(c Config) string { return hashPass(sessionKey + c.WebPassHash) }

func (a *App) authed(r *http.Request) bool {
	c := getCfg()
	// Unraid's own settings page talks to it from the NAS itself
	if host, _, _ := strings.Cut(r.RemoteAddr, ":"); host == "127.0.0.1" {
		return true
	}
	if tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); c.APIToken != "" && tok != "" &&
		subtle.ConstantTimeCompare([]byte(tok), []byte(c.APIToken)) == 1 {
		return true
	}
	if c.WebPassHash == "" {
		return c.APIToken == "" || !strings.HasPrefix(r.URL.Path, "/api/tools") || r.Header.Get("Sec-Fetch-Site") == "same-origin"
	}
	ck, err := r.Cookie("oto")
	return err == nil && subtle.ConstantTimeCompare([]byte(ck.Value), []byte(sessionValue(c))) == 1
}

func (a *App) guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.authed(r) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, 401, map[string]string{"error": "sign in first"})
			} else {
				http.Redirect(w, r, "/login", http.StatusFound)
			}
			return
		}
		h(w, r)
	}
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	c := getCfg()
	if r.Method == "POST" {
		if c.WebPassHash == "" || subtle.ConstantTimeCompare([]byte(hashPass(r.FormValue("password"))), []byte(c.WebPassHash)) == 1 {
			http.SetCookie(w, &http.Cookie{Name: "oto", Value: sessionValue(c), Path: "/", HttpOnly: true, SameSite: http.SameSiteNoneMode, Secure: true, Partitioned: true, MaxAge: 86400 * 30})
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		time.Sleep(time.Second)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, loginPage)
}

// ---- profiles ------------------------------------------------------------------------------

// checkProfile: a known profile name (case-insensitive), or an error that lists them.
func checkProfile(name string) (string, error) {
	names := profStore.Names()
	if len(names) == 0 {
		return "", nil
	}
	for _, p := range names {
		if strings.EqualFold(p, strings.TrimSpace(name)) {
			return p, nil
		}
	}
	if strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("which profile? %s", strings.Join(names, " or "))
	}
	return "", fmt.Errorf("no profile called %q; profiles: %s", name, strings.Join(names, ", "))
}

// reqProfile: the profile a web page request is for (?profile=, else the page's cookie).
func reqProfile(r *http.Request) (string, error) {
	p := r.URL.Query().Get("profile")
	if p == "" {
		if ck, err := r.Cookie("otoProfile"); err == nil {
			p = ck.Value
		}
	}
	return checkProfile(p)
}

func (a *App) view(w http.ResponseWriter, r *http.Request) (View, bool) {
	p, err := reqProfile(r)
	if err != nil {
		writeJSON(w, 409, map[string]any{"error": err.Error(), "profiles": profStore.Names()})
		return View{}, false
	}
	return a.lib.View(p), true
}

// ---- library and playback ------------------------------------------------------------------

func (a *App) room(r *http.Request, name string) (Room, error) {
	if name == "" {
		name = r.URL.Query().Get("room")
	}
	return a.sonos.Room(name)
}

func (a *App) status(w http.ResponseWriter, r *http.Request) {
	c := getCfg()
	a.lib.mu.RLock()
	n, scanning, last := len(a.lib.tracks), a.lib.scanning, a.lib.lastScan
	a.lib.mu.RUnlock()
	counts := map[string]int{}
	for _, t := range a.lib.All() {
		counts[t.Profile]++
	}
	writeJSON(w, 200, map[string]any{"rooms": a.sonos.Rooms(), "tracks": n, "scanning": scanning, "lastScan": last,
		"share": a.share, "musicPath": c.MusicPath, "profiles": profStore.List(), "profileTracks": counts,
		"art": a.artStatus()})
}

func (a *App) albums(w http.ResponseWriter, r *http.Request) {
	type out struct {
		Name, Artist, Art string
		Year, Tracks      int
	}
	v, ok := a.view(w, r)
	if !ok {
		return
	}
	res := []out{}
	for _, al := range v.Albums() {
		res = append(res, out{al.Name, al.Artist, al.Art, al.Year, len(al.Tracks)})
	}
	writeJSON(w, 200, res)
}

func (a *App) artists(w http.ResponseWriter, r *http.Request) {
	v, ok := a.view(w, r)
	if !ok {
		return
	}
	m := v.Artists()
	type out struct {
		Name   string `json:"name"`
		Tracks int    `json:"tracks"`
	}
	var res []out
	for k, v := range m {
		res = append(res, out{k, v})
	}
	sort.Slice(res, func(i, j int) bool { return strings.ToLower(res[i].Name) < strings.ToLower(res[j].Name) })
	writeJSON(w, 200, res)
}

func (a *App) tracks(w http.ResponseWriter, r *http.Request) {
	v, ok := a.view(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	res := []*Track{}
	for _, t := range v.All() {
		if al := q.Get("album"); al != "" && !strings.EqualFold(t.Album, al) {
			continue
		}
		if ar := q.Get("artist"); ar != "" && !strings.EqualFold(albumArtist(t), ar) {
			continue
		}
		res = append(res, t)
	}
	writeJSON(w, 200, res)
}

func (a *App) search(w http.ResponseWriter, r *http.Request) {
	v, ok := a.view(w, r)
	if !ok {
		return
	}
	hits := v.Search(r.URL.Query().Get("q"), r.URL.Query().Get("kind"))
	if len(hits) > 50 {
		hits = hits[:50]
	}
	type out struct {
		Hit
		IDs []string `json:"ids"`
	}
	var res []out
	for _, h := range hits {
		o := out{Hit: h}
		for _, t := range h.Tracks {
			o.IDs = append(o.IDs, t.ID)
		}
		res = append(res, o)
	}
	writeJSON(w, 200, res)
}

type playReq struct {
	Room    string   `json:"room"`
	IDs     []string `json:"ids"`
	Mode    string   `json:"mode"` // now (replace queue), next, add
	Shuffle bool     `json:"shuffle"`
}

func (a *App) play(w http.ResponseWriter, r *http.Request) {
	var p playReq
	json.NewDecoder(r.Body).Decode(&p)
	room, err := a.room(r, p.Room)
	if err != nil {
		fail(w, err)
		return
	}
	var ts []*Track
	for _, id := range p.IDs {
		if t := a.lib.Get(id); t != nil {
			ts = append(ts, t)
		}
	}
	c := getCfg()
	switch p.Mode {
	case "next", "add":
		_, err = a.sonos.Queue(c, room, ts, p.Mode == "next")
	default:
		err = a.sonos.PlayNow(c, room, ts, p.Shuffle)
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, a.sonos.Now(room))
}

type ctlReq struct {
	Room    string `json:"room"`
	Action  string `json:"action"`
	Value   int    `json:"value"`
	Shuffle string `json:"shuffle"`
	Repeat  string `json:"repeat"`
}

func (a *App) control(w http.ResponseWriter, r *http.Request) {
	var p ctlReq
	json.NewDecoder(r.Body).Decode(&p)
	room, err := a.room(r, p.Room)
	if err != nil {
		fail(w, err)
		return
	}
	s := a.sonos
	switch p.Action {
	case "pause":
		err = s.Pause(room)
	case "resume", "play":
		err = s.Resume(room)
	case "next":
		err = s.Next(room)
	case "previous":
		err = s.Previous(room)
	case "stop":
		err = s.Stop(room)
	case "clear":
		err = s.ClearQueue(room)
	case "volume":
		err = s.SetVolume(room, p.Value)
	case "mute":
		err = s.SetMute(room, p.Value != 0)
	case "mode":
		err = s.SetMode(room, p.Shuffle, p.Repeat)
	case "seek":
		err = s.SeekTime(room, p.Value)
	case "track":
		err = s.SeekTrack(room, p.Value)
	case "remove":
		err = s.RemoveFromQueue(room, p.Value)
	default:
		err = fmt.Errorf("unknown action %q", p.Action)
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, s.Now(room))
}

// now: what plays in a room. With ?since=<rev> (the "rev" of an earlier answer) and ?wait=<seconds> (at most 30) it
// answers only once something changed, or when the wait is over: an app (an Echo Show's music page) hears a pause, a
// new song, the volume or a seek at once without asking every second itself. "rev" changes with everything but the
// position moving on as it plays; a seek, or the position jumping, changes it too.
func (a *App) now(w http.ResponseWriter, r *http.Request) {
	room, err := a.room(r, "")
	if err != nil {
		fail(w, err)
		return
	}
	q := r.URL.Query()
	since := q.Get("since")
	wait, _ := strconv.Atoi(q.Get("wait"))
	if wait > 30 {
		wait = 30
	}
	n := a.sonos.Now(room)
	n.Rev = nowRev(n)
	end := time.Now().Add(time.Duration(wait) * time.Second)
	for since != "" && n.Rev == since && time.Now().Before(end) {
		select {
		case <-r.Context().Done(): // the app went away
			return
		case <-time.After(time.Second):
		}
		n = a.sonos.Now(room)
		n.Rev = nowRev(n)
	}
	writeJSON(w, 200, n)
}

// nowRev: a short word for what NowPlaying says, but its position as it moves on: the position counts only as where
// it would have been, so a seek or a song restarting changes it (a jump of more than 3 s from the time gone by).
func nowRev(n NowPlaying) string {
	start := 0 // where the song started, in seconds of the clock (playing), or the position itself (paused, stopped)
	if n.State == "playing" {
		start = int(time.Now().Unix()) - n.Position
	} else {
		start = n.Position
	}
	revMu.Lock()
	defer revMu.Unlock()
	if p, ok := revStart[n.Room]; ok && n.State == "playing" && abs(p-start) <= 3 {
		start = p // the same song moving on, within the clock's jitter
	}
	revStart[n.Room] = start
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s|%s|%d|%d|%d|%d|%t|%s|%s|%s|%d", n.Room, n.State, n.Title, n.Artist, n.Album, n.Art,
		n.Duration, n.Track, n.Queue, n.Volume, n.Muted, n.Shuffle, n.Repeat, n.Source, start)))
	return hex.EncodeToString(h[:6])
}

var (
	revMu    sync.Mutex
	revStart = map[string]int{}
)

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (a *App) queue(w http.ResponseWriter, r *http.Request) {
	room, err := a.room(r, "")
	if err != nil {
		fail(w, err)
		return
	}
	q, err := a.sonos.QueueList(room)
	if err != nil {
		fail(w, err)
		return
	}
	co := a.sonos.coordinator(room)
	for i := range q {
		if strings.HasPrefix(q[i].Art, "/") {
			q[i].Art = "http://" + co.Host + ":1400" + q[i].Art
		}
	}
	writeJSON(w, 200, q)
}

func (a *App) rescan(w http.ResponseWriter, r *http.Request) {
	go a.refresh(true)
	writeJSON(w, 200, map[string]string{"status": "scanning"})
}

// refresh: index the music, make sure the folder is in the Sonos library, and ask the speakers
// to re-index when the files changed.
func (a *App) refresh(reindex bool) {
	c := getCfg()
	before := a.lib.signature()
	rs := roots(c)
	if err := a.lib.Scan(rs); err != nil {
		logf("scan: %v", err)
	}
	a.lib.applyInfo()
	go a.prepareHiRes()
	go a.enrich()
	go a.cacheArt()
	var sts []string
	failed := false
	for folder := range rs {
		st, err := a.sonos.ensureShare(c, folder)
		if err != nil {
			st, failed = "not added: "+err.Error(), true
			logf("music library %s: %v", folder, err)
		}
		sts = append(sts, shareURIPath(c, folder)+": "+st)
	}
	sort.Strings(sts)
	a.share = strings.Join(sts, "; ")
	if failed {
		return
	}
	if reindex || (before != "" && before != a.lib.signature()) {
		if err := a.sonos.reindex(); err != nil {
			logf("re-index: %v", err)
		}
	}
}

// art serves a track's cover (embedded, or the album folder's cover file), from the cache of ready-made covers
// (artcache.go). The speakers and the Echo Shows fetch it.
func (a *App) art(w http.ResponseWriter, r *http.Request) {
	t := a.lib.Get(strings.TrimPrefix(r.URL.Path, "/art/"))
	if t == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "max-age=86400")
	if p := artCached(t); p != "" {
		w.Header().Set("Content-Type", "image/jpeg")
		http.ServeFile(w, r, p)
		return
	}
	// a picture the cache couldn't read: as it is stored
	full := t.File()
	if f, err := os.Open(full); err == nil {
		m, err := tag.ReadFrom(f)
		f.Close()
		if err == nil && m.Picture() != nil {
			w.Header().Set("Content-Type", m.Picture().MIMEType)
			w.Write(m.Picture().Data)
			return
		}
	}
	if p := folderArt(filepath.Dir(full)); p != "" {
		http.ServeFile(w, r, p)
		return
	}
	http.NotFound(w, r)
}

// ---- tools for the voice LLM ---------------------------------------------------------------

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

func obj(props map[string]any, req ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(req) > 0 {
		m["required"] = req
	}
	return m
}

var roomProp = map[string]any{"type": "string", "description": "Sonos room name, e.g. Living Room. Can be left out when there is only one Sonos room."}

var tools = []Tool{
	{"list_rooms", "List the Sonos rooms music can play in. Only Sonos speakers are listed.", obj(map[string]any{})},
	{"now_playing", "What is playing in a Sonos room: song, artist, album, state, volume, shuffle and repeat.", obj(map[string]any{"room": roomProp})},
	{"play_music", "Find music on the NAS and play it in a Sonos room: by a name (artist, album or song), or by filters (genre, year or year range, artist, album), or both. Replaces what is queued unless mode is next or add.",
		obj(map[string]any{"query": map[string]any{"type": "string", "description": "artist, album or song name as the user said it"},
			"kind":    map[string]any{"type": "string", "enum": []string{"any", "artist", "album", "song"}, "description": "what the query names, if the user said"},
			"room":    roomProp,
			"shuffle": map[string]any{"type": "boolean", "description": "shuffle the songs"},
			"mode":    map[string]any{"type": "string", "enum": []string{"now", "next", "add"}, "description": "now: play now (default); next: play after the current song; add: add to the end of the queue"}}, "query")},
	{"control_playback", "Pause, resume, skip to the next song, go back, or stop in a Sonos room.",
		obj(map[string]any{"action": map[string]any{"type": "string", "enum": []string{"pause", "resume", "next", "previous", "stop"}}, "room": roomProp}, "action")},
	{"set_volume", "Set a Sonos room's volume (0-100), or change it by a step (e.g. +10, -5), or mute/unmute.",
		obj(map[string]any{"room": roomProp, "level": map[string]any{"type": "integer", "description": "volume 0-100"},
			"change": map[string]any{"type": "integer", "description": "relative change, e.g. 10 or -10"},
			"mute":   map[string]any{"type": "boolean"}})},
	{"set_play_mode", "Turn shuffle on or off and set repeat (off, all, one) in a Sonos room.",
		obj(map[string]any{"room": roomProp, "shuffle": map[string]any{"type": "boolean"}, "repeat": map[string]any{"type": "string", "enum": []string{"off", "all", "one"}}})},
	{"show_queue", "List the songs queued in a Sonos room.", obj(map[string]any{"room": roomProp})},
	{"clear_queue", "Remove every song from a Sonos room's queue.", obj(map[string]any{"room": roomProp})},
	{"search_music", "Search the music on the NAS without playing anything: by a name, or by filters (genre, year or year range, artist, album). Returns matching artists, albums and songs.",
		obj(map[string]any{"query": map[string]any{"type": "string"}, "kind": map[string]any{"type": "string", "enum": []string{"any", "artist", "album", "song"}}}, "query")},
}

func (a *App) listTools(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, tools) }

func argStr(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func (a *App) callTool(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/tools/")
	args := map[string]any{}
	json.NewDecoder(r.Body).Decode(&args)
	res, err := a.runTool(name, args)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "result": res})
}

// toolsWithoutMusic: tools that only control the speakers, so they need no profile.
var toolsWithoutMusic = map[string]bool{"list_rooms": true, "now_playing": true, "control_playback": true, "set_volume": true,
	"set_play_mode": true, "show_queue": true, "clear_queue": true, "list_profiles": true}

func (a *App) runTool(name string, args map[string]any) (any, error) {
	if name == "list_profiles" {
		if p := profStore.Names(); len(p) > 0 {
			return p, nil
		}
		return "there is one library for everyone (no profiles)", nil
	}
	var v View
	if !toolsWithoutMusic[name] {
		p, err := checkProfile(argStr(args, "profile"))
		if err != nil {
			return nil, err // "which profile? f3bandit or Mom": the assistant asks the user
		}
		v = a.lib.View(p)
	}
	if res, handled, err := a.runPlaylistTool(v, name, args); handled {
		return res, err
	}
	c := getCfg()
	s := a.sonos
	if name == "list_rooms" {
		var out []map[string]string
		for _, r := range s.Rooms() {
			out = append(out, map[string]string{"name": r.Name, "model": r.Model})
		}
		return out, nil
	}
	if name == "search_music" && !filterArgs(args).empty() {
		f := filterArgs(args)
		f.Query = argStr(args, "query")
		ts := v.Filter(f)
		if len(ts) == 0 {
			return nil, fmt.Errorf("no songs on the NAS match %s", describeFilter(f))
		}
		var out []string
		for i, t := range ts {
			if i == 25 {
				out = append(out, fmt.Sprintf("...and %d more", len(ts)-25))
				break
			}
			y := ""
			if t.Year > 0 {
				y = fmt.Sprintf(" (%d)", t.Year)
			}
			out = append(out, t.Title+" - "+t.Artist+y)
		}
		return map[string]any{"matches": describeFilter(f), "songs": len(ts), "list": out}, nil
	}
	if name == "search_music" {
		hits := v.Search(argStr(args, "query"), argStr(args, "kind"))
		var out []map[string]any
		for i, h := range hits {
			if i == 15 {
				break
			}
			out = append(out, map[string]any{"kind": h.Kind, "name": h.Name, "artist": h.Artist, "songs": len(h.Tracks)})
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("nothing on the NAS matches %q", argStr(args, "query"))
		}
		return out, nil
	}
	room, err := s.Room(argStr(args, "room"))
	if err != nil {
		return nil, err
	}
	switch name {
	case "now_playing":
		return s.Now(room), nil
	case "play_music":
		ts, what, err := a.findTracks(v, args)
		if err != nil {
			return nil, err
		}
		shuffle, _ := args["shuffle"].(bool)
		mode := argStr(args, "mode")
		if mode == "next" || mode == "add" {
			_, err = s.Queue(c, room, ts, mode == "next")
		} else {
			err = s.PlayNow(c, room, ts, shuffle)
		}
		if err != nil {
			return nil, err
		}
		verb := map[string]string{"next": "queued next", "add": "added to the queue"}[mode]
		if verb == "" {
			verb = "playing"
		}
		return fmt.Sprintf("%s %s (%d songs) in %s", verb, what, len(playable(ts)), room.Name), nil
	case "control_playback":
		switch argStr(args, "action") {
		case "pause":
			err = s.Pause(room)
		case "resume":
			err = s.Resume(room)
		case "next":
			err = s.Next(room)
		case "previous":
			err = s.Previous(room)
		case "stop":
			err = s.Stop(room)
		default:
			err = fmt.Errorf("action is pause, resume, next, previous or stop")
		}
		if err != nil {
			return nil, err
		}
		return s.Now(room), nil
	case "set_volume":
		if m, ok := args["mute"].(bool); ok {
			if err := s.SetMute(room, m); err != nil {
				return nil, err
			}
		}
		v, _ := s.Volume(room)
		if l, ok := args["level"].(float64); ok {
			v = int(l)
		} else if ch, ok := args["change"].(float64); ok {
			v += int(ch)
		} else if _, ok := args["mute"]; ok {
			return s.Now(room), nil
		} else {
			return nil, fmt.Errorf("give a level (0-100) or a change")
		}
		if err := s.SetVolume(room, v); err != nil {
			return nil, err
		}
		nv, _ := s.Volume(room)
		return fmt.Sprintf("%s volume is %d", room.Name, nv), nil
	case "set_play_mode":
		sh := ""
		if b, ok := args["shuffle"].(bool); ok {
			sh = map[bool]string{true: "on", false: "off"}[b]
		}
		if err := s.SetMode(room, sh, argStr(args, "repeat")); err != nil {
			return nil, err
		}
		shuf, rep := s.mode(room)
		return fmt.Sprintf("%s: shuffle %s, repeat %s", room.Name, shuf, rep), nil
	case "show_queue":
		q, err := s.QueueList(room)
		if err != nil {
			return nil, err
		}
		var out []string
		for i, it := range q {
			if i == 25 {
				out = append(out, fmt.Sprintf("...and %d more", len(q)-25))
				break
			}
			out = append(out, strconv.Itoa(it.Pos)+". "+it.Title+" - "+it.Artist)
		}
		if len(out) == 0 {
			return "the queue is empty", nil
		}
		return out, nil
	case "clear_queue":
		if err := s.ClearQueue(room); err != nil {
			return nil, err
		}
		return "queue cleared in " + room.Name, nil
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}
