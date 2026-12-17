// Apple Music Discord Bridge
// A high-performance, ultra-lightweight macOS CLI daemon that bridges
// Apple Music metadata to Discord Rich Presence (RPC).
//
// Architecture:
//   - Polls macOS Music app via osascript every 10 seconds
//   - Fetches album artwork from iTunes Search API with in-memory caching
//   - Uses Discord Activity Type 2 (Listening) for native "Listening to" badge
//   - Resynchronizes EndTimestamp on playback changes for efficient progress bar rendering
//
// Build: go build -ldflags="-s -w" -o am-bridge
// Run:   ./am-bridge

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"

	"os/exec"
	"os/signal"

	"strings"
	"sync"
	"syscall"
	"time"

	"am-discord-bridge/discord"
)

// ============================================================================
// Configuration
// ============================================================================

const (
	// DiscordAppID - Create yours at https://discord.com/developers/applications
	DiscordAppID = "1463599058189946981"

	// PollInterval - How often to check Apple Music state
	PollInterval = 10 * time.Second

	// APITimeout - HTTP timeout for iTunes Search API
	APITimeout = 15 * time.Second

	// iTunesSearchURL - Base URL for artwork lookups
	iTunesSearchURL = "https://itunes.apple.com/search"
)

// ============================================================================
// Data Structures
// ============================================================================

// PlayerState represents the current state of the Music app
type PlayerState int

const (
	StateNotRunning PlayerState = iota
	StatePaused
	StatePlaying
)

func (s PlayerState) String() string {
	switch s {
	case StatePlaying:
		return "Playing"
	case StatePaused:
		return "Paused"
	case StateNotRunning:
		return "Not Running"
	default:
		return "Unknown"
	}
}

// Track holds the metadata extracted from Apple Music
type Track struct {
	Name           string
	Artist         string
	Album          string
	Duration       float64 // seconds
	PlayerPosition float64 // seconds
}

// Equals checks if two tracks are the same (ignoring position)
func (t Track) Equals(other Track) bool {
	return t.Name == other.Name &&
		t.Artist == other.Artist &&
		t.Album == other.Album
}

// iTunesSearchResult represents the API response structure
type iTunesSearchResult struct {
	Results []struct {
		Artist        string `json:"artistName"`
		Album         string `json:"collectionName"`
		ArtworkURL100 string `json:"artworkUrl100"`
	} `json:"results"`
}

// ============================================================================
// Artwork Cache (Thread-Safe)
// ============================================================================

type albumKey struct{ artist, album string }

// ArtworkCache provides thread-safe caching for iTunes artwork URLs
type ArtworkCache struct {
	mu    sync.RWMutex
	cache map[albumKey]string
}

// NewArtworkCache creates a new artwork cache instance
func NewArtworkCache() *ArtworkCache {
	return &ArtworkCache{
		cache: make(map[albumKey]string),
	}
}

// Get retrieves a cached artwork URL if available
func (c *ArtworkCache) Get(artist, album string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	url, exists := c.cache[albumKey{artist, album}]
	return url, exists
}

// Set stores an artwork URL in the cache
func (c *ArtworkCache) Set(artist, album, artworkURL string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cache[albumKey{artist, album}] = artworkURL
}

// ============================================================================
// Music automation
// ============================================================================

// JavaScript for Automation serializes numbers independently of macOS locale.
// Read one snapshot instead of assembling fields with a reserved separator.
const musicScript = `
function snapshot(music) {
    if (!music.running()) return {state: "stopped"};
    const state = music.playerState();
    if (state !== "playing") return {state: state};
    const track = music.currentTrack();
    return {
        state: state, name: track.name(), artist: track.artist() || "",
        album: track.album() || "", duration: track.duration(),
        playerPosition: music.playerPosition()
    };
}
JSON.stringify(snapshot(Application("Music")));
`

func readMusic(ctx context.Context) (PlayerState, Track, error) {
	return runMusicScript(ctx, musicScript)
}

func runMusicScript(ctx context.Context, script string) (PlayerState, Track, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", script)
	cmd.WaitDelay = time.Second
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return StateNotRunning, Track{}, ctx.Err()
	}
	if err != nil {
		return StateNotRunning, Track{}, err
	}
	return parseMusic(data)
}

func parseMusic(data []byte) (PlayerState, Track, error) {
	var info struct {
		State                    string
		Name, Artist, Album      string
		Duration, PlayerPosition *float64
	}
	if err := json.Unmarshal(data, &info); err != nil {
		return StateNotRunning, Track{}, err
	}
	switch info.State {
	case "paused":
		return StatePaused, Track{}, nil
	case "playing":
		if strings.TrimSpace(info.Name) == "" || info.Duration == nil || info.PlayerPosition == nil || *info.Duration <= 0 || *info.PlayerPosition < 0 {
			return StateNotRunning, Track{}, fmt.Errorf("incomplete Music metadata")
		}
		return StatePlaying, Track{Name: info.Name, Artist: info.Artist, Album: info.Album, Duration: *info.Duration, PlayerPosition: *info.PlayerPosition}, nil
	default:
		return StateNotRunning, Track{}, nil
	}
}

// ============================================================================
// iTunes API Client
// ============================================================================

// FetchArtworkURL accepts only a matching artist and album, even when the
// search ranks another release first.
func FetchArtworkURL(ctx context.Context, client *http.Client, artist, album string) (string, error) {
	artist = strings.TrimSpace(artist)
	album = strings.TrimSpace(album)
	if artist == "" || album == "" {
		return "", fmt.Errorf("missing artist or album")
	}
	query := artist + " " + strings.TrimSuffix(album, " - Single")
	params := url.Values{}
	params.Set("term", query)
	params.Set("media", "music")
	params.Set("entity", "album")
	params.Set("limit", "10")

	requestURL := fmt.Sprintf("%s?%s", iTunesSearchURL, params.Encode())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}

	var result iTunesSearchResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}

	for _, item := range result.Results {
		if strings.EqualFold(strings.TrimSpace(item.Artist), artist) && strings.EqualFold(strings.TrimSpace(item.Album), album) && item.ArtworkURL100 != "" {
			return strings.Replace(item.ArtworkURL100, "100x100bb", "600x600bb", 1), nil
		}
	}
	return "", fmt.Errorf("no matching album")
}

// ============================================================================
// Discord RPC Bridge
// ============================================================================

// The polling loop owns bridge state. Only artwork lookups run separately.
type presenceClient interface {
	Login() error
	Logout()
	Connected() bool
	SetActivity(discord.Activity) error
	ClearActivity() error
}

type Bridge struct {
	httpClient     *http.Client
	cache          *ArtworkCache
	client         presenceClient
	lastTrack      *Track
	lastState      PlayerState
	end            time.Time
	sentArtwork    string
	cancelArtwork  context.CancelFunc
	retryArtworkAt time.Time
}

func NewBridge() *Bridge {
	return &Bridge{httpClient: &http.Client{Timeout: APITimeout}, cache: NewArtworkCache(), client: discord.NewClient(DiscordAppID)}
}

func (b *Bridge) stopArtwork() {
	b.retryArtworkAt = time.Time{}
	if b.cancelArtwork != nil {
		b.cancelArtwork()
		b.cancelArtwork = nil
	}
}

func (b *Bridge) disconnect() {
	b.stopArtwork()
	b.client.Logout()
	b.lastTrack = nil
	b.lastState = StateNotRunning
}

func (b *Bridge) clear(state PlayerState) {
	b.stopArtwork()
	if b.lastState == StatePlaying {
		if err := b.client.ClearActivity(); err != nil {
			log.Printf("Clear presence failed: %v", err)
			b.disconnect()
			return
		}
	}
	b.lastTrack = nil
	b.lastState = state
}

func (b *Bridge) update(track Track, sampled time.Time) {
	changed := b.lastTrack == nil || !track.Equals(*b.lastTrack)
	art, cached := b.cache.Get(track.Artist, track.Album)
	if changed {
		b.stopArtwork()
	}
	// The retry interval exceeds the request deadline. A change of track
	// cancels the previous lookup and allows a new one immediately.
	if !cached && track.Artist != "" && track.Album != "" && !sampled.Before(b.retryArtworkAt) {
		b.stopArtwork()
		b.retryArtworkAt = sampled.Add(30 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), APITimeout)
		b.cancelArtwork = cancel
		go func(client *http.Client) {
			defer cancel()
			if url, err := FetchArtworkURL(ctx, client, track.Artist, track.Album); err == nil && ctx.Err() == nil {
				b.cache.Set(track.Artist, track.Album, url)
			}
		}(b.httpClient)
	}
	// Compare predicted end times so ordinary playback does not trigger a write.
	end := sampled.Add(time.Duration((track.Duration - track.PlayerPosition) * float64(time.Second)))
	if !changed && art == b.sentArtwork && end.Sub(b.end).Abs() < 2*time.Second {
		return
	}
	activity := discord.Activity{
		Type: discord.ActivityTypeListening, Details: track.Name, State: "by " + track.Artist,
		LargeImage: art, LargeText: track.Album, Timestamps: &discord.Timestamps{End: &end},
	}
	if err := b.client.SetActivity(activity); err != nil {
		log.Printf("Update failed: %v", err)
		b.disconnect()
		return
	}
	b.lastTrack = &track
	b.lastState = StatePlaying
	b.end = end
	b.sentArtwork = art
	log.Printf("Now playing: %s - %s", track.Name, track.Artist)
}

// Main Application Loop
// ============================================================================

func main() {
	log.SetFlags(log.Ltime)
	log.Println("🍎 Apple Music Discord Bridge starting...")

	bridge := NewBridge()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ticker := time.NewTicker(PollInterval)
	defer ticker.Stop()
	defer bridge.disconnect()
	defer bridge.clear(StateNotRunning)
	for ctx.Err() == nil {
		bridge.poll(ctx, readMusic)
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func (b *Bridge) poll(ctx context.Context, read func(context.Context) (PlayerState, Track, error)) {
	if !b.client.Connected() {
		b.disconnect()
		if err := b.client.Login(); err != nil {
			return
		}
	}
	state, track, err := read(ctx)
	if err != nil {
		log.Printf("Cannot read Music: %v", err)
		b.clear(StateNotRunning)
		return
	}
	if state != StatePlaying {
		b.clear(state)
		return
	}
	b.update(track, time.Now())
}
