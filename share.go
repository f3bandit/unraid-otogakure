// Otogakure: adding the NAS music folder to the Sonos music library, the way the Sonos apps do,
// so the speakers read the files themselves over SMB and play from their own queue.
// Copyright (C) 2026 f3bandit. MIT License.
//
// The share is created with ContentDirectory CreateObject on "S:". The account the speakers log in
// with goes in r:usernameX / r:passwordX, encrypted the way the Sonos apps encrypt it. That scheme
// and its constant were discovered and published by Stephan van Rooij's sonos-net
// (https://github.com/svrooij/sonos-net); the DIDL shape the players accept was worked out and
// documented by the Sonora project (https://github.com/Bretteroo/Sonora). Credit for both is theirs.

package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

func init() { svcPath["DeviceProperties"] = "/DeviceProperties/Control" }

// sonosNetSalt: sonos-net's THIRD_PARTY_MEDIA_SERVERS_KEY.
var sonosNetSalt = []byte{0x1a, 0x01, 0xa7, 0x31, 0xc9, 0x6e, 0x9e, 0xbd, 0xe8, 0x47, 0x51, 0x82, 0xb2, 0x74, 0xb7, 0x0e}

func householdSecret(household string) []byte {
	h := md5.Sum(append([]byte(household), sonosNetSalt...))
	return h[:]
}

// seal: "2:" + base64(IV || AES-128-CBC(MD5(IV||secret), IV, PKCS7(value || MD5(value)[:4])))
func seal(value, household string) string {
	iv := make([]byte, 16)
	rand.Read(iv)
	k := md5.Sum(append(append([]byte{}, iv...), householdSecret(household)...))
	sum := md5.Sum([]byte(value))
	body := append([]byte(value), sum[:4]...)
	pad := 16 - len(body)%16
	body = append(body, bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, _ := aes.NewCipher(k[:])
	out := make([]byte, len(body))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, body)
	return "2:" + base64.StdEncoding.EncodeToString(append(iv, out...))
}

// unseal reverses seal; used to check the household id is the right one against a value the
// speakers sealed themselves (ThirdPartyMediaServersX).
func unseal(value, household string) (string, error) {
	if !strings.HasPrefix(value, "2:") {
		return "", fmt.Errorf("not sealed")
	}
	raw, err := base64.StdEncoding.DecodeString(value[2:])
	if err != nil || len(raw) < 32 || (len(raw)-16)%16 != 0 {
		return "", fmt.Errorf("bad sealed value")
	}
	iv, body := raw[:16], raw[16:]
	k := md5.Sum(append(append([]byte{}, iv...), householdSecret(household)...))
	block, _ := aes.NewCipher(k[:])
	plain := make([]byte, len(body))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, body)
	p := int(plain[len(plain)-1])
	if p < 1 || p > 16 {
		return "", fmt.Errorf("wrong key")
	}
	plain = plain[:len(plain)-p]
	if len(plain) < 4 {
		return "", fmt.Errorf("wrong key")
	}
	v, sum := plain[:len(plain)-4], plain[len(plain)-4:]
	if s := md5.Sum(v); !bytes.Equal(s[:4], sum) {
		return "", fmt.Errorf("wrong key")
	}
	return string(v), nil
}

func (s *Sonos) household(host string) (string, error) {
	res, err := s.call(host, "DeviceProperties", "GetHouseholdID", nil)
	if err != nil {
		return "", err
	}
	return res["CurrentHouseholdID"], nil
}

// shareURIPath: "//host/share/folder" for a folder under /mnt/user.
func shareURIPath(c Config, folder string) string {
	rel, _ := filepath.Rel(sharesRoot, folder)
	return "//" + c.ShareHost + "/" + filepath.ToSlash(rel)
}

var reTitle = regexp.MustCompile(`<dc:title>([^<]*)</dc:title>`)

// libraryShares lists the folders in the household's music library (S:).
func (s *Sonos) libraryShares(host string) ([]string, error) {
	res, err := s.call(host, svcCD, "Browse", [][2]string{{"ObjectID", "S:"}, {"BrowseFlag", "BrowseDirectChildren"},
		{"Filter", "*"}, {"StartingIndex", "0"}, {"RequestedCount", "100"}, {"SortCriteria", ""}})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range reTitle.FindAllStringSubmatch(res["Result"], -1) {
		out = append(out, html.UnescapeString(m[1]))
	}
	return out, nil
}

// insidePath: folder b is inside share folder a (already in the library through a).
func insidePath(a, b string) bool {
	n := func(p string) string { return strings.TrimRight(strings.ToLower(strings.ReplaceAll(p, `\`, "/")), "/") }
	return strings.HasPrefix(n(b), n(a)+"/")
}

func samePath(a, b string) bool {
	n := func(p string) string { return strings.TrimRight(strings.ToLower(strings.ReplaceAll(p, `\`, "/")), "/") }
	return n(a) == n(b)
}

// ensureShare adds the music folder to the Sonos library if it isn't there yet. It returns a short
// status for the settings page.
func (s *Sonos) ensureShare(c Config, folder string) (string, error) {
	rooms := s.Rooms()
	if len(rooms) == 0 {
		return "", fmt.Errorf("no Sonos speakers found")
	}
	want := shareURIPath(c, folder)
	host := rooms[0].Host
	shares, err := s.libraryShares(host)
	if err != nil {
		return "", err
	}
	for _, sh := range shares {
		if samePath(sh, want) {
			return "in the Sonos music library", nil
		}
		if insidePath(sh, want) {
			return "in the Sonos music library (through " + sh + ")", nil
		}
	}
	if c.SMBUser == "" || c.SMBPass == "" {
		return "", fmt.Errorf("set the speakers' login (SMB user and password) on the settings page first")
	}
	hh, err := s.household(host)
	if err != nil {
		return "", err
	}
	elements := `<DIDL-Lite  xmlns:dc="http://purl.org/dc/elements/1.1/"  xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"` +
		`  xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/"  xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">` +
		`<container id="" restricted="false"><dc:title>` + html.EscapeString(want) + `</dc:title>` +
		`<r:usernameX>` + seal(c.SMBUser, hh) + `</r:usernameX><r:passwordX>` + seal(c.SMBPass, hh) + `</r:passwordX>` +
		"</container>\n</DIDL-Lite>"
	var lastErr error
	for _, r := range rooms {
		// a share with a login goes over the players' TLS port, as the apps send it
		_, err := s.callOn(s.tls, "https://"+r.Host+":1443", svcCD, "CreateObject",
			[][2]string{{"ContainerID", "S:"}, {"Elements", elements}}, map[string]string{"X-SONOS-TARGET-UDN": "uuid:" + r.UUID})
		if err != nil {
			_, err = s.callOn(s.http, "http://"+r.Host+":1400", svcCD, "CreateObject",
				[][2]string{{"ContainerID", "S:"}, {"Elements", elements}}, nil)
		}
		if err == nil {
			logf("music folder %s offered to the Sonos library through %s", want, r.Name)
			return "added; the speakers are indexing it", nil
		}
		lastErr = err
	}
	return "", lastErr
}

// indexing: whether the speakers are (re)indexing the music library right now.
func (s *Sonos) indexing(host string) bool {
	res, err := s.call(host, svcCD, "GetShareIndexInProgress", nil)
	return err == nil && res["IsIndexing"] == "1"
}

// reindex asks the speakers to re-read the library (new music added).
func (s *Sonos) reindex() error {
	rooms := s.Rooms()
	if len(rooms) == 0 {
		return fmt.Errorf("no Sonos speakers found")
	}
	_, err := s.call(rooms[0].Host, svcCD, "RefreshShareIndex", [][2]string{{"AlbumArtistDisplayOption", ""}})
	time.Sleep(200 * time.Millisecond)
	return err
}
