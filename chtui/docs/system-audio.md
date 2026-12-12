# Streaming your Mac's sound into a room

chtui sends one audio input device into the room. macOS has no built-in input that carries "whatever the Mac is playing", so you add a loopback device: a virtual device whose input is whatever is played to its output. This guide uses [BlackHole](https://github.com/ExistentialAudio/BlackHole), which is free. Any loopback device works the same way.

The finished setup:

```
Spotify, browser, any app
          │
          ▼
  Multi-Output Device ──► your speakers or headphones   (you hear it)
          │
          ▼
     BlackHole 2ch ──► chtui input ──► the room          (the room hears it)

  the room's sound ──► chtui output ──► speakers or headphones only
```

## 1. Install BlackHole

```sh
brew install blackhole-2ch
```

Or use the installer from the BlackHole project page. Restart the Mac if "BlackHole 2ch" does not appear in the next step.

## 2. Make a Multi-Output Device

Sending the Mac's sound straight to BlackHole would work, but you would not hear it yourself. A Multi-Output Device plays to several devices at once.

1. Open **Audio MIDI Setup** (in Applications › Utilities).
2. Click **+** at the bottom left and choose **Create Multi-Output Device**.
3. Tick your speakers or headphones, and tick **BlackHole 2ch**.
4. Put your speakers or headphones first in the list and set them as the primary (clock) device. Tick **Drift Correction** for BlackHole.

## 3. Make it the Mac's output

Open **System Settings › Sound › Output** and pick the Multi-Output Device. Everything the Mac plays now goes to your ears and to BlackHole.

macOS does not let you change the volume of a Multi-Output Device with the volume keys. Set the level in the app that is playing, or on the speakers themselves.

## 4. Pick BlackHole as chtui's input

In chtui, press `d` on any tab and choose **BlackHole 2ch**. You can do this before joining or while on air; the stream switches in place. chtui remembers the input by name for next time.

`chtui --devices` prints the input and output devices it can see, if BlackHole is missing from the list.

## 5. Send the room's sound somewhere else

This step prevents an echo. If the room played through the Multi-Output Device, it would reach BlackHole and be sent straight back into the room.

Press `d`, then `tab` to switch to the output list, and choose your speakers or headphones themselves, not the Multi-Output Device. The room then never reaches BlackHole.

If you cannot do that, press `p` in the Room tab to turn the room's sound off on this Mac. You stay on air; you just do not hear the room.

## 6. Check it

Join or start a room and go on stage, then play something. The **LEVEL** meter in the Room tab should move with the music. If it stays at zero:

- The Mac's output is not the Multi-Output Device, or BlackHole is not ticked in it.
- The app that is playing has its own output setting pointing at another device.
- chtui's input is not BlackHole 2ch. The **INPUT** line in the Room tab shows the current one.

## Talking and playing music

Only one input is on air at a time. To talk, press `d` and pick your microphone; pick BlackHole 2ch again to go back to music. `m` mutes whichever input is selected.

chtui has no mixer, so it cannot put your microphone and the Mac's sound on air together. To do that, use a mixer app that plays your microphone into the Multi-Output Device; this guide does not cover one.

## Sending only one app

The steps above send everything the Mac plays, including notification sounds. To send one app only, leave the Mac's output on your speakers and set just that app's output to BlackHole 2ch, if the app has an output setting. You will not hear that app yourself unless it can play to the Multi-Output Device. Turning on Do Not Disturb is the simpler way to keep notification sounds off air.

## Quality

chtui publishes 48 kHz stereo at 192 kbps with voice processing off, so music is not treated as speech. Set BlackHole and the Multi-Output Device to 48 kHz in Audio MIDI Setup to avoid resampling. `--bitrate` changes the bitrate.
