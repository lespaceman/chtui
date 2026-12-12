package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Values the Clubdeck 2.6.5 client sends; see clubdeck-api/docs/create-channel.md.
const (
	defaultAPI      = "https://www.clubhouseapi.com/api"
	defaultAgoraKey = "938de3e8055e42b281bb8c6f69c21f78" // Clubhouse's Agora app id, as shipped in the client
	appVersion      = "24.01.02"
	appBuild        = "3375"
	userAgent       = "clubhouse/3375 (iPhone; iOS 17.1.2; Scale/3.00)"
	authUserAgent   = "clubhouse/android" // what Clubdeck sends on the two phone-auth calls
)

// Session is a saved login.
type Session struct {
	UserID    int64  `json:"user_id"`
	Name      string `json:"name"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
	Username  string `json:"username"`
	Token     string `json:"token"`
	DeviceID  string `json:"device_id"`
	AgoraKey  string `json:"agora_key"`
}

// sessionFile, when set (--session, --account, login, or the account chosen
// with "chtui accounts use"), replaces the default place the login is kept.
var sessionFile string

func sessionPath() string {
	if sessionFile != "" {
		return sessionFile
	}
	return accountPath(defaultAccount)
}

func loadSession() *Session { return loadSessionFrom(sessionPath()) }

func loadSessionFrom(path string) *Session {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var s Session
	if json.Unmarshal(raw, &s) != nil || s.Token == "" || s.UserID == 0 {
		return nil
	}
	return &s
}

func (s *Session) save() error {
	raw, _ := json.MarshalIndent(s, "", "  ")
	return writePrivate(sessionPath(), raw)
}

func clubdeckProfilePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library/Application Support/Clubdeck/profile.json")
}

// loadClubdeckSession reads the login Clubdeck saved on this Mac, if any.
func loadClubdeckSession() *Session {
	raw, err := os.ReadFile(clubdeckProfilePath())
	if err != nil {
		return nil
	}
	var p struct {
		Token    string `json:"token"`
		UserID   int64  `json:"userId"`
		DeviceID string `json:"deviceId"`
		AgoraKey string `json:"agoraKey"`
		User     struct {
			Name      string `json:"name"`
			FirstName string `json:"first_name"`
			LastName  string `json:"last_name"`
			Username  string `json:"username"`
		} `json:"user"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Token == "" || p.UserID == 0 {
		return nil
	}
	return &Session{UserID: p.UserID, Name: p.User.Name, FirstName: p.User.FirstName, LastName: p.User.LastName, Username: p.User.Username, Token: p.Token, DeviceID: p.DeviceID, AgoraKey: p.AgoraKey}
}

func newDeviceID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return strings.ToUpper(fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]))
}

type Client struct {
	base     string
	http     *http.Client
	sess     *Session        // nil until signed in
	deviceID string          // used for the phone-auth calls, then kept in the session
	trace    func(callTrace) // if set, told about every call; used by the diagnostic mode
}

// callTrace is how one API call went, without its contents.
type callTrace struct {
	Path       string
	Sent, Done time.Time
	HTTP       int    // 0 if no response arrived
	Date, Age  string // response headers, which can show a cached or delayed answer
	Err        error
}

func newClient(base string) *Client {
	return &Client{base: strings.TrimRight(base, "/"), http: &http.Client{Timeout: 20 * time.Second}, deviceID: newDeviceID()}
}

// post calls a Clubhouse endpoint with a JSON body.
func (c *Client) post(path string, body, out any) error {
	return c.postContext(context.Background(), path, body, out)
}

func (c *Client) postContext(ctx context.Context, path string, body, out any) error {
	if c.trace == nil {
		_, _, err := c.doContext(ctx, path, body, out)
		return err
	}
	t := callTrace{Path: path, Sent: time.Now()}
	var h http.Header
	t.HTTP, h, t.Err = c.doContext(ctx, path, body, out)
	t.Done, t.Date, t.Age = time.Now(), h.Get("Date"), h.Get("Age")
	c.trace(t)
	return t.Err
}

func (c *Client) doContext(ctx context.Context, path string, body, out any) (int, http.Header, error) {
	return c.requestContext(ctx, "POST", path, body, out)
}

func (c *Client) requestContext(ctx context.Context, method, path string, body, out any) (int, http.Header, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	var payload io.Reader
	if method != "GET" {
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/"+path, payload)
	if err != nil {
		return 0, nil, err
	}
	h := req.Header
	h.Set("CH-Languages", "en-US")
	h.Set("CH-Locale", "en_US")
	h.Set("CH-AppVersion", appVersion)
	h.Set("CH-AppBuild", appBuild)
	h.Set("Accept", "application/json")
	h.Set("Accept-Language", "en-US;q=1")
	h.Set("Content-Type", "application/json; charset=utf-8")
	if c.sess != nil {
		h.Set("User-Agent", userAgent)
		h.Set("CH-DeviceId", c.sess.DeviceID)
		h.Set("CH-UserID", fmt.Sprint(c.sess.UserID))
		h.Set("Authorization", "Token "+c.sess.Token)
	} else {
		h.Set("User-Agent", authUserAgent)
		h.Set("CH-DeviceId", c.deviceID)
		h.Set("CH-UserID", "(null)")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s: %w", path, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return res.StatusCode, res.Header, fmt.Errorf("%s: %w", path, err)
	}
	var status struct {
		Success      *bool  `json:"success"`
		ErrorMessage string `json:"error_message"`
		Detail       string `json:"detail"`
	}
	bad := json.Unmarshal(data, &status) != nil
	if bad || res.StatusCode >= 300 || (status.Success != nil && !*status.Success) {
		msg := status.ErrorMessage
		if msg == "" {
			msg = status.Detail
		}
		if msg == "" {
			msg = strings.TrimSpace(string(data[:min(len(data), 200)]))
		}
		return res.StatusCode, res.Header, fmt.Errorf("%s failed (HTTP %d): %s", path, res.StatusCode, msg)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return res.StatusCode, res.Header, fmt.Errorf("%s: unexpected response: %w", path, err)
		}
	}
	return res.StatusCode, res.Header, nil
}

// ---------- sign in ----------

func (c *Client) StartPhoneAuth(phone string) error {
	return c.post("start_phone_number_auth", map[string]any{"phone_number": phone}, nil)
}

func (c *Client) CompletePhoneAuth(phone, code string) (*Session, error) {
	var r struct {
		AuthToken   string `json:"auth_token"`
		IsWaitlist  bool   `json:"is_waitlisted"`
		UserProfile struct {
			UserID    int64  `json:"user_id"`
			Name      string `json:"name"`
			FirstName string `json:"first_name"`
			LastName  string `json:"last_name"`
			Username  string `json:"username"`
		} `json:"user_profile"`
	}
	if err := c.post("complete_phone_number_auth", map[string]any{"verification_code": code, "phone_number": phone}, &r); err != nil {
		return nil, err
	}
	if r.AuthToken == "" || r.UserProfile.UserID == 0 {
		return nil, errors.New("the code was accepted but Clubhouse returned no login token for this account")
	}
	return &Session{UserID: r.UserProfile.UserID, Name: r.UserProfile.Name, FirstName: r.UserProfile.FirstName, LastName: r.UserProfile.LastName, Username: r.UserProfile.Username,
		Token: r.AuthToken, DeviceID: c.deviceID, AgoraKey: defaultAgoraKey}, nil
}

// Me checks the login and refreshes the name on the session.
func (c *Client) Me() error {
	var r struct {
		UserProfile struct {
			Name      string `json:"name"`
			FirstName string `json:"first_name"`
			LastName  string `json:"last_name"`
			Username  string `json:"username"`
		} `json:"user_profile"`
	}
	err := c.post("me", map[string]any{"return_blocked_ids": false, "timezone_identifier": timezone(),
		"return_following_ids": false, "return_requested_following_ids": false}, &r)
	if err == nil {
		if r.UserProfile.Name != "" {
			if c.sess.Name != r.UserProfile.Name {
				c.sess.FirstName, c.sess.LastName = "", ""
			}
			c.sess.Name = r.UserProfile.Name
		}
		if r.UserProfile.FirstName != "" {
			c.sess.FirstName = r.UserProfile.FirstName
		}
		if r.UserProfile.LastName != "" {
			c.sess.LastName = r.UserProfile.LastName
		}
		if r.UserProfile.Username != "" {
			c.sess.Username = r.UserProfile.Username
		}
	}
	return err
}

func timezone() string {
	if name := time.Local.String(); name != "Local" {
		return name
	}
	if link, err := os.Readlink("/etc/localtime"); err == nil {
		if _, tz, ok := strings.Cut(link, "zoneinfo/"); ok {
			return tz
		}
	}
	return "UTC"
}

// ---------- rooms ----------

type RoomUser struct {
	UserID             int64  `json:"user_id"`
	Name               string `json:"name"`
	FirstName          string `json:"first_name"`
	LastName           string `json:"last_name"`
	Username           string `json:"username"`
	PhotoURL           string `json:"photo_url"`
	IsSpeaker          bool   `json:"is_speaker"`
	IsModerator        bool   `json:"is_moderator"`
	IsInvitedAsSpeaker bool   `json:"is_invited_as_speaker"`

	Raw json.RawMessage `json:"-"` // everything Clubhouse sent about this person
}

// The types below keep the JSON they were decoded from, for the details view.

func (u *RoomUser) UnmarshalJSON(b []byte) error {
	type plain RoomUser
	if err := json.Unmarshal(b, (*plain)(u)); err != nil {
		return err
	}
	u.Raw = append(json.RawMessage(nil), b...)
	return nil
}

func (r *Room) UnmarshalJSON(b []byte) error {
	type plain Room
	if err := json.Unmarshal(b, (*plain)(r)); err != nil {
		return err
	}
	r.Raw = append(json.RawMessage(nil), b...)
	return nil
}

func (f *Friend) UnmarshalJSON(b []byte) error {
	type plain Friend
	if err := json.Unmarshal(b, (*plain)(f)); err != nil {
		return err
	}
	f.Raw = append(json.RawMessage(nil), b...)
	return nil
}

type Room struct {
	CreatorID       int64      `json:"creator_user_profile_id"`
	Channel         string     `json:"channel"`
	Topic           string     `json:"topic"`
	URL             string     `json:"url"`
	Token           string     `json:"token"`
	NumSpeakers     int        `json:"num_speakers"`
	NumAll          int        `json:"num_all"`
	Users           []RoomUser `json:"users"`
	PrivacySettings struct {
		DisplayText string `json:"display_text"`
	} `json:"privacy_settings"`
	SocialClub *struct {
		Name string `json:"name"`
	} `json:"social_club"`

	Created bool            `json:"-"` // this program started the room
	Raw     json.RawMessage `json:"-"` // everything Clubhouse sent about the room
}

func (r Room) Title() string {
	if r.Topic != "" {
		return r.Topic
	}
	if r.SocialClub != nil && r.SocialClub.Name != "" {
		return r.SocialClub.Name
	}
	return "(untitled room)"
}

// Friend is someone on the caller's friends bar, with what they are doing now.
type Friend struct {
	UserID   int64  `json:"user_id"`
	Name     string `json:"name"`
	Username string `json:"username"`
	PhotoURL string `json:"photo_url"`
	Online   bool   `json:"online_now"`
	Text     string `json:"text"` // how long ago they were active, e.g. "16m"
	Channel  *struct {
		Channel string `json:"channel"`
		Title   string `json:"title"`
	} `json:"channel"` // the room they are in, if any

	Raw json.RawMessage `json:"-"`

	// LoggingContext comes with a friend request and is sent back when answering it.
	LoggingContext json.RawMessage `json:"-"`
}

func (f Friend) Room() string {
	if f.Channel == nil {
		return ""
	}
	return f.Channel.Channel
}

// Friends returns the caller's friends: who is online and which room they are in.
func (c *Client) Friends() ([]Friend, error) {
	var r struct {
		Users []Friend `json:"users"`
	}
	err := c.post("get_chat_bar", map[string]any{}, &r)
	return r.Users, err
}

// SocialUser is one person in a follower or cofollow list.
type SocialUser struct {
	UserID    int64  `json:"user_id"`
	Name      string `json:"name"`
	Username  string `json:"username"`
	Bio       string `json:"bio"`
	PhotoURL  string `json:"photo_url"`
	Twitter   string `json:"twitter"`
	Instagram string `json:"instagram"`
}

// Cofollows returns one page of a user's cofollows — the people they follow
// who follow them back, which Clubhouse shows as the "Friends" tab. page is 1
// for the first page; the returned next is the page to ask for after this one,
// or 0 at the end.
//
// Unlike get_followers, this reads the named user's own list, not the caller's.
// For a protected profile Clubhouse serves it only to an approved follower, and
// that permission check is flaky: it rejects most calls with HTTP 400 even when
// the caller is allowed, so callers should retry a failed page (see
// cofollowsMain). get_following has been removed (404), and the full follower
// and following lists now come only from get_user_social_graph, which is behind
// a server-side feature flag that ordinary accounts do not have.
func (c *Client) Cofollows(userID int64, page, pageSize int) (users []SocialUser, next int, err error) {
	var r struct {
		Users []SocialUser `json:"users"`
		Next  *int         `json:"next"`
	}
	path := fmt.Sprintf("get_cofollows?user_id=%d&page_size=%d&page=%d", userID, pageSize, page)
	if _, _, err = c.requestContext(context.Background(), "GET", path, nil, &r); err != nil {
		return nil, 0, err
	}
	if r.Next != nil {
		next = *r.Next
	}
	return r.Users, next, nil
}

// FriendRequests returns the people waiting for the caller to accept them as a
// friend. It is the list Clubdeck shows under "friend requests". Each entry
// wraps the person in "user_profile"; the subtitle, when there is one, names
// friends in common ("Libin's friend", "Libin + Lidhin") and becomes Text.
func (c *Client) FriendRequests() ([]Friend, error) {
	var r struct {
		Users []struct {
			Profile        *Friend         `json:"user_profile"`
			Subtitle       json.RawMessage `json:"subtitle"`
			LoggingContext json.RawMessage `json:"logging_context"`
		} `json:"users"`
	}
	if err := c.post("get_followers_to_follow", map[string]any{}, &r); err != nil {
		return nil, err
	}
	var out []Friend
	for _, u := range r.Users {
		if u.Profile == nil || u.Profile.UserID == 0 {
			continue
		}
		f := *u.Profile
		f.Text = subtitleText(u.Subtitle)
		if len(u.LoggingContext) > 0 && string(u.LoggingContext) != "null" {
			f.LoggingContext = u.LoggingContext
		}
		out = append(out, f)
	}
	return out, nil
}

// subtitleText reads a subtitle sent either as an object with a title or as plain text.
func subtitleText(raw json.RawMessage) string {
	var obj struct {
		Title string `json:"title"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Title != "" {
		return obj.Title
	}
	var text string
	json.Unmarshal(raw, &text)
	return text
}

// AnswerFriendRequest accepts or declines a friend request. A request is
// someone who follows the caller without being followed back, and Clubhouse
// friends are mutual follows, so accepting follows them back (/follow, as the
// app's "follow back" does) and declining ignores the follow (/ignore_follow).
// /accept_follow is for requests to follow a private profile and refuses these.
func (c *Client) AnswerFriendRequest(f Friend, accept bool) error {
	var lc any
	if len(f.LoggingContext) > 0 {
		lc = f.LoggingContext
	}
	if accept {
		body := map[string]any{"source": 9, "source_topic_id": nil, "user_id": f.UserID, "user_ids": nil}
		if lc != nil {
			body["logging_context"] = lc
		}
		return c.post("follow", body, nil)
	}
	return c.post("ignore_follow", map[string]any{"user_id": f.UserID, "logging_context": lc}, nil)
}

// Feed returns the live rooms on the home feed. Each carries the room's totals
// and a handful of featured people; the full list is only given to members.
//
// The feed comes in pages. Pass "" for the first page, then the returned cursor
// for the next one; an empty cursor back means there are no more rooms.
func (c *Client) Feed(cursor string) (rooms []Room, next string, err error) {
	var r struct {
		Items []struct {
			Channel *Room `json:"channel"`
		} `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	if err := c.post("get_feed_v3", map[string]any{"next_cursor": cursor}, &r); err != nil {
		return nil, "", err
	}
	for _, it := range r.Items {
		if it.Channel != nil && it.Channel.Channel != "" {
			rooms = append(rooms, *it.Channel)
		}
	}
	return rooms, r.NextCursor, nil
}

// Join enters a room. With wantStage, onStage reports whether we are already
// on stage there (say, rejoining a room we spoke in) and room.Token may publish.
// It never asks to speak: going on stage is always the user's own choice.
func (c *Client) Join(channel string, wantStage bool) (room *Room, onStage bool, err error) {
	room = &Room{}
	if err := c.post("join_channel", map[string]any{"channel": channel, "logging_context": nil}, room); err != nil {
		return nil, false, err
	}
	if !wantStage || room.Token == "" {
		return room, false, nil
	}
	for _, u := range room.Users {
		if u.UserID == c.sess.UserID && u.IsSpeaker {
			return room, true, nil
		}
	}
	return room, false, nil
}

// BecomeSpeaker moves the caller on stage and returns an Agora token that may publish.
// It fails unless the stage is open or the caller was invited.
func (c *Client) BecomeSpeaker(channel string) (string, error) {
	var r struct {
		Token string `json:"token"`
	}
	err := c.post("become_speaker", map[string]any{"channel_id": nil, "client_leave_reason": nil, "channel": channel, "source": nil, "logging_context": nil}, &r)
	if err == nil && r.Token == "" {
		err = errors.New("Clubhouse returned no audio token")
	}
	return r.Token, err
}

// MakeModerator gives someone on stage moderator rights. Only a moderator may do this.
func (c *Client) MakeModerator(channel string, userID int64) error {
	return c.post("make_moderator", map[string]any{"user_id": userID, "channel": channel}, nil)
}

// GifReaction shows a Giphy GIF on the caller's avatar in a room. It returns how
// long Clubhouse will show it, in seconds.
func (c *Client) GifReaction(channel, giphyID string) (int, error) {
	return c.gifReactionContext(context.Background(), channel, giphyID)
}

func (c *Client) gifReactionContext(ctx context.Context, channel, giphyID string) (int, error) {
	var out struct {
		Seconds int `json:"display_time_s"`
	}
	body := map[string]any{"giphy_id": giphyID, "channel": channel, "user_id": c.sess.UserID, "action": "gif_reaction"}
	if err := c.postContext(ctx, "gif_reaction", body, &out); err != nil {
		return 0, err
	}
	if out.Seconds <= 0 {
		out.Seconds = 30
	}
	return out.Seconds, nil
}

// Invite asks someone to come to a room the caller is in. They get a notification.
func (c *Client) Invite(channel string, userID int64) error {
	return c.post("invite_to_existing_channel", map[string]any{"channel": channel, "user_id": userID}, nil)
}

// InviteSpeaker invites someone in the audience up to the stage. Only a moderator may do this.
func (c *Client) InviteSpeaker(channel string, userID int64) error {
	return c.post("invite_speaker", map[string]any{"user_id": userID, "channel": channel}, nil)
}

// RaiseHand raises or lowers the caller's hand in a room.
func (c *Client) RaiseHand(channel string, up bool) error {
	return c.raiseHandContext(context.Background(), channel, up)
}

func (c *Client) raiseHandContext(ctx context.Context, channel string, up bool) error {
	return c.postContext(ctx, "audience_reply", map[string]any{"channel": channel, "raise_hands": up, "unraise_hands": !up}, nil)
}

// House is a club (Clubhouse calls them houses, or social clubs) a room can be started in.
type House struct {
	ID         int64  `json:"social_club_id"` // can use all 64 bits, so never pass it through a float
	Name       string `json:"name"`
	NumMembers int    `json:"num_members"`
}

// Houses lists the houses the caller may start a room in, as the app's
// start-a-room sheet does.
func (c *Client) Houses() ([]House, error) {
	var r struct {
		Targets []struct {
			Type  string `json:"target_type"`
			House *House `json:"social_club"`
		} `json:"targets"`
	}
	if err := c.post("get_create_channel_targets", map[string]any{}, &r); err != nil {
		return nil, err
	}
	var out []House
	for _, t := range r.Targets {
		if t.Type == "social_club" && t.House != nil && t.House.ID != 0 {
			out = append(out, *t.House)
		}
	}
	return out, nil
}

// Create starts a new room with the caller on stage. A house id of 0 starts
// it outside any house.
func (c *Client) Create(topic, privacy string, house int64) (*Room, error) {
	var room Room
	body := map[string]any{"topic": topic, "privacy_level": privacy, "is_replay_enabled": false, "is_chat_enabled": true, "source": 14}
	if house != 0 {
		body["social_club_id"] = house
	}
	err := c.post("create_channel", body, &room)
	if err != nil {
		return nil, err
	}
	if room.Token == "" {
		c.End(room.Channel)
		return nil, errors.New("Clubhouse returned no audio token for the new room")
	}
	room.Created = true
	if room.CreatorID == 0 {
		room.CreatorID = c.sess.UserID
	}
	return &room, nil
}

func (c *Client) Users(channel string) ([]RoomUser, error) {
	room, err := c.Channel(channel)
	return room.Users, err
}

// Channel fetches the room as Clubhouse describes it now, people included.
func (c *Client) Channel(channel string) (Room, error) {
	return c.channelContext(context.Background(), channel)
}

func (c *Client) channelContext(ctx context.Context, channel string) (Room, error) {
	var room Room
	err := c.postContext(ctx, "get_channel", map[string]any{"channel": channel, "channel_id": nil}, &room)
	return room, err
}

// Ping keeps the room membership alive. shouldLeave means the room is over for us.
func (c *Client) Ping(channel string) (shouldLeave bool, err error) {
	return c.pingContext(context.Background(), channel)
}

func (c *Client) pingContext(ctx context.Context, channel string) (bool, error) {
	var r struct {
		ShouldLeave bool `json:"should_leave"`
	}
	err := c.postContext(ctx, "active_ping", map[string]any{"channel": channel, "channel_id": nil}, &r)
	return r.ShouldLeave, err
}

func (c *Client) Leave(channel string) error {
	return c.post("leave_channel", map[string]any{"channel": channel, "channel_id": nil}, nil)
}

func (c *Client) End(channel string) error {
	return c.post("end_channel", map[string]any{"channel": channel, "channel_id": nil}, nil)
}
