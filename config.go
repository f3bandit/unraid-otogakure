// Otogakure: plays the music on your NAS on your Sonos speakers, with its own web page.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Settings live in a plain key="value" file on the flash drive, the same file Unraid's settings
// page writes, so the page can always fix them (a forgotten web password, a port in use) even
// when the web page itself can't be reached.
const (
	defaultCfg = "/usr/local/emhttp/plugins/otogakure/default.cfg"
	userCfg    = "/boot/config/plugins/otogakure/otogakure.cfg"
)

type Config struct {
	Port        string // web page and API
	MusicPath   string // folder with the music, as the NAS sees it (/mnt/user/Music)
	ShareHost   string // how the speakers reach the NAS over SMB (its IP); empty = this machine's LAN IP
	ShareName   string // the SMB share that holds MusicPath (the first folder under /mnt/user)
	ShareRoot   string // the share's folder on the NAS (/mnt/user/UNRAID)
	SMBUser     string // read-only account the speakers log in with
	SMBPass     string
	DataDir     string // index and state (/mnt/user/appdata/otogakure)
	WebPassHash string // sha256 of the web page password; empty = no password
	APIToken    string // for Sharingan and other tools; empty = no token needed
	CertFile    string // certificate + key (PEM) for HTTPS; Unraid's own by default
	ArtPort     string // plain HTTP port the speakers fetch album art from
}

var (
	cfgMu sync.RWMutex
	cfg   Config
)

func readKV(path string, into map[string]string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		into[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
	}
}

func loadConfig() Config {
	kv := map[string]string{}
	readKV(defaultCfg, kv)
	readKV(userCfg, kv)
	c := Config{
		Port: kv["PORT"], MusicPath: kv["MUSIC_PATH"], ShareHost: kv["SHARE_HOST"],
		ShareName: kv["SHARE_NAME"], SMBUser: kv["SMB_USER"], SMBPass: kv["SMB_PASS"],
		DataDir: kv["DATA_DIR"], WebPassHash: kv["WEB_PASS_HASH"], APIToken: kv["API_TOKEN"],
		CertFile: kv["CERT_FILE"], ArtPort: kv["ART_PORT"],
	}

	if c.CertFile == "" {
		c.CertFile = "/boot/config/ssl/certs/certificate_bundle.pem"
	}
	if c.Port == "" {
		c.Port = "8383"
	}
	if c.ArtPort == "" {
		if n, err := strconv.Atoi(c.Port); err == nil {
			c.ArtPort = strconv.Itoa(n + 1)
		}
	}
	if c.DataDir == "" {
		c.DataDir = "/mnt/user/appdata/otogakure"
	}
	if c.MusicPath == "" {
		c.MusicPath = "/mnt/user/Music"
	}
	c.MusicPath = filepath.Clean(c.MusicPath)
	// /mnt/user/<share>/... : the share is the first folder under /mnt/user
	if c.ShareName == "" {
		if rel, err := filepath.Rel("/mnt/user", c.MusicPath); err == nil && !strings.HasPrefix(rel, "..") {
			c.ShareName = strings.Split(rel, string(filepath.Separator))[0]
		}
	}
	c.ShareRoot = filepath.Join("/mnt/user", c.ShareName)
	if c.ShareHost == "" {
		c.ShareHost = lanIP()
	}
	return c
}

func getCfg() Config {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return cfg
}

// lanIP: the address this machine uses to reach the LAN (no packet is sent).
func lanIP() string {
	conn, err := net.Dial("udp4", "239.255.255.250:1900")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

func hashPass(p string) string {
	h := sha256.Sum256([]byte("otogakure:" + p))
	return hex.EncodeToString(h[:])
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
