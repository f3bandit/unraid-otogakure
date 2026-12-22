// Otogakure: playing on a Sonos room through the speaker's own queue, as the Sonos app does.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"fmt"
	"html"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
)

const didlOpen = `<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">`

func trackDIDL(c Config, t *Track) string {
	e := html.EscapeString
	uri := sonosURI(c, t)
	id, proto := "S:"+strings.TrimPrefix(uri, "x-file-cifs:"), "x-file-cifs:*:"+t.Mime+":*"
	if t.HiRes {
		id, proto = "OTO:"+t.ID, "http-get:*:audio/flac:*"
	}
	var b strings.Builder
	b.WriteString(didlOpen)
	fmt.Fprintf(&b, `<item id="%s" parentID="" restricted="true">`, e(id))
	dur := ""
	if t.Secs > 0 {
		dur = ` duration="` + fmtTime(t.Secs) + `"`
	}
	fmt.Fprintf(&b, `<res protocolInfo="%s"%s>%s</res>`, e(proto), dur, e(uri))
	fmt.Fprintf(&b, `<dc:title>%s</dc:title><upnp:class>object.item.audioItem.musicTrack</upnp:class>`, e(t.Title))
	fmt.Fprintf(&b, `<dc:creator>%s</dc:creator><upnp:album>%s</upnp:album>`, e(t.Artist), e(t.Album))
	if t.Art {
		fmt.Fprintf(&b, `<upnp:albumArtURI>http://%s:%s/art/%s</upnp:albumArtURI>`, c.ShareHost, c.ArtPort, t.ID)
	}
	b.WriteString(`</item></DIDL-Lite>`)
	return b.String()
}

// playable drops what the speakers can't play.
func playable(ts []*Track) []*Track {
	var out []*Track
	for _, t := range ts {
		if t.Skip == "" {
			out = append(out, t)
		}
	}
	return out
}

// enqueue adds tracks to the room's queue (after the current track when next is set). It returns
// the queue position of the first one added.
func (s *Sonos) enqueue(c Config, r Room, ts []*Track, next bool) (int, error) {
	co := s.coordinator(r)
	first := 0
	asNext := "0"
	if next {
		asNext = "1"
	}
	for i := 0; i < len(ts); i += 16 {
		batch := ts[i:min(i+16, len(ts))]
		var uris, metas []string
		for _, t := range batch {
			uris = append(uris, sonosURI(c, t))
			metas = append(metas, trackDIDL(c, t))
		}
		var res map[string]string
		var err error
		if len(batch) == 1 {
			res, err = s.call(co.Host, svcAVT, "AddURIToQueue", [][2]string{{"InstanceID", "0"}, {"EnqueuedURI", uris[0]},
				{"EnqueuedURIMetaData", metas[0]}, {"DesiredFirstTrackNumberEnqueued", "0"}, {"EnqueueAsNext", asNext}})
		} else {
			res, err = s.call(co.Host, svcAVT, "AddMultipleURIsToQueue", [][2]string{{"InstanceID", "0"}, {"UpdateID", "0"},
				{"NumberOfURIs", strconv.Itoa(len(batch))}, {"EnqueuedURIs", strings.Join(uris, " ")},
				{"EnqueuedURIsMetaData", strings.Join(metas, " ")}, {"ContainerURI", ""}, {"ContainerMetaData", ""},
				{"DesiredFirstTrackNumberEnqueued", "0"}, {"EnqueueAsNext", asNext}})
		}
		if err != nil {
			return first, err
		}
		if i == 0 {
			first, _ = strconv.Atoi(res["FirstTrackNumberEnqueued"])
		}
		if next { // keep the batches in order when slotting them in after the current track
			asNext = "0"
		}
	}
	return first, nil
}

// PlayNow replaces the room's queue with these tracks and starts the first.
func (s *Sonos) PlayNow(c Config, r Room, ts []*Track, shuffle bool) error {
	ts = playable(ts)
	if len(ts) == 0 {
		return fmt.Errorf("nothing playable")
	}
	if shuffle {
		ts = append([]*Track{}, ts...)
		rand.Shuffle(len(ts), func(i, j int) { ts[i], ts[j] = ts[j], ts[i] })
	}
	co := s.coordinator(r)
	if _, err := s.call(co.Host, svcAVT, "RemoveAllTracksFromQueue", [][2]string{{"InstanceID", "0"}}); err != nil {
		return err
	}
	if _, err := s.enqueue(c, co, ts, false); err != nil {
		return err
	}
	if _, err := s.call(co.Host, svcAVT, "SetAVTransportURI", [][2]string{{"InstanceID", "0"},
		{"CurrentURI", "x-rincon-queue:" + co.UUID + "#0"}, {"CurrentURIMetaData", ""}}); err != nil {
		return err
	}
	s.call(co.Host, svcAVT, "Seek", [][2]string{{"InstanceID", "0"}, {"Unit", "TRACK_NR"}, {"Target", "1"}})
	_, err := s.call(co.Host, svcAVT, "Play", [][2]string{{"InstanceID", "0"}, {"Speed", "1"}})
	return err
}

// Queue adds to the queue; when nothing is playing from the queue, starts it.
func (s *Sonos) Queue(c Config, r Room, ts []*Track, next bool) (int, error) {
	ts = playable(ts)
	if len(ts) == 0 {
		return 0, fmt.Errorf("nothing playable")
	}
	return s.enqueue(c, r, ts, next)
}

func (s *Sonos) transport(r Room, action string, extra ...[2]string) error {
	co := s.coordinator(r)
	args := append([][2]string{{"InstanceID", "0"}}, extra...)
	_, err := s.call(co.Host, svcAVT, action, args)
	return err
}

func (s *Sonos) Pause(r Room) error    { return s.transport(r, "Pause") }
func (s *Sonos) Resume(r Room) error   { return s.transport(r, "Play", [2]string{"Speed", "1"}) }
func (s *Sonos) Next(r Room) error     { return s.transport(r, "Next") }
func (s *Sonos) Previous(r Room) error { return s.transport(r, "Previous") }
func (s *Sonos) Stop(r Room) error     { return s.transport(r, "Stop") }
func (s *Sonos) ClearQueue(r Room) error {
	return s.transport(r, "RemoveAllTracksFromQueue")
}
func (s *Sonos) SeekTrack(r Room, n int) error {
	co := s.coordinator(r)
	s.call(co.Host, svcAVT, "SetAVTransportURI", [][2]string{{"InstanceID", "0"},
		{"CurrentURI", "x-rincon-queue:" + co.UUID + "#0"}, {"CurrentURIMetaData", ""}})
	if err := s.transport(r, "Seek", [2]string{"Unit", "TRACK_NR"}, [2]string{"Target", strconv.Itoa(n)}); err != nil {
		return err
	}
	return s.Resume(r)
}
func (s *Sonos) SeekTime(r Room, sec int) error {
	return s.transport(r, "Seek", [2]string{"Unit", "REL_TIME"}, [2]string{"Target", fmtTime(sec)})
}
func (s *Sonos) RemoveFromQueue(r Room, n int) error {
	return s.transport(r, "RemoveTrackFromQueue", [2]string{"ObjectID", "Q:0/" + strconv.Itoa(n)}, [2]string{"UpdateID", "0"})
}

// Play modes combine shuffle and repeat.
var playModes = map[[2]string]string{
	{"off", "off"}: "NORMAL", {"off", "all"}: "REPEAT_ALL", {"off", "one"}: "REPEAT_ONE",
	{"on", "off"}: "SHUFFLE_NOREPEAT", {"on", "all"}: "SHUFFLE", {"on", "one"}: "SHUFFLE_REPEAT_ONE",
}

func (s *Sonos) mode(r Room) (shuffle, repeat string) {
	co := s.coordinator(r)
	res, err := s.call(co.Host, svcAVT, "GetTransportSettings", [][2]string{{"InstanceID", "0"}})
	if err != nil {
		return "off", "off"
	}
	for k, v := range playModes {
		if v == res["PlayMode"] {
			return k[0], k[1]
		}
	}
	return "off", "off"
}

// SetMode changes shuffle ("on"/"off") and/or repeat ("off"/"all"/"one"); empty keeps it.
func (s *Sonos) SetMode(r Room, shuffle, repeat string) error {
	cs, cr := s.mode(r)
	if shuffle != "" {
		cs = shuffle
	}
	if repeat != "" {
		cr = repeat
	}
	m, ok := playModes[[2]string{cs, cr}]
	if !ok {
		return fmt.Errorf("shuffle is on/off and repeat is off/all/one")
	}
	return s.transport(r, "SetPlayMode", [2]string{"NewPlayMode", m})
}

func (s *Sonos) Volume(r Room) (int, bool) {
	res, err := s.call(r.Host, svcRC, "GetVolume", [][2]string{{"InstanceID", "0"}, {"Channel", "Master"}})
	if err != nil {
		return 0, false
	}
	v, _ := strconv.Atoi(res["CurrentVolume"])
	m, _ := s.call(r.Host, svcRC, "GetMute", [][2]string{{"InstanceID", "0"}, {"Channel", "Master"}})
	return v, m["CurrentMute"] == "1"
}

func (s *Sonos) SetVolume(r Room, v int) error {
	v = max(0, min(100, v))
	_, err := s.call(r.Host, svcRC, "SetVolume", [][2]string{{"InstanceID", "0"}, {"Channel", "Master"}, {"DesiredVolume", strconv.Itoa(v)}})
	return err
}

func (s *Sonos) SetMute(r Room, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	_, err := s.call(r.Host, svcRC, "SetMute", [][2]string{{"InstanceID", "0"}, {"Channel", "Master"}, {"DesiredMute", v}})
	return err
}

type NowPlaying struct {
	Room     string `json:"room"`
	State    string `json:"state"` // playing, paused, stopped, loading
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Art      string `json:"art,omitempty"`
	Position int    `json:"position"`
	Duration int    `json:"duration"`
	Track    int    `json:"track"` // queue position (1-based)
	Queue    int    `json:"queueLength"`
	Volume   int    `json:"volume"`
	Muted    bool   `json:"muted"`
	Shuffle  string `json:"shuffle"`
	Repeat   string `json:"repeat"`
	Source   string `json:"source"` // queue, or another source (TV, radio, line-in) playing on the speaker
	Rev      string `json:"rev,omitempty"` // (api.go's /api/now) changes when anything but the position moving on does
}

var reDidl = map[string]*regexp.Regexp{
	"title": regexp.MustCompile(`<dc:title>([^<]*)</dc:title>`), "artist": regexp.MustCompile(`<dc:creator>([^<]*)</dc:creator>`),
	"album": regexp.MustCompile(`<upnp:album>([^<]*)</upnp:album>`), "art": regexp.MustCompile(`<upnp:albumArtURI>([^<]*)</upnp:albumArtURI>`),
	"res": regexp.MustCompile(`<res[^>]*>([^<]*)</res>`),
}

func didlField(d, k string) string {
	if m := reDidl[k].FindStringSubmatch(d); m != nil {
		return html.UnescapeString(m[1])
	}
	return ""
}

// trackSecs: a library song's length by id (set by main).
var trackSecs func(id string) int

func (s *Sonos) Now(r Room) NowPlaying {
	co := s.coordinator(r)
	n := NowPlaying{Room: r.Name}
	if ti, err := s.call(co.Host, svcAVT, "GetTransportInfo", [][2]string{{"InstanceID", "0"}}); err == nil {
		n.State = map[string]string{"PLAYING": "playing", "PAUSED_PLAYBACK": "paused", "STOPPED": "stopped", "TRANSITIONING": "loading"}[ti["CurrentTransportState"]]
	}
	if pi, err := s.call(co.Host, svcAVT, "GetPositionInfo", [][2]string{{"InstanceID", "0"}}); err == nil {
		d := pi["TrackMetaData"]
		n.Title, n.Artist, n.Album, n.Art = didlField(d, "title"), didlField(d, "artist"), didlField(d, "album"), didlField(d, "art")
		if strings.HasPrefix(n.Art, "/") {
			n.Art = "http://" + co.Host + ":1400" + n.Art
		}
		n.Position, n.Duration = parseTime(pi["RelTime"]), parseTime(pi["TrackDuration"])
		if n.Duration == 0 && trackSecs != nil {
			if _, rest, ok := strings.Cut(pi["TrackURI"], "/stream/"); ok {
				n.Duration = trackSecs(strings.TrimSuffix(rest, ".flac"))
			}
		}
		n.Track, _ = strconv.Atoi(pi["Track"])
	}
	if mi, err := s.call(co.Host, svcAVT, "GetMediaInfo", [][2]string{{"InstanceID", "0"}}); err == nil {
		uri := mi["CurrentURI"]
		switch {
		case strings.HasPrefix(uri, "x-rincon-queue:"):
			n.Source = "queue"
			n.Queue, _ = strconv.Atoi(mi["NrTracks"])
		case strings.HasPrefix(uri, "x-sonos-htastream:"):
			n.Source = "TV"
		case strings.HasPrefix(uri, "x-rincon-stream:"):
			n.Source = "line-in"
		case uri == "":
			n.Source = "nothing"
		default:
			n.Source = "other"
		}
	}
	n.Volume, n.Muted = s.Volume(r)
	n.Shuffle, n.Repeat = s.mode(r)
	return n
}

type QueueItem struct {
	Pos    int    `json:"pos"`
	URI    string `json:"uri,omitempty"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Art    string `json:"art,omitempty"`
}

var reQItem = regexp.MustCompile(`(?s)<item [^>]*>(.*?)</item>`)

func (s *Sonos) QueueList(r Room) ([]QueueItem, error) {
	co := s.coordinator(r)
	var out []QueueItem
	for start := 0; ; start += 100 {
		res, err := s.call(co.Host, svcCD, "Browse", [][2]string{{"ObjectID", "Q:0"}, {"BrowseFlag", "BrowseDirectChildren"},
			{"Filter", "dc:title,dc:creator,upnp:album,upnp:albumArtURI,res"}, {"StartingIndex", strconv.Itoa(start)},
			{"RequestedCount", "100"}, {"SortCriteria", ""}})
		if err != nil {
			return out, err
		}
		items := reQItem.FindAllStringSubmatch(res["Result"], -1)
		for i, m := range items {
			out = append(out, QueueItem{Pos: start + i + 1, URI: didlField(m[1], "res"), Title: didlField(m[1], "title"), Artist: didlField(m[1], "artist"),
				Album: didlField(m[1], "album"), Art: didlField(m[1], "art")})
		}
		total, _ := strconv.Atoi(res["TotalMatches"])
		if len(items) == 0 || len(out) >= total || len(out) >= 2000 {
			return out, nil
		}
	}
}

func parseTime(s string) int {
	p := strings.Split(s, ":")
	if len(p) != 3 {
		return 0
	}
	h, _ := strconv.Atoi(p[0])
	m, _ := strconv.Atoi(p[1])
	sec, _ := strconv.Atoi(strings.Split(p[2], ".")[0])
	return h*3600 + m*60 + sec
}

func fmtTime(sec int) string {
	return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
}
