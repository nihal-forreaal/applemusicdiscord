package discord

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestFragmentedFrame(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go func() {
		defer b.Close()
		for _, v := range []byte{1, 0, 0, 0, 3, 0, 0, 0, 97, 98, 99} {
			b.Write([]byte{v})
		}
	}()
	op, data, err := receive(a)
	if err != nil || op != 1 || string(data) != "abc" {
		t.Fatal(op, data, err)
	}
}
func TestTruncatedFrame(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go func() { defer b.Close(); b.Write([]byte{1, 0, 0, 0, 5, 0, 0, 0, 97}) }()
	if _, _, err := receive(a); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

func TestDiscordRestart(t *testing.T) {
	c := NewClient("123")
	defer c.Logout()
	for i := 0; i < 2; i++ {
		a, b := net.Pipe()
		stop := make(chan struct{})
		go func() {
			defer b.Close()
			if _, _, err := receive(b); err != nil {
				return
			}
			send(b, 1, []byte(`{"evt":"READY"}`))
			_, data, err := receive(b)
			if err != nil {
				return
			}
			var req frame
			if json.Unmarshal(data, &req) != nil {
				return
			}
			reply, _ := json.Marshal(response{Nonce: req.Nonce})
			send(b, 1, reply)
			<-stop
		}()
		if err := c.start(a); err != nil {
			t.Fatal(err)
		}
		err := c.SetActivity(Activity{Details: "song"})
		close(stop)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-c.done:
		case <-time.After(time.Second):
			t.Fatal("missed disconnect")
		}
		if c.Connected() {
			t.Fatal("stale connection")
		}
		c.Logout()
	}
}
