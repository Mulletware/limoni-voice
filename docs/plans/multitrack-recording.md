# Multi-track recording — implementation plan

Status: **planned, not started**. Written 2026-11-30 at the WARN context threshold; the
session that wrote it did no implementation. Execute phase by phase, one commit each, and
append to the *Log* at the bottom so the next session resumes without this conversation.

## Goal

Two people record their business conversations so they can be transcribed later, speaker by
speaker, in order. Recording happens **on the client** with no server involvement (E2EE: the
relay only sees encrypted frames, so server-side recording is impossible anyway). A full-mesh
client already holds every track separately: its own mic as raw PCM before encoding, and each
peer as an Opus stream decoded into its own jitter buffer.

**Record only on-air audio.** Nothing is written while the mic is muted, or while push-to-talk
is armed and the key is not held, or while voice activity says silent. Every recorded stretch
carries a session timestamp so the conversation can be pieced back together accurately.

Not enterprise grade: it has to work well for two people, every time. Non-goals: recording
screen shares; a recording server; editing in the app.

## Output format (the contract everything else serves)

```
~/Recordings/LimoniVoice/2026-11-30_1405-7492/
  session.json
  deeznutz.wav      ← one file per person, on-air audio only, segments concatenated
  roommate.wav
```

```json
{
  "version": 1, "app": "v1.17.x", "session_start_utc": "2026-11-30T19:05:05.123Z",
  "room": "7492", "sample_rate": 48000,
  "tracks": [{
    "peer_id": "peer_1234_5678", "nickname": "deeznutz", "local": true, "file": "deeznutz.wav",
    "frames": 24120, "dropped_frames": 0,
    "segments": [
      {"start_ms": 0,     "end_ms": 1520,  "offset_ms": 0},
      {"start_ms": 8200,  "end_ms": 12400, "offset_ms": 1520}
    ]
  }]
}
```

- `start_ms`/`end_ms`: session-relative time of the stretch (20 ms frame resolution).
- `offset_ms`: where that stretch sits inside the track file (cumulative; segments are
  concatenated in order, nothing between them).
- A track file therefore has **no dead air** — a transcriber gets one clean stream per speaker,
  and `segments` places every utterance on the shared timeline.
- WAV PCM16 mono 48 kHz (≈5.8 MB per minute of *speech*, not of session).

**Stitcher** (v1, required — "piece it back together later"): `limoni-voice --stitch <session-dir>`
writes `aligned/<nick>.wav` for every track, full session length with silence where the person
was off air, all starting at 00:00; plus `timeline.csv` (`speaker,start_ms,end_ms,file,offset_ms`,
sorted by start) for batch transcription of utterances in conversation order.

## Facts the plan rests on (verified in source)

- `internal/engine/engine.go:860` `Start(onFrame func(rms float64, speaking bool, pcm []byte))`;
  `:1105` calls `onFrame(finalRMS, speaking, chunk)` with the processed mic frame (PCM16LE,
  48 kHz, 20 ms). The app hands it to `a.node.SendAudio(rms, speaking, pcm)` (`app.go:753`).
- The node decides whether a frame goes out (`internal/p2p/media.go:39 EncodePCM16LE(pcm)` is the
  send point) based on mute, PTT and VAD. **That decision is the gate: record exactly the frames
  that are sent.**
- `engine.go:1695` `PlayPeerOpus(peerID, seq, ts, frame, …)` pushes each remote packet into a
  per-peer `peerVoice{jitter: voice.NewJitterBuffer(dec, 20ms), level}`. Peers only send while
  they are on air, so arriving audio *is* on-air audio.
- No recording code exists anywhere. Settings: `config.go` `AppConfig` + `UpdateAppConfig`,
  file `~/.config/limoni-voice/settings.json`. Lifecycle: `app.go:547 startHost`, `:636 joinRoom`,
  `:670 leaveRoom`, `:701 Close`. HUD `ui_room_hud.go` (normal + `CompactHUD`), chat commands
  `ui_room_chat.go`, settings `app_settings.go`/`dialogs.go`, i18n `internal/i18n/turkish.go`.
- Chat is E2EE and kept in history; a plain chat message needs no protocol change.

## Decisions

- **D1 Local gate = the send decision.** Tap the node where it encodes and transmits a frame;
  write that frame's PCM. Mute, PTT and VAD are respected for free and "recorded" always equals
  "heard by the other side". No pre-roll needed: the sender's own onset protection handles it.
- **D2 Remote tracks: record what arrives**, from the playout clock (the mix loop that drains
  the per-peer jitter buffer), *before* the per-user volume `level` is applied. A new segment
  starts after any gap > 500 ms without audio from that peer (they went off air or left).
- **D3 Timestamps:** session-relative, from one monotonic clock started at `/record`. Local
  frames stamp at send time; remote frames at playout time. All tracks in one recording share
  that clock to within a frame — good enough for word-accurate transcription alignment. Also
  store `session_start_utc` so two clients' recordings of the same call can be roughly aligned.
- **D4 Segments, not silence.** A segment opens at the first gated-in frame and closes when the
  gate closes (local) or on the 500 ms gap (remote). Files hold segments back to back.
- **D5 Crash safety:** patch WAV header sizes every 5 s and rewrite `session.json` (atomic
  temp-file rename) whenever a segment closes or every 5 s. On `kill -9` at most 5 s is lost;
  what exists is valid. Split a track file at 2 h (parts listed in order in `session.json`).
- **D6 Notice:** a chat line when recording starts and stops (`deeznutz started recording`),
  so the other person always knows. No protocol change.
- **D7 Lazy tracks:** a peer that never sends audio (e.g. the always-on room host) gets no file.
- **D8 Nicknames:** file name = sanitized nickname; `peer_id` kept in `session.json` for the
  rare rename mid-session. Store the room's numeric prefix, never its secret words.
- **D9 Control:** `/record` start · `/record stop` · `/record status`. No letter key in v1.
- **D10 Scope guard:** no member-list badge, no protocol signal, no ffmpeg, no raw Opus dump.
  They can come later; none are needed for two people.

## Size

| Piece | Size | Note |
|---|---|---|
| `internal/recorder` (new): segment writer, WAV with header patch, session.json, queue + writer goroutine | ~450 + 200 test | callbacks never wait on disk; drop-oldest with a counter |
| Send-path + playout taps | ~100 + tests | two hook points |
| Stitcher (`--stitch`) | ~150 + test | aligned WAVs + timeline.csv |
| App wiring: start/stop, auto-stop on leave/exit, disk-full, settings (`record_dir`, `auto_record`) | ~150 | |
| UI: `/record*`, `● REC mm:ss` in both HUDs, i18n pairs | ~250 | every string needs a Turkish entry |
| Docs | ~40 | README + README.tr |

≈ **1,100–1,300 lines incl. tests, 3–4 focused days.**

## Phases

One commit each. Append findings to *Log*.

### Phase 0 — Recon (read-only, ≤ 1 h)
1. In `internal/p2p/media.go` (and `node.SendAudio`): the exact condition under which a frame
   is encoded and sent; confirm mute, PTT-not-held and VAD-silent all skip it; name the line
   for the local tap.
2. Which loop drains `peerVoice.jitter` and on what clock; does it run when `Deafened` or when
   the output device fails? Where `level` is applied. Name the function/line for the remote tap.
3. Chat-command dispatcher in `ui_room_chat.go` and how `/help` lists commands.
4. How `TestEveryUIMessage` / `TestFixedColumn` find strings.
*Exit:* tap points named; D1–D10 confirmed or amended.

### Phase 1 — `internal/recorder` (stdlib only, no engine dependency)
Segment bookkeeping, WAV writer with periodic header patch and 2 h split, `session.json`
atomic rewrite, bounded per-track queue (≈2 s) + one writer goroutine.
*Acceptance:* `go test -race ./internal/recorder/` green; after `kill -9` at 10 s the file and
`session.json` are valid and cover ≥ 5 s; 10 tracks × 50 frames/s against a 50 ms-slow writer
drops 0 frames and never blocks a producer for more than 1 ms.

### Phase 2 — Taps
`SetRecorder` on the node/engine; `WriteLocal(pcm)` at the send point (D1); `WritePeer(id, pcm)`
at the playout point (D2); nickname mapping from `node.Peers`.
*Acceptance:* engine test with 1 local + 3 fake peers and mute/PTT/VAD toggling every second:
off-air frames produce no bytes and no segments; all segments' `start_ms` within ±20 ms of the
test's ground truth.

### Phase 3 — Stitcher
`limoni-voice --stitch <dir>` → `aligned/*.wav` + `timeline.csv`. Round-trip test: a synthetic
session stitched back has audio at the original `start_ms` (±1 frame) and silence elsewhere.

### Phase 4 — App wiring + UI
`/record`, `/record stop`, `/record status`; `● REC mm:ss` in both HUD layouts; auto-stop on
`leaveRoom`, exit, write error (keep what exists, say so); settings `record_dir`, `auto_record`;
chat notice; i18n pairs; `/help` entry.
*Acceptance:* `go test -race ./...` green incl. i18n tests; manual LAN test with two clients:
one records → 2 tracks; both record → each has the other on its own clock; stitch and spot-check
alignment in Audacity.

### Phase 5 — Docs
README feature row + "Recording" section (how to start, where files land, that the other person
is told, how to stitch), README.tr.md counterpart.

## Risks
- Capture gated on speaking → handled by D1 (tap at send). Confirm in Phase 0.1.
- Decode depends on an open output stream → remote track empty with no device → decode-only
  ticker fallback if Phase 0.2 shows it.
- Clock drift between capture and playout: a few ms per hour; irrelevant for transcription.
- i18n test friction: add strings in EN/TR pairs from the start.
- Context budget: **do not start Phase 1 in a session above 160K tokens.**

## Log
- 2026-11-30: plan written; no code. Server has the always-on room (`hotbox`) on host
  networking; two stock clients on the LAN are the manual test bed.
