package main

// Always-on room host.
//
// With RELAY_DEFAULT_ROOM set, the relay also runs an invisible member that keeps that room
// open for as long as the relay runs. Everyone joins it as a member (limoni-voice --join
// <room>, or the room typed into the lobby), so nobody opens a room and passes its code
// around: the room is simply always there. Unset, nothing changes.
//
// The host is the client's own node (internal/p2p) run without a terminal: it holds the
// room's group key, admits members over the CPace handshake and rekeys as they come and go,
// exactly like a user's host. Its audio engine is created but never started, so no device is
// opened and nothing is captured or played; members see it muted.
//
// The host registers the room on this relay through the loopback address, where relay clients
// look for it, and answers LAN discovery probes like any host, so --lan clients on the same
// network find it too (the container must share the host's network for that, see README).
//
// Taking it further: a small client change, an empty lobby field meaning "the fixed room",
// joined or hosted on launch, makes this always-on member unnecessary, since the first user
// to launch would host the room and the other would join. This host is for setups whose
// clients must stay untouched.

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"strings"
	"time"

	"github.com/thebanri/limoni-voice/internal/engine"
	"github.com/thebanri/limoni-voice/internal/p2p"
)

// headlessConfig configures the always-on room host.
type headlessConfig struct {
	Room       string // room code kept open; empty disables the host
	Nickname   string // name the members see; empty means "Server"
	RelayURL   string // relay the room is registered on; empty means LAN discovery only
	RelayToken string // secret for that relay, when it asks for one
	Logger     *slog.Logger
}

// headlessRelayURL maps the RELAY_DEFAULT_ROOM_RELAY setting to the relay the host registers
// on: by default this relay's own WebSocket endpoint on the loopback address; "lan", "none"
// or "off" keeps the host off any relay; anything else is a relay URL.
func headlessRelayURL(setting, port string) string {
	switch s := strings.ToLower(strings.TrimSpace(setting)); s {
	case "":
		return "ws://127.0.0.1:" + port + "/ws"
	case "lan", "none", "off":
		return ""
	default:
		return strings.TrimSpace(setting)
	}
}

// startHeadlessHost opens cfg.Room from an invisible member and returns its node; closing
// the node closes the room.
func startHeadlessHost(cfg headlessConfig) (*p2p.P2PNode, error) {
	room := strings.TrimSpace(cfg.Room)
	if room == "" {
		return nil, errors.New("no room code")
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	nick := strings.TrimSpace(cfg.Nickname)
	if nick == "" {
		nick = "Server"
	}

	// Devices are only listed here, which finds none without a sound server; Start, which
	// opens them, is never called. The node still needs the engine for its per-peer state.
	audio := engine.NewAudioEngine()
	audio.Muted, audio.Deafened = true, true

	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return nil, err
	}
	id := fmt.Sprintf("relay_host_%d_%d", time.Now().Unix()%10000, n.Int64())
	node := p2p.NewP2PNode(id, nick, audio)
	node.OnLog = func(msg string) { logger.Debug("room", "msg", msg) }
	// Anti-tracking rotates the host's voice port every 30 minutes to a random one. That
	// hides a room from port watchers, which an always-open room on a fixed server cannot
	// do anyway, and it strands --lan-only joiners: they probe 50000-50005 and the discovery
	// answer's new port is never reached. Relay clients go through the relay and never noticed.
	node.AntiTrackingEnabled = false
	if cfg.RelayURL != "" {
		// NewP2PNode may have picked up a comma separated RELAY_AUTH_TOKEN: one relay, one
		// secret. It also starts in LAN mode without a relay URL, which SetRelays leaves alone.
		node.SetRelays(p2p.ParseRelayList(cfg.RelayURL))
		node.LanOnly = false
		node.RelayToken = strings.TrimSpace(cfg.RelayToken)
	} else {
		// ParseRelayList("") would name the public relay: no relays means LAN only.
		node.SetRelays(nil)
		node.LanOnly = true
	}
	if err := node.Start(); err != nil {
		return nil, fmt.Errorf("headless host: %w", err)
	}
	if node.BroadcastConn == nil {
		logger.Warn("room host cannot hear LAN discovery (UDP port 45454 is taken): --lan clients will not find the room")
	}
	node.HostRoom(room)
	where := cfg.RelayURL
	if where == "" {
		where = "LAN only"
	}
	logger.Info("room host keeps a room open", "room", room, "via", where, "nick", nick)
	return node, nil
}
