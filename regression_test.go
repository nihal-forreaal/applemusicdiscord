package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMusicJSON(t *testing.T) {
	state, track, err := parseMusic([]byte(`{"state":"playing","name":"One|||Two\n\"Three\"","artist":"A|B","album":"音楽","duration":180.5,"playerPosition":0.25}`))
	if err != nil || state != StatePlaying || track.Name != "One|||Two\n\"Three\"" || track.Album != "音楽" || track.Artist != "A|B" || track.Duration != 180.5 || track.PlayerPosition != 0.25 {
		t.Fatal(state, track, err)
	}
	for _, bad := range []string{`{"state":"playing","name":"Track","duration":3}`, `{"state":"playing","name":"Song","duration":null,"playerPosition":0}`, `invalid`} {
		if _, _, err := parseMusic([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestReadFailureClearsAndRecovers(t *testing.T) {
	b := NewBridge()
	f := &fakeClient{online: true}
	b.client = f
	b.cache.Set("a", "b", "art")
	track := Track{Name: "song", Artist: "a", Album: "b", Duration: 100}
	good := func(context.Context) (PlayerState, Track, error) { return StatePlaying, track, nil }
	bad := func(context.Context) (PlayerState, Track, error) {
		return StateNotRunning, Track{}, context.DeadlineExceeded
	}
	b.poll(t.Context(), good)
	b.poll(t.Context(), bad)
	b.poll(t.Context(), bad)
	if f.cleared != 1 || b.lastTrack != nil || b.lastState == StatePlaying {
		t.Fatal("stale activity or duplicate clear")
	}
	b.poll(t.Context(), good)
	if len(f.sent) != 2 {
		t.Fatal("same song was not restored")
	}
}

func TestAlbumKey(t *testing.T) {
	c := NewArtworkCache()
	c.Set("a|b", "c", "first")
	c.Set("a", "b|c", "second")
	if url, _ := c.Get("a|b", "c"); url != "first" {
		t.Fatal(url)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func albums() *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"results":[
 {"artistName":"A","collectionName":"Another","artworkUrl100":"wrong-album"},
 {"artistName":"Another","collectionName":"B","artworkUrl100":"wrong-artist"},
 {"artistName":"A","collectionName":"B","artworkUrl100":"https://example.org/100x100bb.jpg"}]}`))}
}
func TestUnrelatedArtwork(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return albums(), nil })}
	for _, in := range [][2]string{{"A", "Missing"}, {"Missing", "B"}, {"A", ""}, {"", "B"}} {
		if url, err := FetchArtworkURL(t.Context(), client, in[0], in[1]); err == nil || url != "" {
			t.Fatalf("incorrect match %v %q", in, url)
		}
	}
}

func TestRetryArtworkDuringPlayback(t *testing.T) {
	b := NewBridge()
	defer b.stopArtwork()
	f := &fakeClient{online: true}
	b.client = f
	var calls atomic.Int32
	finished := make(chan context.Context, 3)
	b.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		finished <- r.Context()
		if calls.Add(1) == 1 {
			return nil, errors.New("offline")
		}
		return albums(), nil
	})}
	wait := func() {
		t.Helper()
		select {
		case ctx := <-finished:
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("lookup not completed")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing lookup")
		}
	}
	start := time.Now()
	poll := func(seconds int) {
		b.update(Track{Name: "Song", Artist: "a", Album: "B", Duration: 180, PlayerPosition: float64(seconds)}, start.Add(time.Duration(seconds)*time.Second))
	}
	poll(0)
	wait()
	poll(10)
	poll(20)
	if calls.Load() != 1 || len(f.sent) != 1 {
		t.Fatal("early retry")
	}
	poll(30)
	wait()
	poll(40)
	poll(80)
	if calls.Load() != 2 || len(f.sent) != 2 || f.sent[1].LargeImage != "https://example.org/600x600bb.jpg" || !f.sent[1].Timestamps.End.Equal(start.Add(180*time.Second)) {
		t.Fatal("artwork retry or timing failed")
	}
}
