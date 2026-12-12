# Malayalam voice implementation plan for Aide

Fix spoken stop and address handling first. Then make the Malayalam–English transcription prompt and `cedar` available for independent trials. Keep the current per-speaker capture, text answer, Realtime readback, and room playback pipeline. In the pilot, Aide answered a question directed at another person, missed a Malayalam stop command, and made substantial errors on mixed speech. The pilot also identified two candidates worth retesting on room audio. [Malayalam pilot results](malayalam-voice-research.md#validation-on-28-november-2026) · [Voice-turn plan](voice-turn-plan.md#delivery-and-validation)

## 1. Recognize Malayalam calls and stops locally

- Add the reviewed spelling `എയ്ഡ്` for Aide itself to the built-in aliases in [aide_wake.go](aide_wake.go). It should be available from the first transcript, including when session alias generation fails. Keep generated owner aliases and alternate spellings as candidate evidence for addressing.
- Normalize Unicode to NFC before matching. Preserve Malayalam vowel signs and marks. Add a small list of complete Malayalam stop commands beginning with `നിർത്തൂ` and `നിർത്തു`. Recognize a stop only when it includes a trusted wake name or follows a held bare-name call from the same UID. Match the whole command after removing the wake name and supported polite fillers so `എയ്ഡ്, പാട്ട് നിർത്തിയത് എന്തിന്?` remains a question.
- Route confirmed stops through `clearAide` before any address or answer request. Reuse the existing generation and stale-transcript checks so a delayed transcript or model result cannot revive the cleared turn. Preserve the existing local stop shortcut and test the spoken path when transcript capture is available during playback. [Voice routing](aide_voice.go#L137) · [Queue cancellation](aide_queue.go#L234)

**Done when** a Malayalam stop clears active and waiting Aide replies in replay, including split chunks from one speaker. English and mixed-script stops still work. Third-person mentions, quotations, extended phrases, and chunks from different UIDs cannot trigger the new immediate stop path.

## 2. Confirm ambiguous address before queuing a reply

- At the end of per-UID turn assembly, directly accept explicit calls such as “Hey Aide” and an isolated canonical name after the existing grace period. Route unclear name placement, name suffixes, owner aliases, phonetic matches, and possible quotations or third-person mentions through a dedicated address check. A matching name alone supplies evidence that it was spoken.
- Use the configured text model with a strict `addressed`, `other`, or `unclear` result, no tools, and a small speaker-labelled context window. Include examples for a third-person mention directed at Meera and a Malayalam question followed by Aide’s name. Run the check before `queueAide` because queueing can merge requests or cancel pending chimes. Chat tags and the local composer continue through the explicit request path. Keep the answer model’s existing `SKIP` check for follow-ups and as a secondary check. [Turn release](aide_voice.go#L296) · [Queue behavior](aide_queue.go#L76)
- Bound the address request to an initial 1.5-second trial deadline within the turn’s remaining freshness. Enqueue a checked turn only on a current `addressed` result. Discard results superseded by renewed speech from that speaker, stop, mute, stage loss, session change, or expiry. Reassemble a continuing turn under its existing deadline. Log decision, duration, and discard reason with existing timing IDs. Keep raw transcript text out of timing logs.

**Done when** the pilot’s Meera case and quoted mentions cause no answer or synthesis request. Direct calls in Malayalam and mixed speech work with the name before or after the question. A timeout, malformed result, or delayed result after stop cannot start a reply.

## 3. Trial Malayalam–English transcription

- Add one opt-in profile, proposed as `CHTUI_TRANSCRIPTION_PROFILE=ml-en`, for rooms that primarily use Malayalam and English. Extend the existing multipart request to send `languages[]=ml`, `languages[]=en`, and the pilot’s short bilingual script prompt with `gpt-transcribe`. Use the existing request fields for the default profile and custom STT models. Surface unsupported profile and model combinations at startup. [Transcription dispatch and request](aide_memory.go#L341)
- Preserve the returned transcript for history, captions, intent, and wake matching. Treat language hints as soft evidence. Let explicit language requests take priority, and base the reply language on the substantive part of the current turn so an English name or loanword alone does not switch the reply.
- Replay the same samples under the legacy prompt, language hints alone, and the bilingual prompt. Track script choice separately from semantic errors, including spoken amounts, dates, and names. Keep literal wake keywords out of the initial profile so their effect can be measured separately if needed.

**Done when** a mock verifies the exact multipart fields and within-speaker order, and the new profile improves mixed-speech transcription on held-out clips without increasing false audible wakes or wrong critical details.

## 4. Trial `cedar` for Aide replies

- Add a Aide-specific voice override, proposed as `CHTUI_AIDE_VOICE=cedar`. Without the override, inherit the existing voice setting. Apply the selected voice to both the prewarmed Realtime connection and retry. Keep `gpt-realtime-2.1` as the pilot model and use the same answer text for both voices. This allows the voice trial to run independently of transcription changes. [Voice defaults](greetings.go#L101) · [Aide synthesis and retry](aide_web.go#L112)
- Keep the existing normalized readback check and retry. Record first-take rejection, recovery on retry, and time to audio ready. Include Malayalam names, dates, amounts, and intra-sentence English in blind comparisons. Choose a default only after native listeners assess pronunciation, naturalness, and preservation of details.

**Done when** the two voice choices work through Aide’s normal playback path, retry uses the configured voice, and the native listening results and readback reliability support the selected voice.

## Rollout and acceptance

1. Land local wake and stop handling, then address confirmation. Run the Go suite and playback worker tests plus targeted cases for a startup alias, mixed-script and split stops, third-person address, late results, and existing English calls. Add a mocked Responses test confirming that a rejected turn never enters the answer queue.
2. Collect a consented holdout across several native speakers. As a proposed starting set, use at least 30 direct calls, 30 bystander or quote cases, and 15 stop commands, with English controls and separate quiet and busy room trials. Include short pauses, mixed scripts, similar-sounding names, playback overlap, and numbers. Label intended addressee, corrected amounts, expected language, and end of speech.
3. Replay the same cases against the baseline and candidate. Require zero false audible replies on the labelled bystander cases, no loss of explicit-call recall versus baseline, and zero unintended stops. Each canonical stop in the holdout should clear playback and queued work. Report p50 and p95 speech-end to playback-start and stop-to-silence, with address-check time visible separately.
4. Enable the transcription profile and the voice override one at a time in a small live Malayalam room trial. Compare false audible wakes per room-hour, critical-entity accuracy, native listener preference, and playback latency with the baseline. Keep both overrides opt-in until the live results support adoption. Use the existing controls to revert either trial independently.
