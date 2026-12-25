package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestArtJPEGShrinksBigPNG(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3000, 2000))
	for y := 0; y < 2000; y += 7 {
		for x := 0; x < 3000; x++ {
			img.Set(x, y, color.NRGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	out, err := artJPEG(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	c, f, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || f != "jpeg" || c.Width != 800 || c.Height != 533 {
		t.Fatalf("got %s %dx%d %v", f, c.Width, c.Height, err)
	}
}

func TestArtJPEGKeepsSmallJPEG(t *testing.T) {
	var b bytes.Buffer
	jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 500, 500)), nil)
	out, err := artJPEG(b.Bytes())
	if err != nil || !bytes.Equal(out, b.Bytes()) {
		t.Fatalf("small JPEG changed (%v)", err)
	}
}
