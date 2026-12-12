# Clubdeck API inventory

Clubdeck 2.6.5 calls 259 Clubhouse endpoints under `https://www.clubhouseapi.com/api`. Endpoints marked "live" were seen in captured traffic. Two more under the same root (`get_cofollows`, `get_user_social_graph`) come from the Clubhouse app 26.12.03; see [docs/social-graph.md](docs/social-graph.md).

## Auth (6)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| GET | `/check_for_update` | checkForUpdate | is_testflight | yes |
| GET | `/check_waitlist_status` | checkWaitlistStatus | none |  |
| POST | `/complete_phone_number_auth` | completeMobileAuth | verification_code, phone_number |  |
| POST | `/record_action_trails` | recordActionTrails | action_trails |  |
| POST | `/resend_phone_number_auth` | requestMobileAuthAgain | phone_number |  |
| POST | `/start_phone_number_auth` | requestMobileAuth | phone_number |  |

## Houses (64)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/add_social_club_location` | addSocialClubLocation | social_club_id, place_id, source |  |
| POST | `/add_social_club_member` | addSocialClubMember | user_id, social_club_id, is_founding_member, event_id |  |
| POST | `/add_social_club_pinned_chat` | addSocialClubPinnedChat | social_club_id, pinned_message_id |  |
| POST | `/add_social_club_topic` | addSocialClubTopic | source, social_club_id, topic_id |  |
| POST | `/approve_social_club_waitlist_user` | approveSocialClubWaitlistUser | social_club_id, source, user_profile_id |  |
| POST | `/can_create_social_club` | canCreateSocialClub | none |  |
| POST | `/create_social_club` | createSocialClub | user_ids, name |  |
| POST | `/create_social_club_event` | createSocialClubEvent | is_replay_enabled, timezone_identifier, is_member_only, title, social_club_id, recurrence_type, description, time_start_epoch, cohost_user_ids |  |
| POST | `/delete_social_club` | deleteSocialClub | social_club_id |  |
| POST | `/delete_social_club_event` | deleteSocialClubEvent | social_club_id, event_id |  |
| POST | `/delete_social_club_message` | deleteSocialClubMessage | social_club_id, message_id |  |
| POST | `/edit_social_club_event` | editSocialClubEvent | is_replay_enabled, timezone_identifier, is_member_only, title, social_club_id, recurrence_type, description, time_start_epoch, event_id, cohost_user_ids |  |
| POST | `/expand_social_club_message_emoji_reactions` | expandSocialClubMessageEmojiReactions | message_id, social_club_id |  |
| POST | `/get_num_social_club_waitlist_users` | getNumSocialClubWaitlistUsers | social_club_id |  |
| POST | `/get_social_club` | getSocialClub | social_club_id, source, is_for_social_club_open, has_finished_onboarding_flow |  |
| POST | `/get_social_club_events` | getSocialClubEvents | none |  |
| POST | `/get_social_club_ignored_waitlist` | getSocialClubIgnoredWaitlist | social_club_id, source |  |
| POST | `/get_social_club_link` | getSocialClubLink | social_club_id |  |
| POST | `/get_social_club_location` | getSocialClubLocation | social_club_id |  |
| POST | `/get_social_club_members` | getSocialClubMembers | social_club_id, is_for_social_club_open, admins_only, next_cursor |  |
| POST | `/get_social_club_message_thread` | getSocialClubMessageThread | social_club_id, message_id_str, next_cursor |  |
| POST | `/get_social_club_messages` | getSocialClubMessages | social_club_id, next_cursor |  |
| POST | `/get_social_club_prompt` | getSocialClubPrompt | social_club_id |  |
| POST | `/get_social_club_question` | getSocialClubQuestion | social_club_id |  |
| POST | `/get_social_club_users_and_contacts_for_invites` | getSocialClubUsersAndContactsForInvites | contacts, social_club_id, next_cursor |  |
| POST | `/get_social_club_waitlist` | getSocialClubWaitlist | social_club_id, source |  |
| POST | `/get_user_social_clubs` | getUserSocialClubs | source | yes |
| POST | `/grant_social_club_invites` | grantSocialClubInvites | social_club_id, user_id, num_invites |  |
| POST | `/ignore_social_club_waitlist_user` | ignoreSocialClubWaitlistUser | social_club_id, source, user_profile_id |  |
| POST | `/join_social_club` | joinSocialClub | social_club_id |  |
| POST | `/join_social_club_lounge` | joinSocialClubLounge | social_club_id, source |  |
| POST | `/join_social_club_recurring_room` | joinSocialClubRecurringRoom | social_club_id |  |
| POST | `/join_social_club_waitlist` | joinSocialClubWaitlist | social_club_id, source, reason |  |
| POST | `/leave_social_club` | leaveSocialClub | social_club_id, is_for_social_club_open |  |
| POST | `/leave_social_club_waitlist` | leaveSocialClubWaitlist | social_club_id |  |
| POST | `/pin_social_club` | pinSocialClub | social_club_id, is_pinned |  |
| POST | `/rejoin_social_club` | rejoinSocialClub | social_club_id, source |  |
| POST | `/remove_social_club_location` | removeSocialClubLocation | social_club_id, source |  |
| POST | `/remove_social_club_member` | removeSocialClubMember | social_club_id, user_id |  |
| POST | `/remove_social_club_pinned_chat` | removeSocialClubPinnedChat | social_club_id, pinned_message_id |  |
| POST | `/remove_social_club_recurring_room` | removeSocialClubRecurringRoom | social_club_id |  |
| POST | `/remove_social_club_topic` | removeSocialClubTopic | source, social_club_id, topic_id |  |
| POST | `/rsvp_social_club_event` | rsvpSocialClubEvent | social_club_id, event_id, rsvp_status |  |
| POST | `/search_social_club_members` | searchSocialClubMembers | query, social_club_id, is_for_social_club_open |  |
| POST | `/search_users_to_invite_to_social_club` | searchUsersToInviteToSocialClub | query, social_club_id |  |
| POST | `/send_social_club_message` | sendSocialClubMessage | social_club_id, message |  |
| POST | `/send_social_club_message_emoji_reaction` | sendSocialClubMessageEmojiReaction | message_id, emoji_id, add_reaction, social_club_id |  |
| POST | `/send_social_club_message_with_photo` | sendSocialClubMessageWithPhoto | message, social_club_id, image (file) |  |
| POST | `/send_social_club_threaded_message` | sendSocialClubThreadedMessage | social_club_id, message, message_id_str |  |
| POST | `/set_social_club_membership_state` | setSocialClubMembershipState | user_id, social_club_id, is_admin, is_leader |  |
| POST | `/set_social_club_num_member_invites` | setSocialClubNumMemberInvites | social_club_id, num_member_invites |  |
| POST | `/set_social_club_public_channel_settings` | setSocialClubPublicChannelSettings | social_club_id, enabled |  |
| POST | `/set_social_club_question` | setSocialClubQuestion | social_club_id, enabled, question_title |  |
| POST | `/set_social_club_recurring_room` | setSocialClubRecurringRoom | recurrence_type, day_of_week, timezone_identifier, time_of_day, social_club_id, time_start_epoch, occurrence_of_month |  |
| POST | `/update_last_read_social_club_message` | updateLastReadSocialClubMessage | social_club_id, message_id, message_thread_id_str |  |
| POST | `/update_social_club_description` | updateSocialClubDescription | social_club_id, description |  |
| POST | `/update_social_club_invite_settings` | updateSocialClubInviteSettings | is_automatic_invites_enabled, social_club_id |  |
| POST | `/update_social_club_is_membership_hidden` | updateSocialClubIsMembershipHidden | social_club_id, is_membership_hidden |  |
| POST | `/update_social_club_is_membership_open` | updateSocialClubIsMembershipOpen | social_club_id, is_membership_open |  |
| POST | `/update_social_club_name` | updateSocialClubName | name, social_club_id |  |
| POST | `/update_social_club_photo` | updateSocialClubPhoto | social_club_id, file (file) |  |
| POST | `/update_social_club_settings` | updateSocialClubSettings | social_club_id, create_rooms_permission, speaking_permission |  |
| POST | `/update_social_club_waitlist` | updateSocialClubWaitlist | waitlist_question_enabled, social_club_id, waitlist_enabled |  |
| POST | `/update_social_club_waitlist_question` | updateSocialClubWaitlistQuestion | social_club_id, waitlist_question |  |

## Clubs (30)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/accept_club_member_invite` | acceptClubMemberInvite | club_id, source_topic_id |  |
| POST | `/add_club_admin` | addClubAdmin | club_id, user_id |  |
| POST | `/add_club_leader` | addClubLeader | club_id, user_id |  |
| POST | `/add_club_member` | addClubMember | club_id, user_id, name, phone_number, message, reason |  |
| POST | `/add_club_topic` | addClubTopic | club_id, topic_id |  |
| POST | `/approve_club_nomination` | approveClubNomination | club_id, source_topic_id, user_id, invite_nomination_id |  |
| GET | `/can_create_club` | canCreateClub | none |  |
| POST | `/create_club` | createClub | name, description, is_community, is_membership_open, is_membership_private |  |
| POST | `/delete_club` | deleteClub | club_id, invite_code, source_topic_id, slug, query_id, query_result_position |  |
| POST | `/follow_club` | followClub | club_id, source_topic_id |  |
| POST | `/get_club` | getClub | club_id, source_topic_id |  |
| GET | `/get_club_members` | getClubMembers | club_id, return_followers, return_members, page_size, page |  |
| POST | `/get_club_nominations` | getClubNominations | club_id, source_topic_id |  |
| POST | `/get_clubs` | getClubs | is_startable_only |  |
| GET | `/get_clubs_for_topic` | getClubsForTopic | topic_id, page_size, page |  |
| POST | `/get_events_for_club` | getEventsForClub | club_id, page_size, page |  |
| POST | `/join_club` | joinClub | club_id, reason |  |
| POST | `/reject_club_nomination` | rejectClubNomination | club_id, source_topic_id, user_id, invite_nomination_id |  |
| POST | `/remove_club_admin` | removeClubAdmin | club_id, user_id |  |
| POST | `/remove_club_leader` | removeClubLeader | club_id, user_id |  |
| POST | `/remove_club_member` | removeClubMember | club_id, user_id |  |
| POST | `/remove_club_topic` | removeClubTopic | club_id, topic_id |  |
| GET | `/search_club_members` | searchClubMembers | club_id, query |  |
| POST | `/search_clubs` | searchClubs | cofollows_only, followers_only, following_only, query |  |
| GET | `/search_users_to_invite_to_club` | searchUsersToInviteToClub | club_id, query |  |
| POST | `/unfollow_club` | unfollowClub | club_id, source_topic_id |  |
| POST | `/update_club_description` | updateClubDescription | club_id, description |  |
| POST | `/update_club_photo` | updateClubPhoto | club_id, file (file) |  |
| POST | `/update_club_rules` | updateClubRules | club_id, rules |  |
| POST | `/update_club_topics` | updateClubTopics | club_id, topic_ids |  |

## Replays and clips (14)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/delete_replay` | deleteReplay | channel, channel_id |  |
| POST | `/disable_channel_clips` | disableChannelClips | channel |  |
| POST | `/disable_replay` | disableReplay | channel, channel_id |  |
| GET | `/download_replay_audio` | downloadReplayAudio | channel |  |
| POST | `/get_channel_replayers` | getChannelReplayers | channel |  |
| GET | `/get_replay_chunk` | getReplayChunk | channel, chunk_id |  |
| GET | `/get_replays` | getReplays | social_club_id, club_id, user_id, next_cursor |  |
| GET | `/get_saved_replays` | getSavedReplays | none |  |
| POST | `/hide_replay` | hideReplay | club_id, user_id, channel |  |
| POST | `/hide_self_from_replay_audience` | hideSelfFromReplayAudience | channel |  |
| POST | `/join_replay_channel` | joinReplayChannel | channel, channel_id |  |
| POST | `/replay_active_ping` | replayActivePing | channel, current_playback_offset |  |
| POST | `/save_replay` | saveReplay | channel |  |
| POST | `/unsave_replay` | unsaveReplay | channel |  |

## Rooms (38)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/active_ping` | activePing | channel, channel_id | yes |
| POST | `/add_channel_link` | addChannelLink | link, channel |  |
| POST | `/audience_reply` | audienceReply | channel, raise_hands, unraise_hands | yes |
| POST | `/become_speaker` | becomeSpeaker | channel_id, client_leave_reason, channel, source, logging_context | yes |
| POST | `/block_from_channel` | blockFromChannel | user_id, channel |  |
| POST | `/channel_advance_game` | channelAdvanceGame | channel, channel_id, client_leave_reason, source, logging_context |  |
| POST | `/check_channel_link` | checkChannelLink | link |  |
| POST | `/create_channel` | createChannel | topic, privacy_level, is_replay_enabled, is_chat_enabled, source, link, social_club_id, social_club_event_id | yes |
| POST | `/delete_channel_message` | deleteChannelMessage | channel, message_id |  |
| POST | `/disable_channel_messages` | disableChannelMessages | channel_id, client_leave_reason, channel, source, logging_context |  |
| POST | `/enable_channel_messages` | enableChannelMessages | channel_id, client_leave_reason, channel, source, logging_context |  |
| POST | `/end_channel` | endChannel | channel, channel_id |  |
| POST | `/get_channel` | getChannel | channel, channel_id | yes |
| GET | `/get_channel_messages` | getChannelMessages | channel, is_chronological_order, next_cursor | yes |
| GET | `/get_channel_shares` | getChannelShares | channel, next_cursor |  |
| POST | `/get_channels` | getChannels | none |  |
| POST | `/get_create_channel_targets` | getCreateChannelTargets | none | yes |
| GET | `/get_create_game_channel_targets` | getCreateGameChannelTargets | none |  |
| GET | `/get_recent_channels_speakers` | getRecentChannelsSpeakers | page_size, page |  |
| POST | `/get_suggested_speakers` | getSuggestedSpeakers | channel |  |
| POST | `/get_suggested_speakers_for_new_channel` | getSuggestedSpeakersForNewChannel | source, is_private |  |
| POST | `/hide_channel` | hideChannel | channel, hide |  |
| POST | `/invite_speaker` | inviteSpeaker | user_id, channel |  |
| POST | `/invite_to_existing_channel` | inviteToExistingChannel | channel, user_id |  |
| POST | `/join_channel` | joinChannel | channel, logging_context | yes |
| POST | `/leave_channel` | leaveChannel | channel, channel_id | yes |
| POST | `/make_channel_private` | makeChannelPrivate | channel, channel_id |  |
| POST | `/make_channel_public` | makeChannelPublic | channel, channel_id |  |
| POST | `/make_channel_social` | makeChannelSocial | channel, channel_id |  |
| POST | `/make_moderator` | makeModerator | user_id, channel |  |
| POST | `/mute_speaker` | muteSpeaker | channel, user_id |  |
| POST | `/reject_speaker_invite` | rejectSpeakerInvite | channel, user_id |  |
| POST | `/remove_channel_link` | removeChannelLink | link_id, channel |  |
| POST | `/send_channel_message` | sendChannelMessage | channel, message |  |
| POST | `/set_channel_title` | setChannelTitle | title, channel |  |
| POST | `/share_channel` | shareChannel | message, channel |  |
| POST | `/uninvite_speaker` | uninviteSpeaker | user_id, channel | yes |
| POST | `/update_channel_topics` | updateChannelTopics | channel, topic_ids |  |

## Events (7)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/create_event` | createEvent | club_id, name, description, event_hashid, event_id, is_member_only, time_start_epoch, user_ids, is_replay_enabled |  |
| POST | `/delete_event` | deleteEvent | club_id, description, event_hashid, event_id, is_member_only, time_start_epoch, user_ids |  |
| POST | `/edit_event` | editEvent | club_id, name, description, event_hashid, event_id, is_member_only, time_start_epoch, user_ids, is_replay_enabled |  |
| POST | `/get_event` | getEvent | club_id, description, event_hashid, event_id, is_member_only, time_start_epoch, user_ids |  |
| GET | `/get_events` | getEvents | page_size, page, is_filtered |  |
| GET | `/get_events_for_user` | getEventsForUser | user_id, page_size, page |  |
| POST | `/rsvp_event` | RSVPEvent | event_id, is_attending |  |

## Waves (8)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/accept_wave` | acceptWave | from_user_profile_id, wave_id, source |  |
| POST | `/cancel_wave` | cancelWave | to_user_profile_id, source |  |
| POST | `/cancel_waves` | cancelWaves | none |  |
| GET | `/get_initiated_waves` | getInitiatedWaves | none | yes |
| GET | `/get_received_waves` | getReceivedWaves | none | yes |
| POST | `/send_wave` | sendWave | to_user_profile_id, source, social_club_message_id, social_club_id |  |
| POST | `/suspend_waves` | suspendWaves | none |  |
| POST | `/unsuspend_waves` | unsuspendWaves | none |  |

## Chats (30)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/accept_dm_conversation_request` | acceptDMConversationRequest | conversation_id |  |
| POST | `/add_chat_member` | addChatMember | chat_id, member_user_profile_id |  |
| POST | `/add_conversation_segment` | addConversationSegment | segment_batch_id, conversation_id, client_segment_id, duration, audio_file (file), image_file (file) |  |
| POST | `/add_conversation_segment_attachment` | addConversationSegmentAttachment | segment_id, conversation_id, attached_url |  |
| POST | `/archive_chat` | archiveChat | chat_id |  |
| POST | `/create_chat` | createChat | source, participant_ids |  |
| POST | `/create_conversation` | createConversation | source, social_club_id, privacy_level, user_ids, is_private |  |
| POST | `/delete_conversation` | deleteConversation | conversation_id |  |
| POST | `/delete_conversation_segment` | deleteConversationSegment | segment_id, conversation_id |  |
| POST | `/delete_share` | deleteShare | share_id |  |
| POST | `/disable_message_requests` | disableMessageRequests | none |  |
| POST | `/enable_message_requests` | enableMessageRequests | none |  |
| POST | `/get_chat_bar` | getChatBar | none |  |
| GET | `/get_chat_messages` | getChatMessages | chat_id, end_message_id |  |
| GET | `/get_chats` | getChats | location, next_cursor |  |
| POST | `/get_conversation` | getConversation | conversation_id |  |
| POST | `/get_conversations` | getConversations | social_club_id, is_private_only | yes |
| POST | `/get_dm_conversation_requests` | getDMConversationRequests | none |  |
| POST | `/hide_dm_conversation_request` | hideDMConversationRequest | conversation_id |  |
| POST | `/invite_to_conversation` | inviteToConversation | user_id, conversation_id |  |
| POST | `/mark_conversation_segment_listened` | markConversationSegmentListened | segment_id, conversation_id |  |
| POST | `/mark_dm_conversation_request_as_seen` | markDMConversationRequestAsSeen | conversation_id |  |
| POST | `/remove_chat_member` | removeChatMember | chat_id, member_user_profile_id |  |
| POST | `/remove_conversation_segment_attachment` | removeConversationSegmentAttachment | segment_id, conversation_id |  |
| GET | `/search_chat_recipients` | searchChatRecipients | query |  |
| POST | `/send_chat_message` | sendChatMessage | chat_id, message_body |  |
| POST | `/send_conversation_emoji_reaction` | sendConversationEmojiReaction | segment_id, conversation_id, emoji |  |
| POST | `/update_conversation_request_mode` | updateConversationRequestMode | conversation_request_mode |  |
| POST | `/update_conversation_title` | updateConversationTitle | conversation_id, title |  |
| POST | `/update_last_read_message` | updateLastReadMessage | chat_id, last_read_message_id |  |

## Notifications (7)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| GET | `/expand_activities` | expandActivities | expanded_activity_id |  |
| GET | `/get_actionable_notifications` | getActionableNotifications | none |  |
| GET | `/get_activities` | getActivities | next_cursor | yes |
| GET | `/get_notifications` | getNotifications | none |  |
| POST | `/get_user_badges` | getUserBadges | none | yes |
| POST | `/ignore_actionable_notification` | ignoreActionableNotification | actionable_notification_id |  |
| POST | `/update_notifications` | updateNotifications | apn_token, enable_trending, frequency, is_sandbox, pause_till, system_enabled |  |

## Topics (12)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/add_user_topic` | addUserTopic | club_id, topic_id, is_public, logging_context |  |
| GET | `/get_all_topics` | getAllTopics | none |  |
| GET | `/get_all_topics_annotated` | getAllTopicsAnnotated | none |  |
| GET | `/get_all_topics_by_category` | getAllTopicsByCategory | social_club_id, source, page_size |  |
| POST | `/get_entities_for_topic` | getEntitiesForTopic | topic_id, limit_to_object_types |  |
| GET | `/get_language_preferences` | getLanguagePreferences | none |  |
| POST | `/get_topic` | getTopic | logging_context, club_id, is_public, topic_id |  |
| GET | `/get_users_for_topic` | getUsersForTopic | topic_id, page_size, page |  |
| POST | `/remove_user_topic` | removeUserTopic | club_id, topic_id, is_public, logging_context |  |
| POST | `/search_topics` | searchTopics | limit_to_object_types, cofollows_only, following_only, followers_only, query |  |
| POST | `/update_language_preferences` | updateLanguagePreferences | language_preferences |  |
| POST | `/update_user_topic` | updateUserTopic | notification_type, topic_id, is_public |  |

## Search and discovery (7)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/get_feed_v3` | getFeed | next_cursor | yes |
| POST | `/get_group_suggested_invites` | getGroupSuggestedInvites | query |  |
| POST | `/get_profile_feed` | getProfileFeed | user_id |  |
| GET | `/get_suggested_follows_all` | getSuggestedFollows | in_onboarding, page_size, page |  |
| POST | `/get_suggested_invites` | getSuggestedInvites | club_id, upload_contacts, contacts |  |
| POST | `/search` | search | limit_to_object_types, query |  |
| POST | `/search_users` | searchUsers | cofollows_only, followers_only, following_only, query |  |

## Users (26)

Reading another user's network has traps — see [docs/social-graph.md](docs/social-graph.md).
In short: `get_cofollows` returns a user's own cofollows ("Friends"); `get_followers`
ignores `user_id` and returns the caller's own; `get_following` is 404; full
followers/following come only from `get_user_social_graph`, behind a server-side
feature flag. The two rows without a client function (`get_cofollows`,
`get_user_social_graph`) come from the Clubhouse app 26.12.03, not Clubdeck.

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/accept_follow` | acceptFollow | username, logging_context, source, user_id, social_club_id |  |
| POST | `/block` | block | user_id |  |
| POST | `/change_handraise_settings` | changeHandraiseSettings | channel, is_enabled, handraise_permission |  |
| POST | `/follow` | followUser | source, source_topic_id, user_id, user_ids, logging_context |  |
| POST | `/get_blocked_users` | getBlockedUsers | next_cursor |  |
| GET | `/get_cofollows` | — | user_id, page_size, page |  |
| GET | `/get_followers` | getFollowers | user_id, page_size, page |  |
| POST | `/get_followers_to_follow` | getFollowersToFollow | none |  |
| GET | `/get_following` | getFollowing | user_id, page_size, page |  |
| GET | `/get_mutual_follows` | getMutualFollows | user_id, page_size, page |  |
| POST | `/get_user_social_graph` | — | user_profile_id, request_type, page_size, page |  |
| POST | `/get_profile` | getUser | user_id |  |
| GET | `/get_settings` | getSettings | none |  |
| POST | `/get_users_and_contacts_to_invite` | getUsersAndContactsToInvite | contacts, conversation_id |  |
| POST | `/ignore_follow` | ignoreFollow | user_id, logging_context |  |
| POST | `/invite_to_app` | inviteToApp | name, phone_number |  |
| POST | `/me` | getProfile | return_blocked_ids, timezone_identifier, return_following_ids, return_requested_following_ids | yes |
| POST | `/reject_follow` | rejectFollow | username, logging_context, source, user_id, social_club_id |  |
| POST | `/report_incident` | reportIncident | user_id, channel, incident_type, incident_description, email |  |
| POST | `/unblock` | unblock | user_id |  |
| POST | `/unfollow` | unfollowUser | user_id |  |
| POST | `/update_bio` | updateBio | bio |  |
| POST | `/update_is_follow_allowed` | updateIsFollowAllowed | club_id, is_follow_allowed |  |
| POST | `/update_name` | updateName | name |  |
| POST | `/update_photo` | updateAvatar | file (file) |  |
| POST | `/update_username` | updateUsername | twitter_secret, twitter_token, username |  |

## Other (12)

| Method | Path | Client function | Parameters | Live |
|---|---|---|---|---|
| POST | `/autocomplete_location` | autocompleteLocation | query |  |
| POST | `/create_permalink` | createPermalink | none |  |
| POST | `/emoji_reaction` | emojiReaction | channel, user_id, emoji |  |
| GET | `/get_handraise_queue` | getHandraiseQueue | channel |  |
| GET | `/get_hyperview` | getHyperview | params, pixel_ratio, visual_style, view_name |  |
| POST | `/gif_reaction` | gifReaction | giphy_id, channel, user_id, action | yes |
| POST | `/perform_hyperview_action` | performHyperviewAction | visual_style, pixel_ratio, params, action_name |  |
| POST | `/update_is_ask_to_join_allowed` | updateIsAskToJoinAllowed | club_id, is_ask_to_join_allowed |  |
| POST | `/update_is_community` | updateIsCommunity | club_id, is_community |  |
| POST | `/update_is_membership_open` | updateIsMembershipOpen | club_id, is_membership_open |  |
| POST | `/update_is_membership_private` | updateIsMembershipPrivate | club_id, is_membership_private |  |
| POST | `/update_nsfw_status` | updateNsfwStatus | hide_nsfw |  |

## Other services the app calls

| Host | What | Called from |
|---|---|---|
| `clubhouse.pubnubapi.com` | PubNub real-time channels: `/v2/subscribe/{sub_key}/{channels}/0` and `/v2/presence/sub-key/{sub_key}/channel/{channels}/heartbeat` | window, via Node |
| `www.clubdeck.app` | Update checks: `/release/latest-mac.yml`, `/release/version.json`, `/release/notice.json` | main process |
| `api2.amplitude.com` | Analytics: `POST /2/httpapi` | main process |
| `d14u0p1qkech25.cloudfront.net` | Avatar and club images | window |
| `open.spotify.com`, `mosaic.scdn.co` | Playlist page and cover art | window |
