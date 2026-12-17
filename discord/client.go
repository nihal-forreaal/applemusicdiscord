// Local Discord RPC client with Activity Type support
// Based on github.com/hugolgst/rich-go but extended with Type field for Activity Type 2 (Listening)

package discord

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

// Activity Types
const (
	ActivityTypePlaying   = 0 // "Playing {name}"
	ActivityTypeStreaming = 1 // "Streaming {details}"
	ActivityTypeListening = 2 // "Listening to {name}"
	ActivityTypeWatching  = 3 // "Watching {name}"
	ActivityTypeCompeting = 5 // "Competing in {name}"
)

// Activity holds the data for discord rich presence
type Activity struct {
	Type       int    // Activity type (0=Playing, 2=Listening, etc.)
	Details    string // What the player is currently doing
	State      string // The user's current party status
	LargeImage string // Large image URL or asset key
	LargeText  string // Text displayed when hovering over large image
	SmallImage string // Small image URL or asset key
	SmallText  string // Text displayed when hovering over small image
	Timestamps *Timestamps
	Buttons    []*Button
}

// Timestamps holds unix timestamps for start and/or end
type Timestamps struct {
	Start *time.Time
	End   *time.Time
}

// Button holds a clickable button
type Button struct {
	Label string
	Url   string
}

// Internal payload structures
type handshake struct {
	V        int    `json:"v"`
	ClientId string `json:"client_id"`
}

type frame struct {
	Cmd   string `json:"cmd"`
	Args  args   `json:"args"`
	Nonce string `json:"nonce"`
}

type args struct {
	Pid      int              `json:"pid"`
	Activity *payloadActivity `json:"activity"`
}

type payloadActivity struct {
	Type       int                `json:"type"` // This is the key addition!
	Details    string             `json:"details,omitempty"`
	State      string             `json:"state,omitempty"`
	Assets     payloadAssets      `json:"assets,omitempty"`
	Timestamps *payloadTimestamps `json:"timestamps,omitempty"`
	Buttons    []*payloadButton   `json:"buttons,omitempty"`
}

type payloadAssets struct {
	LargeImage string `json:"large_image,omitempty"`
	LargeText  string `json:"large_text,omitempty"`
	SmallImage string `json:"small_image,omitempty"`
	SmallText  string `json:"small_text,omitempty"`
}

type payloadTimestamps struct {
	Start *uint64 `json:"start,omitempty"`
	End   *uint64 `json:"end,omitempty"`
}

type payloadButton struct {
	Label string `json:"label,omitempty"`
	Url   string `json:"url,omitempty"`
}

const rpcTimeout = 5 * time.Second

type response struct {
	Event string `json:"evt"`
	Nonce string `json:"nonce"`
}

// Client serializes activity requests on the polling goroutine.
type Client struct {
	clientID string
	conn     net.Conn
	replies  chan response
	done     chan struct{}
}

func NewClient(id string) *Client { return &Client{clientID: id} }

func (c *Client) Connected() bool {
	if c.conn == nil {
		return false
	}
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

func (c *Client) Login() error {
	if c.Connected() {
		return nil
	}
	c.Logout()
	conn, err := openSocket()
	if err != nil {
		return err
	}
	if err = c.start(conn); err != nil {
		conn.Close()
		return err
	}
	return nil
}

func (c *Client) start(conn net.Conn) error {
	if err := conn.SetDeadline(time.Now().Add(rpcTimeout)); err != nil {
		return err
	}
	payload, err := json.Marshal(handshake{1, c.clientID})
	if err != nil {
		return err
	}
	if err = send(conn, 0, payload); err != nil {
		return err
	}
	op, data, err := receive(conn)
	if err != nil {
		return fmt.Errorf("handshake: %w", err)
	}
	var ready response
	if op != 1 || json.Unmarshal(data, &ready) != nil || ready.Event != "READY" {
		return fmt.Errorf("Discord rejected handshake")
	}
	if err = conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	c.conn = conn
	c.replies = make(chan response, 1)
	c.done = make(chan struct{})
	go readReplies(conn, c.replies, c.done)
	return nil
}

// Drain replies and detect a Discord restart even during an unchanged track.
func readReplies(conn net.Conn, replies chan<- response, done chan<- struct{}) {
	defer close(done)
	defer conn.Close()
	for {
		op, data, err := receive(conn)
		if err != nil {
			return
		}
		switch op {
		case 1:
			var r response
			if json.Unmarshal(data, &r) != nil {
				return
			}
			if r.Nonce != "" {
				select {
				case replies <- r:
				default:
					return
				}
			}
		case 3:
			if send(conn, 4, data) != nil {
				return
			}
		case 2:
			return
		}
	}
}

func (c *Client) Logout() {
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

func (c *Client) request(activity *payloadActivity) error {
	if !c.Connected() {
		return fmt.Errorf("Discord disconnected")
	}
	id := nonce()
	payload, err := json.Marshal(frame{Cmd: "SET_ACTIVITY", Args: args{os.Getpid(), activity}, Nonce: id})
	if err != nil {
		return err
	}
	deadline := time.Now().Add(rpcTimeout)
	if err = c.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	if err = send(c.conn, 1, payload); err != nil {
		return err
	}
	if err = c.conn.SetWriteDeadline(time.Time{}); err != nil {
		return err
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-c.done:
		return fmt.Errorf("Discord disconnected")
	case <-timer.C:
		return fmt.Errorf("Discord response timed out")
	case r := <-c.replies:
		if r.Nonce != id || r.Event == "ERROR" {
			return fmt.Errorf("Discord rejected activity")
		}
		return nil
	}
}

// SetActivity updates the Discord Rich Presence
func (c *Client) SetActivity(activity Activity) error {
	// Map activity to payload
	pa := &payloadActivity{
		Type:    activity.Type,
		Details: activity.Details,
		State:   activity.State,
		Assets: payloadAssets{
			LargeImage: activity.LargeImage,
			LargeText:  activity.LargeText,
			SmallImage: activity.SmallImage,
			SmallText:  activity.SmallText,
		},
	}

	if activity.Timestamps != nil {
		pa.Timestamps = &payloadTimestamps{}
		if activity.Timestamps.Start != nil {
			start := uint64(activity.Timestamps.Start.UnixMilli())
			pa.Timestamps.Start = &start
		}
		if activity.Timestamps.End != nil {
			end := uint64(activity.Timestamps.End.UnixMilli())
			pa.Timestamps.End = &end
		}
	}

	for _, btn := range activity.Buttons {
		pa.Buttons = append(pa.Buttons, &payloadButton{
			Label: btn.Label,
			Url:   btn.Url,
		})
	}

	return c.request(pa)
}

func (c *Client) ClearActivity() error { return c.request(nil) }

func send(conn net.Conn, opcode uint32, payload []byte) error {
	frame := make([]byte, 8+len(payload))
	binary.LittleEndian.PutUint32(frame, opcode)
	binary.LittleEndian.PutUint32(frame[4:], uint32(len(payload)))
	copy(frame[8:], payload)
	_, err := conn.Write(frame)
	return err
}

func receive(conn net.Conn) (uint32, []byte, error) {
	var header [8]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return 0, nil, err
	}
	length := binary.LittleEndian.Uint32(header[4:])
	if length > 1<<20 {
		return 0, nil, fmt.Errorf("oversized Discord frame")
	}
	data := make([]byte, length)
	_, err := io.ReadFull(conn, data)
	return binary.LittleEndian.Uint32(header[:]), data, err
}

// nonce generates a random nonce for RPC requests
func nonce() string {
	buf := make([]byte, 16)
	rand.Read(buf)
	buf[6] = (buf[6] & 0x0f) | 0x40
	return fmt.Sprintf("%x-%x-%x-%x-%x", buf[0:4], buf[4:6], buf[6:8], buf[8:10], buf[10:])
}

// openSocket connects to the Discord IPC socket (macOS/Linux)
func openSocket() (net.Conn, error) {
	// Try different socket paths
	tmpDirs := []string{
		os.Getenv("XDG_RUNTIME_DIR"),
		os.Getenv("TMPDIR"),
		os.Getenv("TMP"),
		os.Getenv("TEMP"),
		"/tmp",
	}

	for _, tmpDir := range tmpDirs {
		if tmpDir == "" {
			continue
		}
		for i := 0; i < 10; i++ {
			path := fmt.Sprintf("%s/discord-ipc-%d", tmpDir, i)
			conn, err := net.DialTimeout("unix", path, rpcTimeout)
			if err == nil {
				return conn, nil
			}
		}
	}

	return nil, fmt.Errorf("Discord IPC socket not found")
}
