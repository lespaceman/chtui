# chtui

Stream any **audio input** on this Mac into a **Clubhouse** room, from the terminal.

## Tabs

Press `tab`, or `1` `2` `3`, to move between tabs.

- **Rooms** lists the live rooms on your feed. Scroll to the end or press `m` for more.
- **Friends** shows who is online, when the others were last active, and which
  room a friend is in. Press `enter` on a friend in a room to preview it.
  Press `f` to see your **friend requests**: `enter` accepts one, `delete`
  declines it, and `f` goes back. The tab shows how many are waiting.
- **Room** appears while you are in a room. You can visit the other tabs
  without leaving it.

## Joining

Choosing a room opens a preview with the head counts and the few people
Clubhouse shares before you join. Then:

- `enter` joins, ready to speak (you still press `s` to go on stage).
- `l` joins as a listener.

Joining a room leaves the one you are in, without ending it.

## Starting a room

Press `n` on the Rooms tab and type a title. `tab` picks who can join
(friends, friends of friends, social or public). `↑` `↓` optionally picks one
of your houses to start the room in; it starts outside any house by default.

## In the room

People on stage are drawn as photo tiles, the audience as a grid of small
photos. `★` marks moderators and `⊘` someone who has muted.

**While someone talks, their frame turns heavy, takes a colour from green to
red with their volume, and its bottom edge becomes a moving equalizer.**

Press `i` for **details**: every field Clubhouse sent about the room, ids
included. Pick a person with `←` `→` first and `i` shows their details instead.
It also works on a room in the list, a preview, and a friend.

Press `g` to show a **GIF** on your photo: paste a Giphy link or id, press
`tab` to choose between playing it once (about 30 seconds) or in a loop, then
`enter`. A loop keeps going on every tab until you press `g` and then `enter`
with nothing typed, or leave the room.

To **invite a friend** to the room, press `v`: it opens the Friends tab, where
`v` on a friend sends them the invitation. If you are a moderator, moving onto
someone in the audience offers `enter` to **invite them to the stage**.

To make a speaker a **moderator**, move onto them with `←` `→`. If you are a
moderator and they are not, the option appears: press `enter`, then `y`.

> You can only stream from the stage. Joining never asks to speak for you: you
> land in the audience unless you are already on stage. Press `h` to raise
> your hand, and `s` to go on air once the stage is open or a moderator
> invites you.

## Two-agent debate

Run `chtui debate --help` from your shell to connect two saved accounts to the
same room and start a spoken debate. Choose each agent's persona with
`--first-persona` and `--second-persona`. Both accounts need access to the
stage, and the debate requires `OPENAI_API_KEY`.

## Voice greetings

Set `OPENAI_API_KEY` before launching chtui. On stage, press **`w`** in the Room
tab to enable or disable welcomes for new speakers **and listeners**. Welcomes
vary naturally and include the creator and room title, for example:
**Hey Ada! Welcome to Sam's room, Late Night Jazz. Glad you're here!**
They stay under 15 seconds and 35 words; an absent room title is omitted.
No bio, club details, or extra commentary are included.

Greetings start off in each room. They run on every tab and play one at a time.
Greetings wait for a short gap in audible speech and start after at most 1.5
seconds. Once audio starts, four seconds of continuous speech pauses playback
until the next gap. Brief overlap is possible while speech is detected.
The roster refreshes every 10 seconds; existing members and repeat entries are
skipped. Muting pauses pending greetings and stops the current one. Disabling or
leaving cancels them; being moved off stage turns greetings off. The Room tab
shows the status and logs the spoken text or any error.

OpenAI Realtime generates the voice; Whisper is for transcription, not speech
generation. Only the names and room title are sent to OpenAI for greetings, never room audio.
API use is billed to your key. `CHTUI_GREETING_MODEL` and `CHTUI_GREETING_VOICE`
can override the default Realtime model and voice. The host sees each greeting
in the log; the generated audio is sent directly to the room to avoid local echoes.

## Ask the AI voice

With `OPENAI_API_KEY` set and your account on stage, press **`a`** on any tab
while in a room to enable or disable the AI voice. The footer
shows **`a AI voice off`** or **`a AI voice on`**. Anyone, including listeners, can tag
your account's handle (**`@yourusername`**, the account you're signed in
with) in room chat for a spoken reply:

- `@yourusername tell a joke`
- `@yourusername why is the sky blue?`
- `@yourusername say happy birthday to Anu`
- `@yourusername search the web for today's space news`

To call the AI voice aloud, say the signed-in Clubhouse account's first name, last
name, or username. Say the name on its own or include it in your question.
AI voice combines chunks from the same speaker and checks ambiguous mentions
before queueing a reply. Use the username if someone in the room shares the
first or last name. To stop playback and clear pending requests, say the
username with a complete command such as “yourusername, stop” or “yourusername, നിർത്തൂ”.

Press **`y`** to toggle **chime-in** (on by default when AI voice is enabled). With chime-in on, AI voice
may speak up unasked when it has something to add. It waits at least 25 seconds
between audible chime-ins and 10 seconds after a reply.

AI voice starts after a 0.5-second gap in audible speech. A ready reply has up to
8 seconds to find a gap, and a chime-in has up to 2 seconds. Audio expires if
the room stays busy.

**Queue.** The next reply is prepared while the current one plays. Several
messages from the same person, typed or spoken, are merged into one request and
answered together; a new message from someone whose answer is still being
prepared restarts it with both. Requests still waiting after two minutes are
dropped, and a real request replaces a pending chime-in. Press **`x`** to stop
the current reply and clear everything waiting. The log shows how long each
reply took and where: thinking (including search), voice, and waiting for a turn.

AI voice chooses the language from the request, or uses a language you explicitly
ask for. Replies are short, up to 30 seconds. It handles spoken requests and general
knowledge, and can search the web for current facts. **Web search is its only
tool.** It cannot read your files, environment, credentials, apps, or other system
data, run code, moderate the room, or take other actions. Only the submitted
request and bounded room conversation memory are sent to the answering model.
No private profiles or host system data are attached.

Press **`b`** on any tab for the latest reply and clickable source links. Search
runs at OpenAI, with at most three tool calls per answer. The voice model reads
the completed answer and has no tools. `CHTUI_AIDE_MODEL` can select another
Responses model supporting web search. OpenAI API usage is billed to your key.

Press **`@`** on any tab while in a room to type a local request; **`enter`** queues it for the room to
hear, **`esc`** cancels. This also works when room chat is unavailable. Local requests
are not posted as chat messages.

Room chat is checked every three seconds. Existing messages are skipped when
AI voice starts. New room chat and completed replies are remembered for follow-ups.
Greetings and AI voice have separate toggles and share one voice at a time. Muting
pauses pending work; disabling, leaving, or losing the stage cancels AI voice.

## Transcript and conversation memory

Enabling AI voice also transcribes **room audio through OpenAI**. Press **`t`** on
any tab to read the transcript and history. Audio is processed in short chunks,
so transcription takes a few seconds. The selected local input is included only
while published and unmuted; AI voice's own voice and muted input are excluded.
Each audio line shows the speaker's room name or their Agora ID if the name is
unavailable. Press **`e`** in the transcript to toggle English translation,
which appears below the original when available. No audio recording is kept.

AI voice remembers the transcript, new room chat, and completed replies while you
chat. Older conversation is summarized periodically, keeping the latest 12
entries unchanged. The summarizer has no tools. Transcription errors and missing segments are possible. Backlogs are bounded and
skipped audio is marked as a gap. Transcription, translation, and summaries use your OpenAI key.

Each room has its own transcript, saved in `transcripts/<channel>.jsonl` in
chtui's config folder and **never deleted by chtui**. Disabling AI voice or leaving
only stops transcription: **`t`** still shows the room's transcript, and
enabling AI voice in that room again continues it. A different room starts a new one.
`CHTUI_TRANSCRIPTION_MODEL` can override the default `gpt-transcribe` model.

## Audio devices

Press `d` on any tab to choose what goes on air. Press `tab` there to choose
the **output** the room plays on instead. Switching while on air takes
effect at once, without reconnecting. chtui remembers your last choice.

To send music or another app's sound, install a loopback device such as
**BlackHole**, make it the Mac's output (or add it to a Multi-Output Device),
then pick it here.

Only one input is on air at a time. To talk instead of playing music, press
`d` and pick your microphone; pick the loopback device again to go back. With
a microphone on air, listen on headphones, or it picks up the room from your
speakers and people hear themselves.

**When a device drops out.** Every switch is checked and retried until the
device is really in use; the log says `Now streaming …` once it is. If the
input is unplugged, chtui sends silence (the badge shows INPUT LOST) instead of
falling back to another microphone, and resumes when it is back. If the chosen
output disappears while you are on air, the room goes quiet here rather than
playing on the Mac's default output, which might feed back on air.

**Hearing both without echo.** Make a Multi-Output Device (your speakers or
headphones plus BlackHole) the Mac's output, so you hear your music while it
also goes on air. Then set chtui's output to the speakers or headphones
themselves. The room then never reaches BlackHole, so nothing is sent back.
If you cannot separate them, press `p` to turn the room's sound off.

## Keys

| Where      | Key           | What it does                              |
| ---------- | ------------- | ----------------------------------------- |
| Tabs       | `tab` `1` `2` `3` | Switch tab                            |
| Lists      | `↑` `↓` `enter` | Move and choose                         |
| Rooms      | `c`           | Preview a room by code or link            |
| Rooms      | `n`           | Start a new room                          |
| Rooms      | `m`           | Load more rooms                           |
| Rooms      | `o`           | Sign out of chtui                         |
| Rooms, Friends, Preview | `r` | Refresh                              |
| Preview    | `enter` / `l` | Join ready to speak / join as a listener  |
| Room       | `↑` `↓`       | Scroll the people                         |
| Room       | `←` `→`       | Pick a person                             |
| Room       | `enter`       | Make the picked speaker a moderator       |
| Room       | `g`           | Show a GIF, once or in a loop             |
| Room, Friends | `v`        | Invite a friend to the room you are in    |
| Friends    | `f`           | Show friend requests, or back to friends  |
| Requests   | `enter` / `delete` | Accept / decline the friend request  |
| Room       | `enter`       | Invite the picked listener to the stage   |
| Room       | `p`           | Turn the room's sound on or off           |
| Room       | `w`           | Enable or disable AI voice greetings     |
| Any tab, while in a room | `a` | Enable or disable AI voice requests       |
| Any tab, while in a room | `@` | Ask AI voice for a spoken reply           |
| Any tab, while in a room | `b` | Read AI voice's latest reply and sources  |
| Any tab, while in a room | `t` | Read the room's transcript and memory |
| Any tab, while in a room | `y` | Turn AI voice's chime-in on or off        |
| Any tab, while in a room | `x` | Stop AI voice and clear what is waiting   |
| On air     | `m`           | Mute or unmute                            |
| Audience   | `h`           | Raise or lower your hand                  |
| Audience   | `s`           | Step on stage, if it is open              |
| Room       | `q`           | Leave the room                            |
| Any tab    | `i`           | Details of the room or person under the cursor |
| Any tab    | `d`           | Choose the input; `tab` for the output    |
| Any tab    | `?`           | This help                                 |
| Anywhere   | `ctrl+c`      | Leave the room, if in one, and quit       |

## Good to know

- Leaving a room you started or moderate asks whether to **end it for everyone**
  or **leave it open**. In any other room you simply leave.
- Joining another room leaves the current one open.
- Voice processing is off and audio goes out as 48 kHz stereo, so music survives.
- The original login is the `default` account, kept in
  `~/Library/Application Support/chtui/session.json`. Named accounts are kept
  in `accounts/<name>.json` beside it.
- Run `chtui accounts` to list saved accounts, `chtui login NAME` to sign in
  another, and `chtui --account NAME` to open one. `chtui accounts use NAME`
  selects the account for the next launch; an already-running app is unchanged.
- Photos are cached in `~/Library/Caches/chtui`.
- Audio runs on the Agora SDK inside `Clubdeck.app`, so Clubdeck must be installed.
