package main

import (
	"am-discord-bridge/discord"
	"errors"
	"net/http"
	"testing"
	"time"
)

type fakeClient struct {
	cleared int
	online  bool
	fail    bool
	sent    []discord.Activity
}

func (f *fakeClient) Login() error    { f.online = true; return nil }
func (f *fakeClient) Logout()         { f.online = false }
func (f *fakeClient) Connected() bool { return f.online }
func (f *fakeClient) ClearActivity() error {
	f.cleared++
	if f.fail {
		return errors.New("clear")
	}
	return nil
}
func (f *fakeClient) SetActivity(a discord.Activity) error {
	if f.fail {
		return errors.New("write")
	}
	f.sent = append(f.sent, a)
	return nil
}

func TestSeekRepeatAndRetry(t *testing.T) {
	b := NewBridge()
	f := &fakeClient{online: true}
	b.client = f
	b.cache.Set("A", "B", "image")
	track := Track{Name: "song", Artist: "A", Album: "B", Duration: 100.75}
	start := time.Now()
	b.update(track, start)
	if len(f.sent) != 1 || !f.sent[0].Timestamps.End.Equal(start.Add(100750*time.Millisecond)) {
		t.Fatal("wrong end time")
	}
	track.PlayerPosition = 10
	b.update(track, start.Add(10*time.Second))
	if len(f.sent) != 1 {
		t.Fatal("duplicate")
	}
	track.PlayerPosition = 95
	b.update(track, start.Add(20*time.Second))
	if len(f.sent) != 2 {
		t.Fatal("seek missed")
	}
	track.PlayerPosition = 4.25
	b.update(track, start.Add(30*time.Second))
	if len(f.sent) != 3 {
		t.Fatal("repeat missed")
	}
	f.fail = true
	b.update(track, start.Add(40*time.Second))
	if f.online || b.lastTrack != nil {
		t.Fatal("failed update retained")
	}
	f.fail = false
	f.Login()
	b.update(track, start.Add(40*time.Second))
	if len(f.sent) != 4 {
		t.Fatal("retry missed")
	}
	f.fail = true
	b.clear(StatePaused)
	if f.online || b.lastTrack != nil {
		t.Fatal("failed clear retained")
	}
}

type slowTransport struct{ started, stopped chan struct{} }

func (s slowTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	<-r.Context().Done()
	select {
	case s.stopped <- struct{}{}:
	default:
	}
	return nil, r.Context().Err()
}
func TestArtworkDoesNotBlock(t *testing.T) {
	b := NewBridge()
	slow := slowTransport{make(chan struct{}, 1), make(chan struct{}, 1)}
	b.httpClient = &http.Client{Transport: slow}

	f := &fakeClient{online: true}
	b.client = f
	track := Track{Artist: "A", Album: "B", Duration: 180}
	start := time.Now()
	b.update(track, start)
	if len(f.sent) != 1 || time.Since(start) > time.Second {
		t.Fatal("blocked on artwork")
	}
	select {
	case <-slow.started:
	case <-time.After(time.Second):
		t.Fatal("missing lookup")
	}
	b.cache.Set("A", "B", "image")
	track.PlayerPosition = 10
	b.update(track, start.Add(10*time.Second))
	if len(f.sent) != 2 || f.sent[1].LargeImage != "image" || !f.sent[1].Timestamps.End.Equal(start.Add(180*time.Second)) {
		t.Fatal("artwork changed timing")
	}
	b.clear(StatePaused)
	select {
	case <-slow.stopped:
	case <-time.After(time.Second):
		t.Fatal("lookup not cancelled")
	}
}
