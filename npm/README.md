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

Press `?` in the app for the keys. Full documentation, screenshots and source: https://github.com/lespaceman/chtui
