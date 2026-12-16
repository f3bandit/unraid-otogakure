// Otogakure: playlists on the web page and for the voice LLM.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// tracksOf resolves a playlist's track ids (songs since removed from the NAS are left out).
func (a *App) tracksOf(p Playlist) []*Track {
	var ts []*Track
	for _, id := range p.Tracks {
		if t := a.lib.Get(id); t != nil {
			ts = append(ts, t)
		}
	}
	return ts
}

// queueTrackIDs: the songs in a room's queue that are on the NAS, in queue order.
func (a *App) queueTrackIDs(r Room) ([]string, error) {
	q, err := a.sonos.QueueList(r)
	if err != nil {
		return nil, err
	}
	c := getCfg()
	byURI := map[string]string{}
	for _, t := range a.lib.All() {
		byURI[sonosURI(c, t)] = t.ID
	}
	var ids []string
	for _, it := range q {
		if id, ok := byURI[it.URI]; ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// playingTrack: the NAS song playing now in a room (from the speaker's queue position).
func (a *App) playingTrack(r Room) (*Track, error) {
	n := a.sonos.Now(r)
	q, err := a.sonos.QueueList(r)
	if err != nil || n.Source != "queue" || n.Track < 1 || n.Track > len(q) {
		return nil, fmt.Errorf("nothing from the NAS is playing in %s", r.Name)
	}
	c := getCfg()
	for _, t := range a.lib.All() {
		if sonosURI(c, t) == q[n.Track-1].URI {
			return t, nil
		}
	}
	return nil, fmt.Errorf("the song playing in %s isn't one from the NAS", r.Name)
}

func (a *App) playlistsList(w http.ResponseWriter, r *http.Request) {
	type out struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Tracks int    `json:"tracks"`
		Art    string `json:"art,omitempty"`
	}
	prof, err := reqProfile(r)
	if err != nil {
		fail(w, err)
		return
	}
	res := []out{}
	for _, p := range a.pl.All(prof) {
		o := out{ID: p.ID, Name: p.Name}
		for _, t := range a.tracksOf(p) {
			o.Tracks++
			if o.Art == "" && t.Art {
				o.Art = t.ID
			}
		}
		res = append(res, o)
	}
	writeJSON(w, 200, res)
}

type plReq struct {
	Do        string   `json:"do"` // get, create, rename, add, remove, move, set, delete, play
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	IDs       []string `json:"ids"`
	Positions []int    `json:"positions"`
	From      int      `json:"from"`
	To        int      `json:"to"`
	FromQueue bool     `json:"fromQueue"`
	Room      string   `json:"room"`
	Shuffle   bool     `json:"shuffle"`
	Mode      string   `json:"mode"`
}

func (a *App) playlist(w http.ResponseWriter, r *http.Request) {
	var q plReq
	if r.Method == "GET" {
		q = plReq{Do: "get", ID: r.URL.Query().Get("id")}
	} else {
		json.NewDecoder(r.Body).Decode(&q)
	}
	prof, perr := reqProfile(r)
	if perr != nil {
		fail(w, perr)
		return
	}
	if q.FromQueue {
		room, err := a.room(r, q.Room)
		if err != nil {
			fail(w, err)
			return
		}
		if q.IDs, err = a.queueTrackIDs(room); err != nil {
			fail(w, err)
			return
		}
	}
	var p Playlist
	var err error
	switch q.Do {
	case "get":
		p, err = a.pl.Get(prof, q.ID)
	case "create":
		p, err = a.pl.Create(prof, q.Name, q.IDs)
	case "rename", "add", "remove", "move", "set":
		p, err = a.pl.Edit(prof, q.ID, q.Do, q.Name, q.IDs, q.Positions, q.From, q.To)
	case "delete":
		_, err = a.pl.Delete(prof, q.ID)
		if err == nil {
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
	case "play":
		if p, err = a.pl.Get(prof, q.ID); err == nil {
			var room Room
			if room, err = a.room(r, q.Room); err == nil {
				c := getCfg()
				if q.Mode == "next" || q.Mode == "add" {
					_, err = a.sonos.Queue(c, room, a.tracksOf(p), q.Mode == "next")
				} else {
					err = a.sonos.PlayNow(c, room, a.tracksOf(p), q.Shuffle)
				}
			}
		}
	default:
		err = fmt.Errorf("unknown playlist action %q", q.Do)
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"id": p.ID, "name": p.Name, "tracks": a.tracksOf(p)})
}

// ---- playlist tools for the voice LLM ----

var playlistTools = []Tool{
	{"list_playlists", "List the playlists and how many songs each has.", obj(map[string]any{})},
	{"create_playlist", "Create a playlist. It can start empty, with music found by a query (artist, album or song), or with the songs queued in a room now.",
		obj(map[string]any{"name": map[string]any{"type": "string"},
			"query":      map[string]any{"type": "string", "description": "artist, album or song to start it with"},
			"kind":       map[string]any{"type": "string", "enum": []string{"any", "artist", "album", "song"}},
			"from_queue": map[string]any{"type": "boolean", "description": "start it with the songs queued in the room"},
			"room":       roomProp}, "name")},
	{"add_to_playlist", "Add music to a playlist: found by a query (artist, album or song), or the song playing now in a room.",
		obj(map[string]any{"playlist": map[string]any{"type": "string"},
			"query":       map[string]any{"type": "string"},
			"kind":        map[string]any{"type": "string", "enum": []string{"any", "artist", "album", "song"}},
			"now_playing": map[string]any{"type": "boolean", "description": "add the song playing now"},
			"room":        roomProp}, "playlist")},
	{"remove_from_playlist", "Remove songs from a playlist by song, album or artist name.",
		obj(map[string]any{"playlist": map[string]any{"type": "string"}, "query": map[string]any{"type": "string"}}, "playlist", "query")},
	{"play_playlist", "Play a playlist in a Sonos room (replaces the queue unless mode is next or add).",
		obj(map[string]any{"playlist": map[string]any{"type": "string"}, "room": roomProp, "shuffle": map[string]any{"type": "boolean"},
			"mode": map[string]any{"type": "string", "enum": []string{"now", "next", "add"}}}, "playlist")},
	{"rename_playlist", "Rename a playlist.", obj(map[string]any{"playlist": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}}, "playlist", "name")},
	{"delete_playlist", "Delete a playlist (the songs stay on the NAS).", obj(map[string]any{"playlist": map[string]any{"type": "string"}}, "playlist")},
}

func init() { tools = append(tools, playlistTools...) }

func (a *App) pickTracks(v View, args map[string]any) ([]*Track, string, error) {
	q := argStr(args, "query")
	hits := v.Search(q, argStr(args, "kind"))
	if len(hits) == 0 {
		return nil, "", fmt.Errorf("nothing on the NAS matches %q", q)
	}
	h := hits[0]
	what := h.Kind + " " + h.Name
	if h.Artist != "" && h.Kind != "artist" {
		what += " by " + h.Artist
	}
	return h.Tracks, what, nil
}

func ids(ts []*Track) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.ID)
	}
	return out
}

func (a *App) runPlaylistTool(v View, name string, args map[string]any) (any, bool, error) {
	switch name {
	case "list_playlists":
		var out []string
		for _, p := range a.pl.All(v.profile) {
			out = append(out, fmt.Sprintf("%s (%d songs)", p.Name, len(a.tracksOf(p))))
		}
		if len(out) == 0 {
			return "there are no playlists yet", true, nil
		}
		return out, true, nil
	case "create_playlist":
		var add []string
		what := "empty"
		if b, _ := args["from_queue"].(bool); b {
			room, err := a.sonos.Room(argStr(args, "room"))
			if err != nil {
				return nil, true, err
			}
			if add, err = a.queueTrackIDs(room); err != nil {
				return nil, true, err
			}
			what = "the queue in " + room.Name
		} else if argStr(args, "query") != "" || !filterArgs(args).empty() {
			ts, w, err := a.findTracks(v, args)
			if err != nil {
				return nil, true, err
			}
			add, what = ids(ts), w
		}
		p, err := a.pl.Create(v.profile, argStr(args, "name"), add)
		if err != nil {
			return nil, true, err
		}
		return fmt.Sprintf("created playlist %s with %s (%d songs)", p.Name, what, len(p.Tracks)), true, nil
	case "add_to_playlist":
		var add []string
		var what string
		if b, _ := args["now_playing"].(bool); b {
			room, err := a.sonos.Room(argStr(args, "room"))
			if err != nil {
				return nil, true, err
			}
			t, err := a.playingTrack(room)
			if err != nil {
				return nil, true, err
			}
			add, what = []string{t.ID}, "song "+t.Title
		} else {
			ts, w, err := a.findTracks(v, args)
			if err != nil {
				return nil, true, err
			}
			add, what = ids(ts), w
		}
		before, err := a.pl.Get(v.profile, argStr(args, "playlist"))
		if err != nil {
			return nil, true, err
		}
		p, err := a.pl.Edit(v.profile, before.ID, "add", "", add, nil, 0, 0)
		if err != nil {
			return nil, true, err
		}
		return fmt.Sprintf("added %s to %s (%d new songs, %d in all)", what, p.Name, len(p.Tracks)-len(before.Tracks), len(p.Tracks)), true, nil
	case "remove_from_playlist":
		p, err := a.pl.Get(v.profile, argStr(args, "playlist"))
		if err != nil {
			return nil, true, err
		}
		ts, what, err := a.pickTracks(v, args)
		if err != nil {
			return nil, true, err
		}
		drop := map[string]bool{}
		for _, t := range ts {
			drop[t.ID] = true
		}
		var pos []int
		for i, id := range p.Tracks {
			if drop[id] {
				pos = append(pos, i)
			}
		}
		if len(pos) == 0 {
			return nil, true, fmt.Errorf("%s isn't in %s", what, p.Name)
		}
		if _, err := a.pl.Edit(v.profile, p.ID, "remove", "", nil, pos, 0, 0); err != nil {
			return nil, true, err
		}
		return fmt.Sprintf("removed %s from %s (%d songs)", what, p.Name, len(pos)), true, nil
	case "play_playlist":
		p, err := a.pl.Get(v.profile, argStr(args, "playlist"))
		if err != nil {
			return nil, true, err
		}
		room, err := a.sonos.Room(argStr(args, "room"))
		if err != nil {
			return nil, true, err
		}
		c := getCfg()
		mode := argStr(args, "mode")
		shuffle, _ := args["shuffle"].(bool)
		if mode == "next" || mode == "add" {
			_, err = a.sonos.Queue(c, room, a.tracksOf(p), mode == "next")
		} else {
			err = a.sonos.PlayNow(c, room, a.tracksOf(p), shuffle)
		}
		if err != nil {
			return nil, true, err
		}
		return fmt.Sprintf("playing playlist %s (%d songs) in %s", p.Name, len(p.Tracks), room.Name), true, nil
	case "rename_playlist":
		p, err := a.pl.Get(v.profile, argStr(args, "playlist"))
		if err != nil {
			return nil, true, err
		}
		old := p.Name
		if p, err = a.pl.Edit(v.profile, p.ID, "rename", argStr(args, "name"), nil, nil, 0, 0); err != nil {
			return nil, true, err
		}
		return fmt.Sprintf("renamed %s to %s", old, p.Name), true, nil
	case "delete_playlist":
		n, err := a.pl.Delete(v.profile, argStr(args, "playlist"))
		if err != nil {
			return nil, true, err
		}
		return "deleted playlist " + n, true, nil
	}
	return nil, false, nil
}
