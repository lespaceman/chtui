# Create channel (start a room)

`POST https://www.clubhouseapi.com/api/create_channel`

Starts a new live room and puts the caller on stage as speaker and moderator. The response is the full room object plus the credentials needed to connect to audio and real-time events.

Sources: Clubdeck 2.6.5 client code (`createChannel`) and one live call captured on 2026-11-17 (status 200, `privacy_level: "friend"`, with a link, no house). Anything marked "not observed" comes from the client code or from `/get_create_channel_targets` only. Example values below are placeholders, not captured data.

## Request

### Headers

| Header | Value |
|---|---|
| `Authorization` | `Token <auth token>` |
| `Content-Type` | `application/json; charset=utf-8` |
| `CH-UserID` | your numeric user id |
| `CH-DeviceId` | upper-case UUID for the device |
| `CH-AppVersion` / `CH-AppBuild` | Clubdeck sent `24.01.02` / `3375` |
| `CH-Languages` / `CH-Locale` | `en-US` / `en_US` |
| `User-Agent` | `clubhouse/3375 (iPhone; iOS 17.1.2; Scale/3.00)` |

### Body

| Field | Type | Sent by Clubdeck | Meaning |
|---|---|---|---|
| `topic` | string | always | Room title. |
| `privacy_level` | string | always | Who can join. See [privacy levels](#privacy-levels). |
| `is_replay_enabled` | boolean | always | Record the room for replay. |
| `is_chat_enabled` | boolean | always | Turn on the in-room text chat. |
| `source` | integer | always | Where in the app the room was started. Clubdeck defaults to `14`; other values are not known. |
| `link` | string (URL) | only if set | Pins a link in the room. It comes back in `links[]`. |
| `social_club_id` | integer | only if set | Start the room inside a house. Not observed. |
| `social_club_event_id` | integer | only if set | Start the room for a scheduled house event. Not observed. |

Which fields the server requires is not known; Clubdeck always sends the first five.

House ids can be larger than a JavaScript number can hold exactly (for example a 19-digit id). Send and parse them as strings or big integers, or the last digits will be wrong.

### Example

```sh
curl -X POST https://www.clubhouseapi.com/api/create_channel \
  -H 'Authorization: Token <auth token>' \
  -H 'Content-Type: application/json; charset=utf-8' \
  -H 'CH-UserID: <user id>' \
  -H 'CH-DeviceId: <DEVICE-UUID>' \
  -H 'CH-AppVersion: 24.01.02' -H 'CH-AppBuild: 3375' \
  -H 'CH-Languages: en-US' -H 'CH-Locale: en_US' \
  -H 'User-Agent: clubhouse/3375 (iPhone; iOS 17.1.2; Scale/3.00)' \
  -d '{
    "topic": "Office hours",
    "privacy_level": "friend",
    "is_replay_enabled": false,
    "is_chat_enabled": true,
    "source": 14,
    "link": "https://example.com/"
  }'
```

## Privacy levels

The valid values are the keys of `channel_capabilities` returned by `POST /get_create_channel_targets`. Only `friend` was exercised against `/create_channel`.

| `privacy_level` | Hand raise | Topics | Auto speaker approval | Default hand-raise queue |
|---|---|---|---|---|
| `public` | yes | yes | no | 0 (open stage) |
| `social` | no | no | yes | 0 |
| `friend_of_friend` | no | no | yes | 0 |
| `friend` | no | no | yes | 0 |
| `closed` | no | no | yes | 0 |
| `club` | yes | yes | no | 2 (request to join) |

For every level, pinned links are available, replay was reported as unavailable for this account, and chat defaults to permission `1` (open chat).

`/get_create_channel_targets` (POST, empty JSON body) is what the app calls before showing the "start a room" sheet. Besides `channel_capabilities` it returns:

- `targets[]`: houses you can start the room in, each with `target_type` (`social_club`), the `social_club` object and its own `target_capabilities`.
- `events[]`, `clubs[]`: scheduled events and clubs you can start a room for (both empty in the capture).
- `channel_chat_default_on`, `web_listening_default_on`: defaults for the toggles.
- `language`, `language_native_name`, `conversation_prompts`, `display_games`.

## Response

Status 200 with a JSON object. The fields fall into these groups.

### Identity

| Field | Type | Notes |
|---|---|---|
| `success` | boolean | `true` on success. |
| `channel` | string | Short room code, e.g. `mWJKJy7n`. This is the id every other room endpoint takes. |
| `channel_id` | integer | Numeric room id. |
| `creator_user_profile_id` | integer | Your user id. |
| `time_created` | string (ISO 8601) | |
| `topic` | string | Echo of the request. |
| `url` | string | Shareable `https://www.clubhouse.com/room/...` invite link, with tracking parameters. |
| `language` | string or null | |

### Privacy and mode

| Field | Type | Notes |
|---|---|---|
| `privacy_settings` | object | `type` (the privacy level), `display_text`, `tooltip_text`. |
| `is_private`, `is_social_mode`, `is_social_club_lounge` | boolean | |
| `is_nsfw`, `is_preview`, `is_trending_topic_channel` | boolean | |
| `club`, `social_club` | object or null | Set when the room belongs to a club or house. Null in the capture. |
| `is_club_member`, `is_club_admin`, `is_club_follower`, `is_club_pending_accept`, `is_pending_accept_club_rules` | boolean | |

### Connection credentials

Treat all of these as secrets.

| Field | Type | Notes |
|---|---|---|
| `token` | string | Agora audio token for this room and user. |
| `rtm_token` | string | Agora messaging token. Empty in the capture. |
| `pubnub_token` | string | Token for the room's PubNub channels. |
| `pubnub_origin` | string | PubNub host, `clubhouse.pubnubapi.com`. |
| `pubnub_enable` | boolean | |
| `pubnub_heartbeat_value`, `pubnub_heartbeat_interval` | integer | Presence heartbeat settings, in seconds (20 and 9). |
| `pubnub_time_token` | integer | Starting point for the PubNub subscription. |
| `should_join_muted`, `agora_native_mute` | boolean | |
| `feature_flags` | string[] | Audio feature switches, e.g. `MUSIC_STANDARD_STEREO`. |

### People

`users[]` lists everyone in the room. Right after creation it holds only the creator, with `is_speaker: true` and `is_moderator: true`. Each entry has:

- Identity: `user_id`, `name`, `first_name`, `username`, `photo_url`, `twitter`, `skintone`.
- Stage state: `is_speaker`, `is_moderator`, `is_invited_as_speaker`, `time_joined_as_speaker`.
- Relationship and status: `is_followed_by_speaker`, `is_cofollowed_by_speaker`, `is_social_club_member`, `is_web_listener`, `is_paid_user`, `is_eligible_for_paid_reactions`, `is_photo_nsfw`.
- Room extras: `channel_emoji`, `selected_poll_option_id`.

`welcome_for_user_profile` is null unless the room is a welcome room.

### Stage and hand raise

| Field | Type | Notes |
|---|---|---|
| `handraise_queue_setting` | integer | Current mode: `0` open stage, `2` request to join. |
| `handraise_queue_options` | object[] | Each has `value`, `label`, `short_label`, `sub_label`. |
| `is_handraise_enabled`, `is_handraise_available` | boolean | |
| `handraise_permission` | integer | |
| `is_automatic_speaker_approval_available` | boolean | |
| `show_last_speaker_warning`, `hide_moderator_indicator` | boolean | |

### Chat, links, replay

| Field | Type | Notes |
|---|---|---|
| `is_chat_enabled` | boolean | Echo of the request. |
| `chat_permission` | integer | `1` open chat, `2` followers of the host. |
| `chat_permission_options` | object[] | Same shape as `handraise_queue_options`. |
| `is_room_chat_available`, `is_gif_enabled`, `is_web_listening_enabled` | boolean | |
| `links[]` | object[] | Pinned links. Each has `link_id`, `display_link`, `target_link` (a `clubhouseapi.com/r/...` redirect), `link_title`, `link_description`, `link_preview_url`, `from_user_id`, `from_name`, `from_photo_url`, `is_suggested`. |
| `is_pinned_links_available`, `is_suggested_links_available` | boolean | |
| `topics[]`, `is_topics_available` | array, boolean | |
| `is_replay_enabled`, `can_disable_replay`, `is_replay_hidden_from_profile` | boolean | |
| `clips_permission` | integer | |
| `is_saved`, `can_save` | boolean | |

### What you are allowed to do

`user_capabilities` is an object of booleans. As creator the capture had these set to true: `can_end_room`, `can_share`, `can_invite`, `can_edit_pinned_links`, `can_disable_room_chat`, `can_remove_speakers`, `can_mute_speakers`, `can_edit_handraise_queue`, `can_edit_background_music`, `can_edit_room_title`, `can_post_to_chat`, `can_speak`, `can_gif_react`, `can_manage_channel_user_poll`.

The rest were false: `can_save`, `can_disable_replay`, `can_change_enable_web_listening`, `can_update_suggested_links`, `can_send_paid_reacts`, `can_send_paid_react_thanks`, `can_view_moderator_actions_history`, `can_edit_host_banner`, `stage_removed`, `can_rejoin_stage_directly`, `can_view_channel_user_poll_votes`.

### Reactions, polls, misc

| Field | Type | Notes |
|---|---|---|
| `emoji_reaction_options` | string[] | |
| `emoji_reactions` | object | `channel_reactions`, `audio_reactions`, `profile_reactions`, each a string[] of emoji. |
| `reactions` | object | Same three lists as objects with `id`, `sort_priority`, `emoji`. |
| `is_channel_user_poll_enabled` | boolean | |
| `channel_user_poll` | object | `poll_metadata`, `poll_results` (null until a poll exists), `poll_upsell_card`, `poll_validation_rules` (title 5 to 80 characters, option 5 to 30), `poll_colors[]`. |
| `share_menu_options` | string[] | e.g. `external_share`, `copy_link`. |
| `ping_bar` | object | `mode`, `title`. |
| `paid_tier` | integer | |
| `channel_paid_reactions_active_speaker_limit`, `channel_paid_reactions_ticker_duration_ms` | integer | |
| `are_games_available`, `is_overflow_menu_available` | boolean | |

## Errors

No failed call was captured. Other endpoints return `{"success": false, "error_message": "..."}`, and the client treats a missing `success: true` as failure.

## What the app does next

Captured sequence after a successful create:

1. `POST /join_channel` with `{"channel": "<channel>", "logging_context": {...}}`, about 0.7 s later. Clubdeck called it twice.
2. `GET /get_channel_messages` to load the room chat.
3. Connect to Agora audio with `token` and to PubNub with `pubnub_token`. These are not HTTP API calls.
4. `POST /active_ping` with `{"channel": "<channel>", "channel_id": null}` while in the room. This was seen in a different, longer room session (two pings 46 s apart), not after this create, because the creator left too soon.
5. `POST /leave_channel` with `{"channel": "<channel>", "channel_id": null}` to leave. In the capture the creator left about 10 s after creating.

Related endpoints in the client that were not exercised: `/end_channel`, `/set_channel_title`, `/invite_speaker`, `/make_moderator`, `/change_handraise_settings`, `/add_channel_link`.

The full machine-readable schema is under `/create_channel` in `openapi.yaml`.
