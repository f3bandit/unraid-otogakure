package main

import (
	"io"
	"os"
	"testing"

	"github.com/mewkiz/flac"
)

// OTO_HIRES_TEST=<96 kHz flac> go test -run TestDownsample
func TestDownsample(t *testing.T) {
	in := os.Getenv("OTO_HIRES_TEST")
	if in == "" {
		t.Skip("no test file")
	}
	out := t.TempDir() + "/out.flac"
	if err := downsampleFLAC(in, out); err != nil {
		t.Fatal(err)
	}
	src, _ := flac.Open(in)
	defer src.Close()
	s, err := flac.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n uint64
	var peak int32
	for {
		fr, err := s.ParseNext()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range fr.Subframes[0].Samples {
			if v > peak {
				peak = v
			}
		}
		n += uint64(fr.BlockSize)
	}
	st, _ := os.Stat(out)
	t.Logf("in %d Hz %d-bit %d samples; out %d Hz %d-bit %d samples (header %d), %d bytes, peak %d",
		src.Info.SampleRate, src.Info.BitsPerSample, src.Info.NSamples,
		s.Info.SampleRate, s.Info.BitsPerSample, n, s.Info.NSamples, st.Size(), peak)
	if s.Info.SampleRate > 48000 || s.Info.BitsPerSample > 24 || n == 0 || peak == 0 {
		t.Fatal("bad output")
	}
}
