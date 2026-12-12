# chtui

Clubhouse from the terminal: browse the rooms on your feed and your friends, join or start a room, and stream an audio input device into it. Optional AI voice greetings, a voice assistant, a room transcript and two-voice debates need an OpenAI API key.

Not affiliated with or endorsed by Clubhouse or Clubdeck.

```sh
npm install -g @lespaceman/chtui
chtui
```

Or try it once with `npx @lespaceman/chtui`.

## Requirements

- macOS (Apple silicon or Intel).
- `Clubdeck.app` in `/Applications`, or pass `--clubdeck <path>`. Audio goes through the Agora SDK that ships inside it.
- `OPENAI_API_KEY` in the environment, only for the AI voice features.

## Streaming your Mac's sound

chtui sends one audio input into the room. To send what the Mac is playing (music, a browser tab, any app), route it through a loopback device such as BlackHole:

1. Install it: `brew install blackhole-2ch`.
2. In **Audio MIDI Setup**, create a **Multi-Output Device** with your speakers or headphones and **BlackHole 2ch** ticked, so you still hear what you play.
3. In **System Settings › Sound › Output**, pick the Multi-Output Device.
4. In chtui, press `d` and choose **BlackHole 2ch** as the input.
5. Press `d`, then `tab`, and choose your speakers or headphones as chtui's output, not the Multi-Output Device. Otherwise the room is sent back into itself. `p` turns the room's sound off instead.

The LEVEL meter in the Room tab moves when it is working. The [full guide](https://github.com/lespaceman/chtui/blob/main/chtui/docs/system-audio.md) covers troubleshooting, switching between microphone and music, and quality settings.

Press `?` in the app for the keys. Full documentation, screenshots and source: https://github.com/lespaceman/chtui
