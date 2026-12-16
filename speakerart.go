// Otogakure: cover art the speakers serve (http://<speaker>:1400/getaa?...), passed through this server so the
// https web page can show it (browsers block plain-http images on https pages). Only the speakers' own art.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var artClient = &http.Client{Timeout: 8 * time.Second}

func (a *App) speakerArt(w http.ResponseWriter, r *http.Request) {
	u, err := url.Parse(r.URL.Query().Get("url"))
	if err != nil || u.Scheme != "http" || u.Port() != "1400" || !strings.HasPrefix(u.Path, "/getaa") {
		http.NotFound(w, r)
		return
	}
	known := false
	for _, room := range a.sonos.Rooms() {
		if room.Host == u.Hostname() {
			known = true
		}
	}
	if !known {
		http.NotFound(w, r)
		return
	}
	resp, err := artClient.Get(u.String())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.Header().Set("Cache-Control", "max-age=3600")
	io.Copy(w, io.LimitReader(resp.Body, 8<<20))
}
