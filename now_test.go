package main

import (
	"testing"
	"time"
)

// nowRev: the same song moving on keeps its rev; a pause, a seek, a new song or the volume change it.
func TestNowRev(t *testing.T) {
	revStart = map[string]int{}
	n := NowPlaying{Room: "Living Room", State: "playing", Title: "A", Artist: "B", Album: "C", Position: 10, Duration: 200, Volume: 20}
	r0 := nowRev(n)
	if len(r0) != 12 {
		t.Fatalf("rev %q: want 12 hex digits", r0)
	}
	time.Sleep(1100 * time.Millisecond)
	n.Position = 11 // a second on, playing: the same
	if r := nowRev(n); r != r0 {
		t.Fatalf("moving on changed the rev: %s -> %s", r0, r)
	}
	n.Position = 90 // a seek
	r1 := nowRev(n)
	if r1 == r0 {
		t.Fatal("a seek kept the rev")
	}
	n.State = "paused"
	r2 := nowRev(n)
	if r2 == r1 {
		t.Fatal("a pause kept the rev")
	}
	if r := nowRev(n); r != r2 {
		t.Fatal("paused, asked again: the rev changed")
	}
	n.State, n.Title = "playing", "Another"
	if r := nowRev(n); r == r2 {
		t.Fatal("a new song kept the rev")
	}
	r3 := nowRev(n)
	n.Volume = 30
	if r := nowRev(n); r == r3 {
		t.Fatal("the volume kept the rev")
	}
}
