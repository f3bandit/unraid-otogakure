// Otogakure: plays the music on your NAS on your Sonos speakers, with its own web page.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web/index.html
var indexPage string

//go:embed web/login.html
var loginPage string

//go:embed web/icon.svg
var iconSVG string

var version = "dev"

func (l *Library) signature() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var sum int64
	for _, t := range l.tracks {
		sum += t.MTime + t.Size
	}
	return strconv.Itoa(len(l.tracks)) + ":" + strconv.FormatInt(sum, 10)
}

func main() {
	hash := flag.String("hash", "", "print the stored form of a web page password and exit")
	flag.Parse()
	if *hash != "" {
		fmt.Println(hashPass(*hash))
		return
	}
	log.SetFlags(log.LstdFlags)
	cfg = loadConfig()
	c := getCfg()
	os.MkdirAll(c.DataDir, 0755)

	profStore = newProfileStore(c.DataDir)
	infos = loadAlbumInfos(c.DataDir)
	setupTools()
	trackSecs = func(id string) int { // the running app's library
		if app := theApp; app != nil {
			if t := app.lib.Get(id); t != nil {
				return t.Secs
			}
		}
		return 0
	}
	app := &App{sonos: newSonos(), lib: newLibrary(c.DataDir), pl: newPlaylists(c.DataDir), share: "checking"}
	theApp = app
	if err := app.sonos.discover(); err != nil {
		logf("sonos: %v", err)
	}
	go func() {
		app.refresh(false)
		for range time.Tick(15 * time.Minute) {
			app.refresh(false)
		}
	}()

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		for range hup {
			cfgMu.Lock()
			cfg = loadConfig()
			cfgMu.Unlock()
			logf("settings reloaded")
			go app.refresh(false)
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/login", app.login)
	mux.HandleFunc("/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "oto", Value: "", Path: "/", MaxAge: -1})
		http.Redirect(w, r, "/login", http.StatusFound)
	})
	mux.HandleFunc("/art/", app.art) // the speakers fetch covers from here without signing in
	mux.HandleFunc("/icon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "no-cache")
		fmt.Fprint(w, themedIcon())
	})
	mux.HandleFunc("/theme.css", themeCSS)
	mux.HandleFunc("/theme/", themeFile)
	mux.HandleFunc("/", app.guard(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, indexPage)
	}))
	api := map[string]http.HandlerFunc{
		"/api/status": app.status, "/api/speakerart": app.speakerArt, "/api/albuminfo": app.albumInfoAPI, "/api/albums": app.albums, "/api/artists": app.artists, "/api/tracks": app.tracks,
		"/api/search": app.search, "/api/play": app.play, "/api/control": app.control, "/api/now": app.now,
		"/api/queue": app.queue, "/api/playlists": app.playlistsList, "/api/browse": app.browse, "/api/profiles": app.profilesAPI, "/api/folders": app.folders, "/api/facets": app.facets, "/api/playlist": app.playlist, "/api/rescan": app.rescan, "/api/tools": app.listTools, "/api/tools/": app.callTool,
	}
	for p, h := range api {
		mux.HandleFunc(p, app.guard(h))
	}
	// Plain HTTP on the second port: album art for the speakers (they don't take this NAS's
	// HTTPS certificate), and the API for Unraid's settings page on the NAS itself only.
	plain := http.NewServeMux()
	plain.HandleFunc("/art/", app.art)
	plain.HandleFunc("/stream/", app.stream)
	plain.HandleFunc("/icon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		fmt.Fprint(w, iconSVG)
	})
	plain.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if host, _, _ := strings.Cut(r.RemoteAddr, ":"); host != "127.0.0.1" {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
	go func() {
		s := &http.Server{Addr: ":" + c.ArtPort, Handler: plain, ReadHeaderTimeout: 10 * time.Second}
		log.Fatal(s.ListenAndServe())
	}()

	addr := ":" + c.Port
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	if _, err := loadCert(c.CertFile); err == nil {
		srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return loadCert(getCfg().CertFile)
		}}
		srv.Handler = toCertName(mux, false)
		plainSrv := &http.Server{Handler: toCertName(mux, true), ReadHeaderTimeout: 10 * time.Second}
		logf("Otogakure %s on https port %s (art on %s), music: %v", version, c.Port, c.ArtPort, roots(c))
		log.Fatal(serveSplit(addr, srv, plainSrv))
	}
	logf("no HTTPS certificate at %s: web page on plain http port %s", c.CertFile, c.Port)
	log.Fatal(srv.ListenAndServe())
}

// loadCert reads the certificate and key (both in one PEM file, as Unraid keeps them) and reloads
// it when the file changes, so Unraid's certificate renewals are picked up without a restart.
var certCache struct {
	sync.Mutex
	path string
	mod  time.Time
	cert *tls.Certificate
}

func loadCert(path string) (*tls.Certificate, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	certCache.Lock()
	defer certCache.Unlock()
	if certCache.cert != nil && certCache.path == path && certCache.mod.Equal(st.ModTime()) {
		return certCache.cert, nil
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(pem, pem)
	if err != nil {
		return nil, err
	}
	if cert.Leaf == nil && len(cert.Certificate) > 0 {
		cert.Leaf, _ = x509.ParseCertificate(cert.Certificate[0])
	}
	certCache.path, certCache.mod, certCache.cert = path, st.ModTime(), &cert
	return &cert, nil
}

// theApp: the running app, for lookups from the speaker code.
var theApp *App
