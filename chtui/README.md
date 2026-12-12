# chtui

A terminal app that signs in to Clubhouse, joins or starts a room, and streams an audio input device into it. Built with Bubble Tea, Lip Gloss and Glamour.

![The Room tab: people on stage as tiles, the audience, the input level and the AI voice status](docs/screenshots/room.svg)

| Rooms | Friends |
|---|---|
| ![The Rooms tab listing the live rooms on your feed](docs/screenshots/rooms.svg) | ![The Friends tab with online status](docs/screenshots/friends.svg) |

The screenshots are the app's own output drawn with made-up people and rooms; profile photos are replaced by initials.

## Install

From npm, which ships a prebuilt binary for Apple silicon and Intel Macs:

```sh
npm install -g @lespaceman/chtui
chtui
```

To try it without installing, run `npx @lespaceman/chtui`.

Or build from source:

```sh
cd chtui
go build -o chtui .
./chtui
```

Requirements: macOS, Node 18 or newer for the npm package or Go 1.27 or newer to build, and `Clubdeck.app` in `/Applications` (pass `--clubdeck <path>` if it is elsewhere). Audio goes through the Agora SDK that ships inside Clubdeck.

## What it does

After signing in (Clubdeck's saved login, or a phone number and the code Clubhouse texts you), the app has three tabs. Switch with `tab` or `1` `2` `3`.

| Tab | What it shows |
|---|---|
| Rooms | The live rooms on your feed, a page at a time. `c` previews a room by code or link, `n` starts a new room: `tab` picks who can join, `↑` `↓` optionally picks one of your houses to start it in. |
| Friends | Your friends with photo, online status or last-active time, and the room each is in. `enter` previews a friend's room. `f` shows your friend requests: `enter` accepts, `delete` declines. The tab counts the requests waiting. |
| Room | The room you are in. It stays connected while you look at the other tabs. |

**Joining.** A room's preview shows the head counts and the few people the feed carries; Clubhouse gives the full list only to members. `enter` joins and goes on air, `l` joins as a listener. Joining leaves the room you were in.

**In the room.** People on stage are photo tiles; the audience is a grid of small photos. The lists refresh every 10 seconds. While someone talks, their tile's frame turns heavy, is coloured by their volume, and shows a moving equalizer. `i` shows the details of the room, or of the person picked with `←` `→`: every field Clubhouse sent, ids included, with credentials hidden. It also works on the room list, a preview, a friend and a friend request. `v` opens the Friends tab to invite a friend to the room (`v` again on the friend); a moderator can also move onto a listener and press `enter` to invite them to the stage. `d` then `tab` picks the output the room plays on. `g` shows a GIF on your photo: paste a Giphy link or id, `tab` picks once (about 30 seconds) or a loop, `enter` sends it; `g` then `enter` with nothing typed stops a loop. To make a speaker a moderator, pick them with `←` `→`, press `enter` and confirm. Joining never raises your hand or asks to speak. From the audience, `h` raises your hand and `s` steps on stage if it is open or you were invited; an invitation is only announced, never accepted for you.

**Audio.** The app connects to the room's audio whether you are on stage or listening, which is how it knows who is talking. You hear the room through the Mac's output; `p` turns that off. The input is a setting: press `d` on any tab, and switching while on air changes the stream in place. The last input is remembered by name. Every switch is read back from the SDK and retried until it has really happened. If the input is unplugged, silence goes out until it returns, rather than the Mac's default microphone; if the chosen output disappears while on air, the room is not played until it returns. If the audio helper dies, it is restarted up to three times. Audio is published as 48 kHz stereo at 192 kbps with voice processing off, the same settings as `clubhouse-stream.mjs`.

To stream what the Mac is playing, route the sound into a loopback device such as BlackHole and pick that device. [docs/system-audio.md](docs/system-audio.md) walks through the whole setup. If the Mac's output feeds that loopback device, turn the room's sound off with `p`, or the room is sent back into itself.

**Staying awake.** While you are in a room's audio, `caffeinate` holds off idle sleep. Closing the lid still sleeps a MacBook unless `pmset disablesleep` is on, which needs root. Allow that one command once, and chtui turns lid-close sleep off while you are in a room and back on when you leave (or if it crashes), so the stream and Spotify keep going with the lid shut:

```sh
echo "$USER ALL=(root) NOPASSWD: /usr/bin/pmset -a disablesleep 0, /usr/bin/pmset -a disablesleep 1" | sudo tee /etc/sudoers.d/chtui-lid && sudo chmod 440 /etc/sudoers.d/chtui-lid
```

The room log says which of the two you got. On battery, a closed lid keeps running until the battery is empty.

**Photos** are drawn with half-block characters, two pixels per cell, so they work in any truecolor terminal. They are cached in `~/Library/Caches/chtui`.

Leaving (`q` in the Room tab, or `ctrl+c` to also quit) asks, when you started or moderate the room, whether to end it for everyone (`e`) or leave it open (`l`). In any other room you simply leave. If the program is killed, it leaves the room and ends it only if it started it. Press `?` in the app for the full key list.

## Voice greetings

Set `OPENAI_API_KEY` in the environment before starting chtui. In the Room tab,
press **`w`** to enable or disable AI voice greetings. They start **off for each
room**. Your account must be on stage to broadcast; newcomers can be speakers
or listeners. The room shows whether greetings are off, on, or paused.

New speakers and listeners receive a short, naturally varied welcome that names
them, the creator, and the room. For example:

> Hey Ada! Welcome to Sam's room, Late Night Jazz. Glad you're here!

The opening and closing can vary; welcomes stay under 15 seconds and 35 words.
Untitled rooms omit the title rather than inventing one.

The room roster refreshes every 10 seconds. The creator is resolved from the
room's creator ID, with a name-only profile lookup if they are no longer listed.
Bios, clubs, and other personal details are not used. No extra commentary is added.

Greetings initially wait for a **0.5-second gap** in clearly audible speech.
In a busy room, after 1 second of waiting, a 0.25-second gap is enough, and
after 1.5 seconds a greeting starts. Once audio starts, four seconds of sustained
speech pauses playback until the next gap. Remote activity uses the SDK's volume
reports, and local speech uses its voice activity detector to avoid mixer feedback.
Detection runs every 150 ms, so a brief overlap is still possible. A paused reply
that never gets a turn back expires after three minutes.

Greetings play one at a time into the room alongside the selected input. Existing
members are skipped when enabling; repeat roster entries, stage changes, and
audio reconnects do not greet someone again during the same enabled session.
People who leave before their greeting is ready are skipped. Joining and leaving
entirely between roster refreshes cannot be detected. Muting pauses the queue and
stops any greeting already playing; unmuting resumes pending welcomes. Disabling
clears the queue and cancels in-flight generation. Leaving or being moved off
stage stops the feature. API and playback failures appear in the room log.

Only the two names and room title are sent to OpenAI for welcomes.
Enabling AI voice also enables room transcription, described below. Generated audio is kept in private
temporary files and deleted after playback or worker exit. The host sees the
spoken text in the room log; audio is published directly, with local voice
playback off to avoid loopback echoes.

OpenAI's Realtime API generates the voice (`gpt-realtime-2.1`, `marin` by
default). Optional environment variables: `CHTUI_GREETING_MODEL` for a compatible
Realtime model, and `CHTUI_GREETING_VOICE` for a supported voice. OpenAI API usage
is billed to your key. [Whisper transcribes speech to text](https://developers.openai.com/api/docs/guides/speech-to-text);
it cannot generate spoken welcomes. This feature uses
[Realtime audio generation](https://developers.openai.com/api/docs/guides/realtime-conversations)
instead.

## Ask the AI voice

With `OPENAI_API_KEY` set and your account on stage, press **`a`** on any tab
while in a room to turn **AI voice** on or off. The footer shows **`a AI voice off`** or
**`a AI voice on`**. This is independent of the **`w`** greeting toggle.
Both start off in each room. The AI voice assistant is for questions, jokes,
short explanations, and requests to say something aloud.

Anyone in the room, including a listener, can tag your account's handle (**`@yourusername`**, the account you're signed
in with) in room chat:

- `@yourusername what causes a rainbow?`
- `@yourusername tell a joke`
- `@yourusername say happy birthday to Anu`
- `@yourusername explain gravity in Hindi`
- `@yourusername search the web for today's space news`

If no username is available, press **`@`** to use the local composer.

To call the AI voice aloud, say the signed-in Clubhouse account's first name, last
name, or username. Say the name on its own or include it in your question.
AI voice combines chunks from the same speaker and checks ambiguous mentions
before queueing a reply. Use the username if someone in the room shares the
first or last name. To stop playback and clear pending requests, say the
username with a complete command such as “yourusername, stop” or “yourusername, നിർത്തൂ”.

Press **`y`** to toggle **chime-in** (on by default when AI voice is enabled). With chime-in on, AI voice
may speak up unasked when it has something to add. It waits at least 25 seconds
between audible chime-ins and 10 seconds after a reply.

In the default profile, AI voice starts audio after a **0.5-second gap** in clearly audible speech. A ready
reply waits up to **8 seconds** for a gap, or **2 seconds** for a chime-in. If
the room stays busy, the waiting audio expires.

**Queue.** The next reply is prepared while the current one plays. Several
messages from the same person, typed or spoken, are merged into one request and
answered together; a new message from someone whose answer is still being
prepared restarts it with both. Replies expire two minutes after they enter the
queue, and chime-ins expire after 20 seconds. A direct request replaces a pending
chime-in. Press **`x`** to stop
the current reply and clear everything waiting. The log shows how long each
reply took and where: thinking (including search), voice, and waiting for a turn.

For a live timing trial, set `CHTUI_AIDE_TIMING_LOG` to a JSONL file path before
launching Chtui. Events use Unix milliseconds and correlate capture, transcription,
request commit, audio ready, SDK playback start, and expiry by session and IDs.
Address decisions include the check duration and discard reason. Spoken stops
record command recognition and worker acknowledgement. Use room audio to measure
when listeners actually hear silence. Readback retries record recovery or failure.
An expiry event records when Chtui detected it. `expires_ms` records the request
deadline. `segment_end_ms` estimates the end of the WAV,
including any trailing silence. Use labelled speech-end times and a listener to
validate playback timing. Set `CHTUI_AIDE_LEGACY_PLAYBACK=1` to compare the old
playback gate with the same instrumentation.

Set `CHTUI_AIDE_PROFILE=context` before starting Chtui to try follow-ups,
grounded room answers, and verbatim readouts. After Aide replies, the same
speaker has up to 20 seconds for a clear follow-up. Ask “Milo, read the room
context out loud” to hear attributed lines from this visit. Say “continue” for
another page, or address Aide explicitly to resume within two minutes. The
local transcript viewer still shows earlier visits. The context profile ends a
capture segment after 400 ms of quiet and checks for it every 100 ms. Direct
replies play as soon as the audio is ready and continue through room chatter.
Chime-ins still wait for a 300 ms room gap, pause after 450 ms, and yield after
900 ms of sustained speech. An addressed “can I speak?” yields the
floor and clears pending replies. Spoken requests expire 15 seconds after the
request's last voiced sample, and bare calls expire after six seconds.
Unset the profile and restart to return to the baseline.

For the trial, save timing logs separately for quiet and busy rooms, for both
profiles. Run `python3 scripts/aide_latency.py --quiet quiet.jsonl --busy
busy.jsonl` on each pair. The report uses the last voiced sample and SDK
playback start, and shows wait, answer, and synthesis timings separately.
Check audible start against a listener. Keep streaming transcription on
hold until the measurements show that capture and transcription dominate.

Set `CHTUI_TRANSCRIPTION_PROFILE=ml-en` to trial Malayalam and English
transcription hints with `gpt-transcribe`. Set `CHTUI_AIDE_VOICE=cedar` to
trial that voice for AI voice replies. Unset either variable to revert its trial.
Before changing defaults, replay consented room audio with one setting varied at
a time. Require no false replies on labelled mentions and quotations, no
unintended stops, successful canonical stops, and direct-call recall at least
as high as baseline. Include local and remote stops during playback. Compare
p50 and p95 speech-end to playback-start and stop-to-silence, and report
timeouts and turns that never played. Set p95 budgets from the baseline
before the trial. Use blind native listening tests with the same reply text for
each voice, including names, dates, amounts, and mixed-language speech.

AI voice chooses the language from the request or follows an explicit language
instruction. Malayalam is not forced. Replies are concise, up to 80 words and
30 seconds. It can use **web search as its only tool**, for current information,
uncertain facts, or explicit search requests. Jokes and simple requests need no
search. Press **`b`** on any tab to read the latest reply with clickable source
links. Search failures appear in the room log; uncited search answers are not played.

AI voice uses OpenAI's [hosted web search](https://developers.openai.com/api/docs/guides/tools-web-search)
through the Responses API (`gpt-5.4-mini` by default; override with `CHTUI_AIDE_MODEL`
using a model that supports web search). At most three search-tool calls are
allowed per answer. The completed answer is then read aloud by the voice model,
which has no tools. API requests use `store: false` and no server-side
conversation; chtui explicitly supplies bounded room memory for follow-ups. Text generation, search, and voice
generation use your OpenAI API billing.

The tool list is fixed to `web_search`: no shell, filesystem, code execution,
computer use, MCP, app integrations, or local function handlers. AI voice receives
the signed-in user's public Clubhouse handle, the submitted request, and room
conversation context. It introduces itself as that user's agent when asked.
The prompt directs AI voice to keep the owner's personal information private.
The API key is used only in the authorization header, never as model context.
Returned URLs are not fetched by chtui. Search results are treated as untrusted
reference material. AI voice cannot moderate the room or perform other actions.

Press **`@`** on any tab while in a room to open a request box. `enter` queues the request and
`esc` returns to the room. Local requests are spoken to the room without posting
a chat message. Room chat must be enabled to receive tags from other participants;
the local request box also works when room chat is unavailable.

Chat is checked every three seconds after the previous chat check completes. The first successful
check establishes the starting point; existing chat messages are not replayed.
Each new tagged message is handled once, in order. Requests can refer back to
the current session's audio transcript, room chat, and completed AI voice replies.
Up to 20 requests can wait, each at most 2,000 characters. Rapid chat bursts are
read across up to 10 pages per check; limits and failures appear in the room log.

Replies and welcomes share one audio slot. Pending requests take priority between
welcomes. Muting stops current playback and pauses pending work; disabling AI voice
cancels its requests and polling. Leaving or losing the stage turns it off. The
Room tab shows the status and logs replies. OpenAI API use is billed to your key.

## Two-agent room debates

Use `chtui debate` to run a spoken debate in an existing Clubhouse room. Save
two different Clubhouse logins with `chtui login NAME` and set
`OPENAI_API_KEY`. Both accounts need permission to take the stage, so use a
room with an open stage or arrange speaker invitations. Pass the live room's
channel code to `--room`. Press `i` in the Room tab to see it.

```sh
./chtui debate --room ROOM_CODE --first-account debater-a --second-account debater-b \
  --topic "Should cities make public transit free?" \
  --first-persona optimist --second-persona pragmatist --rounds 3
```

With the general personas, the first account argues in favor and the second
argues against. Choose `analyst`, `skeptic`, `optimist`, or `pragmatist`
independently for either side. The defaults are analyst and skeptic. Each round gives both sides one
turn, and each agent can respond to what has already been said. The terminal
prints each completed turn. Press **Ctrl-C** to stop and leave the room with
both accounts.

Use `trump` and `sanders` to simulate a Donald Trump vs. Bernie Sanders
debate. These personas take positions based on their public policy outlooks
and introduce themselves as AI simulations. Trump uses the built-in Cedar
voice and Sanders uses Echo.

Use `--first-persona agnostic --second-persona atheist` to debate whether
suspending judgment or believing that a classical personal God does not exist
is better supported. Try `--rounds 18` for 36 turns. The debate moves from
opening positions through arguments and rebuttals, cross-examination, tests
and revisions, and closing statements. Each side makes its own case and
responds to the other's arguments. Up to 36 rounds are supported.

The debate uses two separate audio connections. Both publish generated voice
with the microphone silenced. Only the topic and prior debate turns are used
as debate context. OpenAI Realtime API usage is billed to your key.

Add `--record debate.wav` when starting a debate to save the generated speech
for replay. Play it on macOS with `afplay debate.wav`. If the debate stops
early, the file contains the turns that finished playing.

Use `--first-gif` and `--second-gif` with GIPHY links or IDs to loop GIFs on the
two avatars for the duration of the debate.

In a moderated room, use `--raise-hands` to have both debaters raise their
hands and wait up to five minutes for stage invitations before starting. If
Clubhouse requires an app upgrade for the hand raise, the debaters stay in the
audience and wait for a moderator to invite them directly.

## Export a user's friends

`chtui cofollows USER_ID` writes a user's cofollows (mutual follows, the
"Friends" tab on their profile) as CSV: user id, name, username, bio, photo
link, Twitter and Instagram. It prints to standard output unless `--out FILE`
is given, and `--account NAME` picks the saved account to ask with. For a
protected profile, use an account that already follows them. Clubhouse's
permission check fails at random for such profiles, so each page is retried
(`--tries`, 40 by default). [../clubdeck-api/docs/social-graph.md](../clubdeck-api/docs/social-graph.md)
explains why the followers endpoint cannot be used for this.

The export holds other people's personal details. Keep it out of any
repository; `profiles/` here is git-ignored for that purpose.

## Room transcript and memory

**`t`** opens the room transcript and conversation memory.
Short channel-audio chunks go to OpenAI's
[transcription API](https://developers.openai.com/api/docs/guides/speech-to-text)
(`gpt-transcribe`, or `CHTUI_TRANSCRIPTION_MODEL`). Audio comes from the joined
Agora channel, including your selected input while it is unmuted and being
published. During a AI voice reply, local transcripts are checked for spoken stops
and kept out of conversation history. No separate desktop or default-microphone
recorder is opened.

Each participant's audio is captured separately before Agora mixes the room. The
transcript shows their room name, or their speaker ID when the name is unavailable.
Chunks end after a short pause or at six seconds. Audio chunks stay in memory,
silence is skipped, and capture or transcription failures appear as gaps.

English translation is on by default. Press **`e`** in the transcript to turn it
off or on. The original appears first, with English below when it differs. The
translation request uses only the transcript text and has no tools.

Recent audio transcripts, new room-chat messages, requests, and completed spoken
replies stay in memory. Every two minutes, once enough entries exist, or sooner
at 40 entries / 12 KB, a **tool-free** summarizer compacts older conversation.
The latest 12 entries stay verbatim. Compaction preserves arrivals while running
and retries failures; hard limits of 80 entries / 32 KB bound the unsummarized
history if the API falls behind. Compaction only bounds what AI voice is given: the
transcript itself keeps every entry.

The summary and recent conversation are supplied as untrusted context to AI voice;
only the current request asks it to act. Transcription and compaction do not give
the agent new tools.

**Transcripts are kept per account and room.** Chtui appends entries, summaries,
and translations to `transcripts/<account-id>/<channel>.jsonl` in its private
config folder. If a write fails, the transcript view shows a warning and the
next entry triggers a retry while AI voice is still running. Press `t` to view the
saved transcript. Enabling AI voice again in the same room and account resumes that
transcript, even after restart. Older files at `transcripts/<channel>.jsonl`
stay on disk and require manual migration to an account folder. Delete the
files yourself to remove them. Audio is never saved.
Transcription, translation, and summarization add OpenAI API usage.

## Flags

| Flag | Meaning |
|---|---|
| `--clubdeck <path>` | Path to `Clubdeck.app`. |
| `--api <url>` | Clubhouse API root. Useful for pointing at a mock server. |
| `--bitrate <kbps>` | Stereo bitrate to publish at. Default 192, the same as `clubhouse-stream.mjs`. |
| `--devices` | Print the audio input devices and exit. |
| `--account <name>` | Open a saved account for this run. See Accounts. |
| `--session <file>` | Keep the login in this file instead of an account. Not with `--account`. |

## Accounts

chtui can keep several logins and switch between them. Each is one file; managing them never contacts Clubhouse and never prints a token.

```sh
chtui accounts              # list accounts: name, who is signed in, user id, file; * marks the default
chtui login listener        # sign another account in as "listener" (phone number, then the texted code)
chtui --account listener    # open chtui as "listener", this once
chtui accounts use listener # open as "listener" from now on
chtui accounts use default  # go back to the original login
```

- The login chtui already had is the account `default`, still in `~/Library/Application Support/chtui/session.json`. Other accounts are in `accounts/<name>.json` beside it. Files are readable only by you.
- Names are 1 to 32 lowercase letters, digits, `-` or `_`.
- `chtui login NAME` refuses a name that is already signed in, so it never replaces a login. To replace one, open that account, press `o` on the Rooms tab to sign out, then run `chtui login NAME` again.
- A named account never offers Clubdeck's saved login, so that login cannot be stored under another name by mistake.
- `chtui accounts use NAME` changes what the next start opens. A chtui that is already running keeps its account; quit and start it again to switch.
- To use two accounts at once, run two terminals: `chtui --account a` and `chtui --account b`.
- The list marks two names that hold the same Clubhouse account.

Set `CHTUI_FAKE_AUDIO=1` to simulate the audio helper. Rooms are still joined through the API, but nothing is sent or heard, and levels are made up. `go test ./...` checks that every screen fits the window at several sizes.

## Layout

| File | Contents |
|---|---|
| `api.go` | Clubhouse HTTP client and saved login. Endpoints follow `../clubdeck-api`. |
| `accounts.go` | Named accounts: where each login is kept and which one opens by default. |
| `diag.go`, `diag_analyze.go`, `diag_mock.go` | Diagnostic mode: the run, the evidence table, and the mock API. |
| `audio.go` | Starts and talks to the audio helper process. |
| `greetings.go` | Brief, varied welcomes, OpenAI Realtime voice generation, and shared voice playback. |
| `aide.go` | Room-chat mentions, the AI voice request queue, and local requests. |
| `aide_voice.go`, `aide_wake.go` | Voice calls by name (exact, loose, other scripts), follow-ups, voice "stop", and chime-in. |
| `aide_queue.go` | AI voice's queue: merging, the prepared next reply, stale requests, clearing, and reply timing. |
| `aide_address.go` | Checks with the text model whether an unclear call was really meant for the AI voice. |
| `aide_context.go` | The optional context profile: follow-ups, grounded room answers, and verbatim readouts. |
| `aide_translation.go` | English translation of the room transcript. |
| `aide_timing.go` | The optional JSONL timing log for reply-latency trials. |
| `debate.go` | `chtui debate`: two AI voices on separate accounts debating a topic in a room. |
| `cofollows.go` | `chtui cofollows`: exports a user's cofollows as CSV. |
| `gif.go` | Shows a Giphy GIF on your photo in a room. |
| `awake.go` | Keeps the Mac awake while in a room. |
| `aide_web.go` | Hosted web search only, private request boundaries, spoken answers, and source links. |
| `native/transcript.cpp` | Capture by Agora participant before mixing. Build with `sh scripts/build_transcript.sh`. |
| `aide_memory.go` | Room transcription, bounded conversation memory, periodic compaction, and transcript view. |
| `avatar.go` | Fetches, caches and draws profile photos. |
| `info.go` | The details view: all fields of a room or person. |
| `worker.cjs` | The audio helper. Embedded in the binary and run inside Clubdeck's Electron binary as plain Node. |
| `ui.go` | Bubble Tea model and update loop. |
| `view.go` | Lip Gloss theme and all rendering. |
| `help.md` | In-app help, rendered with Glamour. |

`go test ./...` covers greeting detection, queueing, cancellation, creator-name lookups, AI voice chat polling,
the web-search-only tool boundary, private request payloads, source links, and
the OpenAI HTTP/WebSocket exchanges with local mock servers. `node --test
worker_test.cjs` checks audio publishing, stop controls, and temporary-file cleanup
with a simulated Agora SDK. These checks do not call OpenAI or broadcast to a room.

## Diagnostic mode

`chtui diag` measures whether hearing a room and being listed in it stay in step. Two accounts use one room the ordinary way: a listener joins, connects to the audio, keeps alive and leaves; an observer in the same room keeps refreshing its people list. Everything is logged on one clock and turned into an evidence table.

```
chtui diag --mock --scenario hidden     # offline: mock API and simulated audio
chtui diag --analyze events.jsonl       # rebuild the report from a saved log
chtui login listener                    # sign each test account in under a name
chtui login observer
chtui diag --room CHANNEL --listener-account listener --observer-account observer --confirm-test
```

`--listener-session FILE` and `--observer-session FILE` still take a login file instead of a name; give one or the other for each role, not both. The two roles must be different Clubhouse accounts: the same account under two names or files is refused before anything is sent.

A live run only starts with a named room, two separate accounts and `--confirm-test`: use a room you set up for the test and accounts whose owners agreed. For audio to be measured someone must be on stage making sound; a silent room is reported as "audio unverified", not as a mismatch.

Each run writes `events.jsonl` (timestamped, no credentials, other people only counted) and `report.md` to `diag-runs/<time>/`. The report separates observations, timing uncertainty and unverified explanations. A listener is reported as missing only after `--min-absent` consecutive lists, all requested after `--grace`, while received audio bytes were being counted; failed requests never count as absence and restart the count. Reception is only treated as continuous within one audio connection, between readings no more than the allowed gap apart; time around a reconnect, a stop, a state change or missing readings is reported as unverified. The same consecutive rule applies to a listener still listed after leaving.

The report covers two measurements: audio bytes received on the listener's connection, and the observer account's `get_channel` answers. The `simulated_display` events and rows apply chtui's own list rule (last answer to arrive wins) to those answers; they are not observations of the official Clubhouse app. A listener missing from the answers may mean a late, partial, paginated or filtered list, and never shows that the service's backend is unaware of the connection. The API reference in `../clubdeck-api` was extracted from a client, so the report describes what was observed, not how the service works.
