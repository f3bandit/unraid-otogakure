// Otogakure: every song's cover kept ready in the data folder, so the Echo Shows, the web page and the speakers get
// it straight away: a JPEG at most 800 px across (an album's cover is usually a big PNG inside every one of its
// files, a few MB each time it's asked for). Made for the whole library after each scan, and for any song asked
// for before then. Songs that share a picture (an album) share one file. The music files are never changed.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	_ "image/gif"
	_ "image/png"

	"github.com/dhowden/tag"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	artMaxSide = 800 // the Shows draw the cover at about 500 px; the speakers' apps at less
	artQuality = 90
)

type artEntry struct {
	Stamp string `json:"stamp"` // what the picture came from (the song file's and the cover file's times), to see it change
	File  string `json:"file"`  // <hash of the picture>.jpg in the art folder
}

var (
	artMu      sync.Mutex
	artIndex   map[string]artEntry // track id -> its cached cover
	artLoaded  bool
	artRunning atomic.Bool
	artMakeMu  sync.Mutex // one picture made at a time: the NAS stays responsive
)

func artDir() string { return filepath.Join(getCfg().DataDir, "art") }

func artIndexFile() string { return filepath.Join(artDir(), "index.json") }

func artLoad() {
	if artLoaded {
		return
	}
	artLoaded = true
	artIndex = map[string]artEntry{}
	if b, err := os.ReadFile(artIndexFile()); err == nil {
		json.Unmarshal(b, &artIndex)
	}
}

func artSave() {
	b, _ := json.Marshal(artIndex)
	tmp := artIndexFile() + ".tmp"
	if os.WriteFile(tmp, b, 0644) == nil {
		os.Rename(tmp, artIndexFile())
	}
}

// artStamp: the song file's time, and the folder cover's path and time (a cover dropped in later changes it).
func artStamp(t *Track) string {
	s := fmt.Sprintf("%d", t.MTime)
	if p := folderArt(filepath.Dir(t.File())); p != "" {
		if st, err := os.Stat(p); err == nil {
			s += fmt.Sprintf("|%s|%d|%d", filepath.Base(p), st.ModTime().Unix(), st.Size())
		}
	}
	return s
}

// artSource: the song's picture as stored, embedded first, else the album folder's cover file.
func artSource(t *Track) ([]byte, error) {
	full := t.File()
	if f, err := os.Open(full); err == nil {
		m, err := tag.ReadFrom(f)
		f.Close()
		if err == nil && m.Picture() != nil && len(m.Picture().Data) > 0 {
			return m.Picture().Data, nil
		}
	}
	if p := folderArt(filepath.Dir(full)); p != "" {
		return os.ReadFile(p)
	}
	return nil, os.ErrNotExist
}

// artJPEG: the picture as a JPEG no bigger than artMaxSide; a small JPEG is kept as it is.
func artJPEG(src []byte) ([]byte, error) {
	cfgImg, format, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	if format == "jpeg" && cfgImg.Width <= artMaxSide && cfgImg.Height <= artMaxSide && len(src) <= 512<<10 {
		return src, nil
	}
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("empty picture")
	}
	if w > artMaxSide || h > artMaxSide {
		if w >= h {
			h, w = max(1, h*artMaxSide/w), artMaxSide
		} else {
			w, h = max(1, w*artMaxSide/h), artMaxSide
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src) // (see-through parts: black)
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: artQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// artCached: the path of a song's cached cover, made now if it isn't there or its picture changed; "" if the song has
// none (or it can't be read).
func artCached(t *Track) string {
	stamp := artStamp(t)
	artMu.Lock()
	artLoad()
	e, ok := artIndex[t.ID]
	artMu.Unlock()
	if ok && e.Stamp == stamp {
		p := filepath.Join(artDir(), e.File)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	artMakeMu.Lock()
	defer artMakeMu.Unlock()
	src, err := artSource(t)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(src)
	name := hex.EncodeToString(sum[:12]) + ".jpg"
	p := filepath.Join(artDir(), name)
	if _, err := os.Stat(p); err != nil {
		j, err := artJPEG(src)
		if err != nil {
			logf("cover of %s: %v", t.Path, err)
			return ""
		}
		os.MkdirAll(artDir(), 0755)
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, j, 0644); err != nil || os.Rename(tmp, p) != nil {
			os.Remove(tmp)
			return ""
		}
	}
	artMu.Lock()
	artIndex[t.ID] = artEntry{Stamp: stamp, File: name}
	if !artRunning.Load() { // (the library pass saves once, at its end)
		artSave()
	}
	artMu.Unlock()
	return p
}

// cacheArt makes the covers of every song in the library that has one, and removes those of songs that are gone.
func (a *App) cacheArt() {
	if !artRunning.CompareAndSwap(false, true) {
		return
	}
	defer artRunning.Store(false)
	made, missing := 0, 0
	keepIDs := map[string]bool{}
	for _, t := range a.lib.All() {
		if !t.Art {
			continue
		}
		keepIDs[t.ID] = true
		artMu.Lock()
		artLoad()
		before := artIndex[t.ID]
		artMu.Unlock()
		if artCached(t) == "" {
			missing++
			continue
		}
		artMu.Lock()
		if artIndex[t.ID] != before {
			made++
		}
		artMu.Unlock()
	}
	artMu.Lock()
	used := map[string]bool{}
	for id, e := range artIndex {
		if !keepIDs[id] {
			delete(artIndex, id)
			continue
		}
		used[e.File] = true
	}
	artSave()
	artMu.Unlock()
	ents, _ := os.ReadDir(artDir())
	for _, e := range ents {
		if n := e.Name(); n != "index.json" && !used[n] {
			os.Remove(filepath.Join(artDir(), n))
		}
	}
	if made > 0 || missing > 0 {
		logf("covers: %d made, %d songs' pictures couldn't be read, %d songs' covers ready", made, missing, len(keepIDs)-missing)
	}
}

// artStatus: songs with a cover in the library, and how many of them are cached.
func (a *App) artStatus() map[string]any {
	n, ready := 0, 0
	artMu.Lock()
	artLoad()
	for _, t := range a.lib.All() {
		if !t.Art {
			continue
		}
		n++
		if e, ok := artIndex[t.ID]; ok {
			if _, err := os.Stat(filepath.Join(artDir(), e.File)); err == nil {
				ready++
			}
		}
	}
	artMu.Unlock()
	return map[string]any{"songs": n, "cached": ready, "working": artRunning.Load()}
}
