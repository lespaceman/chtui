# Social graph (followers, following, cofollows)

How to read another user's network. The short version:

- **`get_cofollows`** — works per user. Returns that user's **cofollows** (mutual
  follows — the app's "Friends" tab). Use this to export someone's friends.
- **`get_user_social_graph`** — the only source for the full **followers** and
  **following** lists, but gated behind a server-side feature flag most accounts
  do not have.
- **`get_followers`** — do not trust it for another user: it ignores `user_id`
  and returns the **caller's own** followers.
- **`get_following`** — removed; returns HTTP 404.
- **`get_mutual_follows` / `get_mutual_cofollows`** — viewer-relative
  (you ∩ target), not the target's own list.

Sources: the Clubhouse Android app 26.12.03 (build 1039546, package
`com.clubhouse.app`) and live calls on 2026-12-11. The old Clubdeck 2.6.5 client
predates `get_cofollows` and `get_user_social_graph`, so neither is in
`ENDPOINTS.md`'s inventory.

---

## get_cofollows — a user's Friends list

`GET https://www.clubhouseapi.com/api/get_cofollows?user_id=<id>&page_size=100&page=1`

Returns the named user's own cofollows, not the caller's. Confirmed by reading
one target from two different accounts and getting the same count (Harshan =
388 from either). This is the endpoint behind the profile "Friends" tab.

### Permission

For a **protected** profile, Clubhouse serves the list only to an approved
follower; other callers get HTTP 400 `"Sorry, you don't have permission to view
that."` A public profile is readable by anyone.

**The permission check is flaky.** Even when the caller is allowed, roughly four
in five calls still return that same 400; the rest succeed. Retry each page
until it returns — a loop of ~40 tries with a short sleep clears every page in
practice. (A public profile does not show this and succeeds first time.)

### Response

| Field | Meaning |
|---|---|
| `users[]` | the cofollows on this page |
| `users[].user_id` | numeric id |
| `users[].name`, `.username`, `.bio`, `.photo_url`, `.twitter` | profile fields |
| `users[].follows_me` | whether this person follows the **caller** |
| `count` | total cofollows |
| `next` | next page number, or `null` at the end |

`chtui cofollows USER_ID --account NAME` wraps this, with the retry loop, and
writes CSV.

---

## get_user_social_graph — full followers / following

`POST https://www.clubhouseapi.com/api/get_user_social_graph`

```json
{ "user_profile_id": <id>, "request_type": "followers", "page_size": 100, "page": 1 }
```

- `request_type` is lowercase `"followers"` or `"following"`. `"friends"` is
  rejected (`"... is not a valid choice."`) — the app's three profile tabs are
  FOLLOWERS, FRIENDS, FOLLOWING, but FRIENDS is served by `get_cofollows`, not
  this endpoint.
- GET returns 405; it is POST only.
- Response is a list of social-graph users (`SocialGraphUser`: id plus name,
  username, photo, bio, and a boolean).

### The feature-flag wall

For an account that is not in the rollout, every call returns
`"This feature isn't available for your account."` This is **server-side and
account-scoped**, not something a client can set:

- It fails even reading your **own** graph.
- `"following"` fails exactly like `"followers"`.
- It persists with current app headers (`CH-AppVersion 26.12.03`) and with a
  freshly minted token, so it is not an app-version, token, or parameter issue.
- The flag is not present in `me.feature_flags`.
- Clubhouse's API does not sign requests, so it is not a missing signature
  (the `X-Signature` / `X-Post-Params-Hash` headers in the APK belong to the
  bundled RevenueCat and Sentry SDKs, not to Clubhouse).

For a protected target the permission check (`"you don't have permission to view
that."`) applies on top of the feature flag.

---

## get_followers — caller's own only

`GET https://www.clubhouseapi.com/api/get_followers?user_id=<id>&page_size=100&page=1`

Despite the `user_id` parameter, this returns the **caller's own** followers for
any id — the same list and `count` whatever you pass, by GET or POST. It is
useless for reading another user and is kept here only as a warning.

## get_following — removed

Returns HTTP 404 `"Not found"` for every user, including public profiles and the
caller's own. The old client code referenced it, but it is gone from the service.
