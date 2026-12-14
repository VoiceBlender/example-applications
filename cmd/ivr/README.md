# Example: Company IVR

A multi-department IVR (Interactive Voice Response) that answers inbound calls, greets the caller with a TTS prompt, presents a DTMF menu, and routes the caller to a department room.

## Call flow

```
Inbound call
  └─ leg.ringing      → answer the call
  └─ leg.connected    → "Thank you for calling Acme Corp. Please hold…"
  └─ tts.finished     → main menu prompt
  └─ dtmf.received
       1 → Sales queue
       2 → Support queue
       3 → Billing queue
       0 → AI agent (operator room, Deepgram or ElevenLabs)
       9 → Repeat menu
       * → Goodbye → hang up
       ? → "Invalid option, please try again" (max 3 attempts, then goodbye)
  └─ leg.disconnected → cleanup
```

Once a caller is routed, they are added to the department's persistent room where agents can join to handle the call. Hold music is played in the room while they wait.

Pressing `0` puts the caller in the `operator` room and attaches an AI voice agent to it. `AGENT_PROVIDER` picks the provider:

- **`deepgram`** (default) — a Deepgram Voice Agent whose full settings (STT, LLM, TTS, prompt, greeting) live in `attachDeepgramAgent` in `main.go`.
- **`elevenlabs`** — an [ElevenLabs agent](https://elevenlabs.io/docs/eleven-agents/overview) (ElevenAgents). The prompt, voice, LLM, first message, tools and audio format are configured in the ElevenLabs dashboard; set `ELEVENLABS_AGENT_ID` to its ID. VoiceBlender detects the agent's audio format automatically. The IVR passes three dynamic variables — `{{leg_id}}`, `{{caller}}` and `{{company_name}}` — usable in the agent's prompt, or in a server (webhook) tool's URL or body so your own service can act on the call (transfer, hang up, …) through the VoiceBlender API. Client tools are not supported.

When the agent session ends — e.g. the ElevenLabs agent ends the conversation with its `end_call` tool — the IVR hangs up the caller after a short pause so the agent's last words play out.

The agent belongs to the room, so callers who press `0` at the same time share it; a second agent cannot be attached while one is running.

## Prerequisites

- A running [VoiceBlender](https://github.com/VoiceBlender/voiceblender) instance
- An [ElevenLabs](https://elevenlabs.io) API key for TTS prompts, unless already configured in VoiceBlender
- For the AI agent on `0`: a Deepgram API key, or an ElevenLabs agent (its ID plus an ElevenLabs API key), unless the key is already configured in VoiceBlender

Events and commands both travel over a single VoiceBlender VSI WebSocket connection, so no public webhook URL, HTTP tunnel, or REST round-trips are needed.

## Configuration

| Environment variable | Required | Default | Description |
|----------------------|----------|---------|-------------|
| `ELEVENLABS_API_KEY` | no | — | ElevenLabs API key for TTS prompts and the ElevenLabs agent; omit if already configured in VoiceBlender |
| `VOICEBLENDER_URL` | no | `http://localhost:8080/v1` | VoiceBlender API base URL (the VSI WebSocket is derived from this) |
| `TTS_PROVIDER` | no | `elevenlabs` | TTS provider for the IVR prompts |
| `TTS_VOICE` | no | `Rachel` | TTS voice name |
| `TTS_API_KEY` | no | `ELEVENLABS_API_KEY` for `elevenlabs` | TTS API key override |
| `COMPANY_NAME` | no | `Acme Corp` | Company name spoken in the greeting |
| `AGENT_PROVIDER` | no | `deepgram` | AI agent on the operator queue (digit `0`): `deepgram` or `elevenlabs` |
| `DEEPGRAM_API_KEY` | no | — | Deepgram API key for the Deepgram agent; omit if already configured in VoiceBlender |
| `ELEVENLABS_AGENT_ID` | with `elevenlabs` | — | ElevenLabs agent ID; required when `AGENT_PROVIDER=elevenlabs` |
| `ANSWER_CODECS` | no | _(server default)_ | Comma-separated codec preference for the 183 (early media) and 200 (answer) SDPs, e.g. `opus,PCMA,PCMU`. The first codec in the list that the caller also offered is selected; if none match, VoiceBlender's default order is used. |

## Running

From the repository root:

```bash
export ELEVENLABS_API_KEY=your_key_here

# Deepgram agent on 0 (default)
export DEEPGRAM_API_KEY=your_deepgram_key
go run ./cmd/ivr

# ElevenLabs agent on 0
AGENT_PROVIDER=elevenlabs ELEVENLABS_AGENT_ID=agent_xxxxxxxx go run ./cmd/ivr
```

VoiceBlender must be configured to send inbound SIP calls to the same instance. The IVR opens a VSI WebSocket to receive events and creates the four department rooms (`sales`, `support`, `billing`, `operator`) on startup if they do not already exist.

## Architecture

```
SIP carrier
    │  inbound INVITE
    ▼
VoiceBlender ◀─── VSI WebSocket (full-duplex) ────▶ IVR server  (this program)
                  events:  leg.ringing,
                           dtmf.received,
                           tts.finished, …
                  commands: answer_leg, leg_tts,
                            add_leg_to_room,
                            room_play_start, …
```

A single `*voiceblender.EventStream` carries both directions: inbound frames are piped into the client's hub (so `Subscribe` works) and outbound commands are sent via the stream's typed methods (`AnswerLeg`, `LegTTS`, `AddLegToRoom`, `RoomPlayStart`, …). No REST round-trips are performed at runtime.

Each active call is represented by a `call` struct that holds the current IVR state (`greeting → menu → routed/goodbye`). The VSI event stream is consumed in a single loop that dispatches each event to a goroutine; all state transitions are protected by a per-call mutex.
