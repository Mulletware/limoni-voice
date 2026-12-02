package main

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/thebanri/limoni-voice/internal/engine"
	"github.com/thebanri/limoni-voice/internal/p2p"
	"github.com/thebanri/limoni-voice/internal/relay"
)

func quietLogger() *slog.Logger {
	if os.Getenv("LIMONI_TEST_LOG") != "" {
		return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestHeadlessRelayURL(t *testing.T) {
	for _, tc := range []struct{ setting, want string }{
		{"", "ws://127.0.0.1:27850/ws"},
		{" LAN ", ""},
		{"off", ""},
		{"ws://10.0.0.5:27850/ws", "ws://10.0.0.5:27850/ws"},
	} {
		if got := headlessRelayURL(tc.setting, "27850"); got != tc.want {
			t.Errorf("headlessRelayURL(%q) = %q, want %q", tc.setting, got, tc.want)
		}
	}
}

func TestHeadlessHostKeepsTheRoomOpen(t *testing.T) {
	srv := relay.New(relay.Config{Logger: quietLogger()})
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	wsURL := "ws" + strings.TrimPrefix(hs.URL, "http") + "/ws"

	host, err := startHeadlessHost(headlessConfig{Room: "home", RelayURL: wsURL, Logger: quietLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	if host.RoomCode != "home" || !host.IsHost {
		t.Fatalf("host is in %q as host=%v", host.RoomCode, host.IsHost)
	}

	// Two members join the always-open room. The first tries may race the host's registration.
	for _, m := range []*p2p.P2PNode{newMember(t, "alice", "Alice", wsURL), newMember(t, "bob", "Bob", wsURL)} {
		var res joinResult
		for range 20 {
			if res = joinAndWait(t, m, "home", 5*time.Second); res.ok {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if !res.ok {
			t.Fatalf("joining the room failed: %s", res.reason)
		}
		if res.host != "Server" {
			t.Fatalf("the host is shown as %q, want \"Server\"", res.host)
		}
	}

	// It is the configured room and nothing else: another code still finds nothing.
	mallory := newMember(t, "mallory", "Mallory", wsURL)
	if res := joinAndWait(t, mallory, "work", 5*time.Second); res.ok {
		t.Fatal("a different room code joined the room")
	}
}

func TestHeadlessHostWithoutRoomRefuses(t *testing.T) {
	if _, err := startHeadlessHost(headlessConfig{Logger: quietLogger()}); err == nil {
		t.Fatal("a host without a room code started")
	}
}

// The room host must keep its voice port: --lan-only joiners probe 50000-50005, so the
// anti-tracking rotation (every 30 minutes by default) would strand them after the first hop.
func TestHeadlessHostKeepsItsPort(t *testing.T) {
	t.Setenv("LIMONI_HOP_INTERVAL", "300ms")
	srv := relay.New(relay.Config{Logger: quietLogger()})
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	host, err := startHeadlessHost(headlessConfig{
		Room:     "home",
		RelayURL: "ws" + strings.TrimPrefix(hs.URL, "http") + "/ws",
		Logger:   quietLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	before := host.Port
	time.Sleep(1500 * time.Millisecond) // several rotation ticks
	if host.AntiTrackingEnabled {
		t.Fatal("anti-tracking port rotation is on for the room host")
	}
	if host.Port != before {
		t.Fatalf("the room host rotated its port %d -> %d", before, host.Port)
	}
}

func newMember(t *testing.T, id, nick, relayURL string) *p2p.P2PNode {
	t.Helper()
	n := p2p.NewP2PNode(id, nick, engine.NewAudioEngine())
	n.SetRelays(p2p.ParseRelayList(relayURL))
	n.LanOnly = false
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)
	return n
}

type joinResult struct {
	ok           bool
	reason, host string
}

func joinAndWait(t *testing.T, n *p2p.P2PNode, code string, timeout time.Duration) joinResult {
	t.Helper()
	done := make(chan joinResult, 1)
	n.RequestJoinRoom(code, timeout,
		func(host string) { done <- joinResult{ok: true, host: host} },
		func(reason string) { done <- joinResult{reason: reason} })
	select {
	case r := <-done:
		return r
	case <-time.After(timeout + 5*time.Second):
		return joinResult{reason: "the test timed out"}
	}
}
