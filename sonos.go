// Otogakure: talking to Sonos speakers over their local UPnP control API (port 1400).
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"bytes"
	"crypto/tls"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Only Sonos players are ever searched for (their own UPnP device type), so other speakers on the
// network (Echos, TVs, Chromecasts) can never show up or be played to.
const zonePlayerST = "urn:schemas-upnp-org:device:ZonePlayer:1"

const (
	svcAVT = "AVTransport"
	svcRC  = "RenderingControl"
	svcCD  = "ContentDirectory"
	svcZGT = "ZoneGroupTopology"
)

var svcPath = map[string]string{
	svcAVT: "/MediaRenderer/AVTransport/Control",
	svcRC:  "/MediaRenderer/RenderingControl/Control",
	svcCD:  "/MediaServer/ContentDirectory/Control",
	svcZGT: "/ZoneGroupTopology/Control",
}

// Room is one Sonos room (a speaker, or a bonded pair/surround set shown as one).
type Room struct {
	Name        string `json:"name"`
	UUID        string `json:"uuid"`
	Host        string `json:"host"`
	Model       string `json:"model"`
	Coordinator string `json:"coordinator"` // UUID of the room leading its group
	Household   string `json:"-"`
}

type Sonos struct {
	mu    sync.RWMutex
	rooms map[string]*Room // by UUID
	seen  time.Time
	http  *http.Client
	tls   *http.Client
}

func newSonos() *Sonos {
	return &Sonos{
		rooms: map[string]*Room{},
		http:  &http.Client{Timeout: 10 * time.Second},
		// the speakers' TLS port uses their own certificate
		tls: &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}},
	}
}

// discover finds Sonos players by SSDP, then reads the household's room list from one of them.
func (s *Sonos) discover() error {
	hosts := map[string]bool{}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return err
	}
	defer conn.Close()
	msg := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: " + zonePlayerST + "\r\n\r\n"
	dst := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}
	for i := 0; i < 2; i++ {
		conn.WriteTo([]byte(msg), dst)
	}
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 2048)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			break
		}
		if strings.Contains(string(buf[:n]), "ZonePlayer") || strings.Contains(string(buf[:n]), "Sonos") {
			hosts[addr.IP.String()] = true
		}
	}
	// keep speakers already known, in case one missed the search
	s.mu.RLock()
	for _, r := range s.rooms {
		hosts[r.Host] = true
	}
	s.mu.RUnlock()
	for h := range hosts {
		if err := s.readTopology(h); err == nil {
			return nil
		}
	}
	if len(hosts) == 0 {
		return fmt.Errorf("no Sonos speakers found")
	}
	return fmt.Errorf("Sonos speakers found but none answered")
}

var reMember = regexp.MustCompile(`<ZoneGroupMember ([^>]*)>|<ZoneGroupMember ([^>]*)/>`)
var reAttr = regexp.MustCompile(`(\w+)="([^"]*)"`)
var reGroup = regexp.MustCompile(`<ZoneGroup Coordinator="([^"]+)"[^>]*>(.*?)</ZoneGroup>`)

func (s *Sonos) readTopology(host string) error {
	res, err := s.call(host, svcZGT, "GetZoneGroupState", nil)
	if err != nil {
		return err
	}
	state := html.UnescapeString(res["ZoneGroupState"])
	rooms := map[string]*Room{}
	for _, g := range reGroup.FindAllStringSubmatch(state, -1) {
		coord := g[1]
		for _, m := range reMember.FindAllStringSubmatch(g[2], -1) {
			attrs := map[string]string{}
			raw := m[1] + m[2]
			for _, a := range reAttr.FindAllStringSubmatch(raw, -1) {
				attrs[a[1]] = a[2]
			}
			if attrs["Invisible"] == "1" { // bonded satellites/subs: part of a room, not a room
				continue
			}
			loc := attrs["Location"] // http://IP:1400/xml/device_description.xml
			h := strings.TrimPrefix(loc, "http://")
			h, _, _ = strings.Cut(h, ":")
			rooms[attrs["UUID"]] = &Room{Name: attrs["ZoneName"], UUID: attrs["UUID"], Host: h, Coordinator: coord}
		}
	}
	if len(rooms) == 0 {
		return fmt.Errorf("empty topology")
	}
	s.mu.Lock()
	for id, r := range rooms {
		if old, ok := s.rooms[id]; ok && old.Model != "" {
			r.Model = old.Model
		}
	}
	s.rooms = rooms
	s.seen = time.Now()
	s.mu.Unlock()
	for _, r := range rooms {
		if r.Model == "" {
			go s.fillModel(r)
		}
	}
	return nil
}

var reModel = regexp.MustCompile(`<modelName>([^<]*)</modelName>`)

func (s *Sonos) fillModel(r *Room) {
	resp, err := s.http.Get("http://" + r.Host + ":1400/xml/device_description.xml")
	if err != nil {
		return
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if m := reModel.FindSubmatch(b); m != nil {
		s.mu.Lock()
		r.Model = string(m[1])
		s.mu.Unlock()
	}
}

func (s *Sonos) Rooms() []Room {
	s.mu.RLock()
	stale := time.Since(s.seen) > 60*time.Second
	s.mu.RUnlock()
	if stale {
		s.discover()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Room{}
	for _, r := range s.rooms {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Room finds a room by name (case-insensitive, also partial: "living" = "Living Room").
// Empty name: the only room, if there is just one.
func (s *Sonos) Room(name string) (Room, error) {
	rooms := s.Rooms()
	if len(rooms) == 0 {
		return Room{}, fmt.Errorf("no Sonos speakers found")
	}
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		if len(rooms) == 1 {
			return rooms[0], nil
		}
		return Room{}, fmt.Errorf("which room? Sonos rooms: %s", roomNames(rooms))
	}
	for _, r := range rooms {
		if strings.ToLower(r.Name) == n || r.UUID == name {
			return r, nil
		}
	}
	var hit []Room
	for _, r := range rooms {
		if strings.Contains(strings.ToLower(r.Name), n) || strings.Contains(n, strings.ToLower(r.Name)) {
			hit = append(hit, r)
		}
	}
	if len(hit) == 1 {
		return hit[0], nil
	}
	return Room{}, fmt.Errorf("there is no Sonos speaker in %q. Sonos rooms: %s", name, roomNames(rooms))
}

func roomNames(rs []Room) string {
	var n []string
	for _, r := range rs {
		n = append(n, r.Name)
	}
	return strings.Join(n, ", ")
}

// coordinator: commands about what's playing go to the room leading the room's group.
func (s *Sonos) coordinator(r Room) Room {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if c, ok := s.rooms[r.Coordinator]; ok {
		return *c
	}
	return r
}

// call sends one SOAP action and returns its output arguments.
func (s *Sonos) call(host, svc, action string, args [][2]string) (map[string]string, error) {
	return s.callOn(s.http, "http://"+host+":1400", svc, action, args, nil)
}

func (s *Sonos) callOn(c *http.Client, base, svc, action string, args [][2]string, extra map[string]string) (map[string]string, error) {
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	fmt.Fprintf(&body, `<u:%s xmlns:u="urn:schemas-upnp-org:service:%s:1">`, action, svc)
	for _, a := range args {
		fmt.Fprintf(&body, "<%s>%s</%s>", a[0], html.EscapeString(a[1]), a[0])
	}
	fmt.Fprintf(&body, `</u:%s></s:Body></s:Envelope>`, action)
	req, _ := http.NewRequest("POST", base+svcPath[svc], bytes.NewBufferString(body.String()))
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPACTION", fmt.Sprintf(`"urn:schemas-upnp-org:service:%s:1#%s"`, svc, action))
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		code := regexp.MustCompile(`<errorCode>(\d+)</errorCode>`).FindSubmatch(raw)
		if code != nil {
			return nil, fmt.Errorf("%s %s: UPnP error %s", svc, action, code[1])
		}
		return nil, fmt.Errorf("%s %s: HTTP %d", svc, action, resp.StatusCode)
	}
	return soapArgs(raw, action+"Response"), nil
}

// soapArgs reads the child elements of the response element as name -> text.
func soapArgs(raw []byte, respName string) map[string]string {
	out := map[string]string{}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	depth, inResp := 0, false
	var cur string
	var text strings.Builder
	for {
		t, err := dec.Token()
		if err != nil {
			break
		}
		switch v := t.(type) {
		case xml.StartElement:
			depth++
			if v.Name.Local == respName {
				inResp = true
				depth = 0
			} else if inResp && depth == 1 {
				cur = v.Name.Local
				text.Reset()
			}
		case xml.CharData:
			if cur != "" {
				text.Write(v)
			}
		case xml.EndElement:
			if inResp && depth == 1 && cur != "" {
				out[cur] = text.String()
				cur = ""
			}
			depth--
		}
	}
	return out
}

func logf(format string, a ...any) { log.Printf(format, a...) }
