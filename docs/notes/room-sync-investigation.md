# Room sync investigation — "friend joined, I didn't see him"

State: **open**. Written 2026-12-02 ~21:45 local at the context handoff. Setup: always-open
room `hotbox` hosted inside the relay on `mulletware` (192.168.1.124, host networking, port
rotation off, commit 859c5c4). Clients are `--lan-only`: dustin's desktop (192.168.1.221,
v1.18.2, nick deeznutz, persist scratchpad) and `merika` (192.168.1.232, v1.17.11, nick
"those nuts") as the second test machine. Test recipe: `tmux new-session -d -s X 'timeout 20
limoni-voice --lan-only --join hotbox'` on each machine, read the HUD with
`tmux capture-pane -p -t X | grep -o 'Members: [0-9]*/[0-9]*'` (the harness blocks tmux kill
commands; let `timeout` end the session).

## Reproduced OK (so these are not the cause)
- Existing member sees a later joiner within 5 s (two machines).
- Existing member frozen 50 s (SIGSTOP) then a joiner arrives: still seen.

## Clues
- User's client log (`~/.local/state/limoni-voice/limoni-voice.log`): `[-] GetInBro timed
  out.` at 21:38:06 while the host had been up since 18:18 — the host stopped reaching that
  member for ≥45 s. Intermittent host loss fits "sometimes I don't see him".
- Members killed uncleanly stayed in rosters for far longer than the 45 s timeout
  (`heartbeatLoop`, node.go:1055): two `deeznutz` ghosts hours old at 21:36.
- Debug logging of the host node was never on: compose did not pass `LOG_LEVEL`. Now on via
  `docker-compose.override.yml` on the server (`environment: LOG_LEVEL: debug`); host lines
  appear as `msg=room` in `docker logs limoni-relay`.

## Hypotheses to test next (in order)
1. Host heartbeat stalls: around the next occurrence, check `docker logs` for gaps in
   `msg=room` activity and for `[-] <nick> timed out` on the server side.
2. Zombie member: host drops a member on timeout but the client does not notice; the client
   keeps a stale room UI. Confirm by comparing server and client logs for the same nick.
3. Split-brain: a client that loses the host elects itself host of the same room
   (host migration), so the LAN then has two `hotbox` hosts and joiners land on either.
   Test: with a client in the room, restart the relay container and watch the client log
   for host election. Fix idea: a lone survivor re-probes the LAN for the room before
   electing itself, and rejoins a host that answers instead of becoming one.

## Operational notes
- Server update: `git pull --rebase --autostash && dc up -d --build` (the user's
  `docker-compose.yml` edit is a local modification; the override file is untracked).
- Each relay restart drops everyone in the room; with hypothesis 3 it may also create a
  second host on the LAN.
