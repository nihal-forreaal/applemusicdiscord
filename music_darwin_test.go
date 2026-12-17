package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Execute the same JavaScript under macOS automation without requiring a
// signed-in Music library or prompting the test runner for access.
func TestMusicAutomation(t *testing.T) {
	const music = `({
 running:()=>true, playerState:()=>"playing", playerPosition:()=>12.25,
 currentTrack:()=>({name:()=>"A|||B",artist:()=>"Artist",album:()=>"Album",duration:()=>100.5})
 })`
	script := strings.Replace(musicScript, `Application("Music")`, music, 1)
	state, track, err := runMusicScript(t.Context(), script)
	if err != nil || state != StatePlaying || track.Name != "A|||B" || track.PlayerPosition != 12.25 || track.Duration != 100.5 {
		t.Fatal(state, track, err)
	}
}

func TestMusicTimeout(t *testing.T) {
	start := time.Now()
	_, _, err := runMusicScript(t.Context(), `delay(30)`)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 9*time.Second {
		t.Fatal("timeout failed", err, time.Since(start))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := runMusicScript(ctx, musicScript); !errors.Is(err, context.Canceled) {
		t.Fatal("shutdown failed", err)
	}
}
