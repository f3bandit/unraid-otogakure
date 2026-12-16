// Otogakure: hi-res FLAC (above 48 kHz) converted to 24-bit / 48 kHz (or 44.1 kHz) FLAC for the
// speakers, which top out at 48 kHz. The originals are never touched: the copies are kept in the
// data folder and served to the speakers over HTTP. All in Go, nothing else installed.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
)

var (
	convMu  sync.Mutex  // one conversion at a time keeps the NAS responsive
	prepRun atomic.Bool // a scan's conversion pass is running
)

func cachePath(t *Track) string {
	return filepath.Join(getCfg().DataDir, "hires", t.ID+".flac")
}

// converted: the playable copy of a hi-res track, made now if it isn't there yet.
func converted(t *Track) (string, error) {
	out := cachePath(t)
	if st, err := os.Stat(out); err == nil && st.ModTime().Unix() >= t.MTime {
		return out, nil
	}
	convMu.Lock()
	defer convMu.Unlock()
	if st, err := os.Stat(out); err == nil && st.ModTime().Unix() >= t.MTime {
		return out, nil
	}
	os.MkdirAll(filepath.Dir(out), 0755)
	tmp := out + ".tmp"
	if err := downsampleFLAC(t.File(), tmp); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return out, os.Rename(tmp, out)
}

// target rate: the same family as the source (96/192 kHz -> 48 kHz, 88.2/176.4 kHz -> 44.1 kHz).
func targetRate(in uint32) (uint32, int, error) {
	if in <= 48000 {
		return in, 1, nil // rate is fine, only the bit depth comes down
	}
	for _, base := range []uint32{48000, 44100} {
		if in > base && in%base == 0 {
			return base, int(in / base), nil
		}
	}
	return 0, 0, fmt.Errorf("can't convert %d Hz", in)
}

// lowpass: windowed-sinc filter for decimating by k (cutoff a little under the new Nyquist).
func lowpass(k int) []float64 {
	if k == 1 {
		return []float64{1}
	}
	n := 48*k + 1
	fc := 0.45 / float64(k)
	h := make([]float64, n)
	m := float64(n-1) / 2
	var sum float64
	for i := range h {
		x := float64(i) - m
		s := 2 * fc
		if x != 0 {
			s = math.Sin(2*math.Pi*fc*x) / (math.Pi * x)
		}
		w := 0.42 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n-1)) + 0.08*math.Cos(4*math.Pi*float64(i)/float64(n-1)) // Blackman
		h[i] = s * w
		sum += h[i]
	}
	for i := range h {
		h[i] /= sum
	}
	return h
}

func downsampleFLAC(in, out string) error {
	src, err := flac.Open(in)
	if err != nil {
		return err
	}
	defer src.Close()
	info := src.Info
	rate, k, err := targetRate(info.SampleRate)
	if err != nil {
		return err
	}
	bits := info.BitsPerSample
	if bits > 24 {
		bits = 24
	}
	nch := int(info.NChannels)
	h := lowpass(k)
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	oi := &meta.StreamInfo{BlockSizeMin: 4096, BlockSizeMax: 4096, SampleRate: rate, NChannels: info.NChannels,
		BitsPerSample: bits, NSamples: info.NSamples / uint64(k)}
	enc, err := flac.NewEncoder(f, oi)
	if err != nil {
		return err
	}
	enc.EnablePredictionAnalysis(true)

	shift := int(info.BitsPerSample) - int(bits)
	maxv, minv := float64(int64(1)<<(bits-1)-1), -float64(int64(1)<<(bits-1))
	hist := make([][]float64, nch) // input samples not yet consumed (plus the filter's look-back)
	for c := range hist {
		hist[c] = make([]float64, len(h)-1) // start with silence before the first sample
	}
	phase := 0 // index into hist of the next output's newest input sample, relative to the filter
	outBuf := make([][]int32, nch)
	var num uint64
	flush := func(final bool) error {
		for len(outBuf[0]) >= 4096 || (final && len(outBuf[0]) > 0) {
			n := min(4096, len(outBuf[0]))
			fr := &frame.Frame{Header: frame.Header{HasFixedBlockSize: true, BlockSize: uint16(n), SampleRate: rate,
				Channels: channelsFor(nch), BitsPerSample: bits, Num: num}}
			for c := 0; c < nch; c++ {
				fr.Subframes = append(fr.Subframes, &frame.Subframe{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim},
					Samples: append([]int32{}, outBuf[c][:n]...), NSamples: n})
				outBuf[c] = outBuf[c][n:]
			}
			if err := enc.WriteFrame(fr); err != nil {
				return err
			}
			num++
		}
		return nil
	}
	for {
		fr, err := src.ParseNext()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		for c := 0; c < nch; c++ {
			for _, s := range fr.Subframes[c].Samples {
				hist[c] = append(hist[c], float64(s))
			}
		}
		// produce every output whose filter window is complete
		for phase+len(h) <= len(hist[0]) {
			for c := 0; c < nch; c++ {
				var acc float64
				win := hist[c][phase : phase+len(h)]
				for i, hv := range h {
					acc += hv * win[i]
				}
				if shift > 0 {
					acc /= float64(int64(1) << shift)
				}
				outBuf[c] = append(outBuf[c], int32(math.Round(math.Max(minv, math.Min(maxv, acc)))))
			}
			phase += k
		}
		// drop consumed input, keeping the look-back
		if phase > 0 {
			for c := range hist {
				hist[c] = append(hist[c][:0], hist[c][phase:]...)
			}
			phase = 0
		}
		if err := flush(false); err != nil {
			return err
		}
	}
	if err := flush(true); err != nil {
		return err
	}
	return enc.Close()
}

func channelsFor(n int) frame.Channels {
	switch n {
	case 1:
		return frame.ChannelsMono
	case 2:
		return frame.ChannelsLR
	case 3:
		return frame.ChannelsLRC
	case 4:
		return frame.ChannelsLRLsRs
	case 5:
		return frame.ChannelsLRCLsRs
	case 6:
		return frame.ChannelsLRCLfeLsRs
	}
	return frame.ChannelsLR
}

// stream serves a converted copy to the speakers (plain HTTP port; supports seeking).
func (a *App) stream(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/stream/"), ".flac")
	t := a.lib.Get(id)
	if t == nil || !t.HiRes {
		http.NotFound(w, r)
		return
	}
	p, err := converted(t)
	if err != nil {
		logf("convert %s: %v", t.Path, err)
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "audio/flac")
	http.ServeFile(w, r, p)
}

// prepareHiRes converts the hi-res songs ahead of time, so they start right away when played,
// and removes copies of songs no longer in the library.
func (a *App) prepareHiRes() {
	if !prepRun.CompareAndSwap(false, true) {
		return
	}
	defer prepRun.Store(false)
	keep := map[string]bool{}
	made := 0
	for _, t := range a.lib.All() {
		if !t.HiRes {
			continue
		}
		keep[t.ID+".flac"] = true
		if st, err := os.Stat(cachePath(t)); err == nil && st.ModTime().Unix() >= t.MTime {
			continue
		}
		if _, err := converted(t); err != nil {
			logf("convert %s: %v", t.Path, err)
			continue
		}
		made++
	}
	if made > 0 {
		logf("converted %d hi-res songs for the speakers", made)
	}
	dir := filepath.Join(getCfg().DataDir, "hires")
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if !keep[e.Name()] {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
