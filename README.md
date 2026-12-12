# Clubhouse from the terminal

Tools for using Clubhouse from a Mac without the phone app, and notes on the API they rely on. Nothing here is affiliated with or endorsed by Clubhouse or Clubdeck.

![chtui in a room](chtui/docs/screenshots/room.svg)

The screenshot is drawn with made-up people and rooms.

## What is here

| Path | What it is |
|---|---|
| [`chtui/`](chtui/README.md) | A terminal app: browse rooms and friends, join or start a room, stream an audio input into it, and optionally run AI voice greetings, a voice assistant, a room transcript and two-voice debates. |
| [`clubdeck-api/`](clubdeck-api/ENDPOINTS.md) | An inventory of the Clubhouse endpoints the Clubdeck desktop client calls, as Markdown and OpenAPI, with the scripts that extract it from an installed copy of Clubdeck. |
| `clubhouse-stream.mjs` | Starts a room and streams an audio file or input device into it. |
| `clubhouse-gif.mjs` | Shows a Giphy GIF on your photo in a room. |
| `clubhouse-native-worker.cjs` | The audio helper `clubhouse-stream.mjs` runs inside Clubdeck's Electron binary. |
| `npm/` | The npm package: a small launcher plus `build.sh`, which builds the binary it ships. |
| `clubdeck-net.mjs`, `clubdeck-capture.sh` | Show and log Clubdeck's network requests live. |

## Requirements

- macOS with Clubdeck installed. Audio goes through the Agora SDK that ships inside it, and the scripts reuse its saved login.
- Go 1.27 or newer for `chtui`; Node 22 or newer for the scripts.
- An OpenAI API key in `OPENAI_API_KEY`, only for the AI voice features.

## Quick start

With npm (a prebuilt universal macOS binary):

```sh
npm install -g @lespaceman/chtui
chtui
```

Or build from source:

```sh
cd chtui
go build -o chtui .
./chtui
```

See [chtui/README.md](chtui/README.md) for the keys, the AI voice features and the diagnostic mode.

## Privacy

Logins are read from Clubdeck or kept in your user config directory, never in this folder. Network captures, recordings, exported profiles and diagnostic runs contain credentials or other people's personal details, so `.gitignore` keeps them out of the repository. Check before you commit anything those tools write.

## Licence

MIT. See [LICENSE](LICENSE).
