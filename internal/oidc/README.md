# oidc

OIDC sign-in in Go. Discovery and the Entra issuer rule are here too, `internal/authapi` uses them for the Test button.

| Address | Handler | Limit |
|---|---|---|
| `/auth/oidc/login` (`?silent=1`, `?reauth=1`) | `login` | 10 a minute per address |
| `/auth/oidc/callback` | `callback` | 30 a minute per address, `limitedCallback`. Not in `policy.txt`. The state is not touched, so the sign-in can be finished afterwards |

`?next` is ignored: a sign-in always ends on `/`.

## Steps of the callback

| Step | Refused when |
|---|---|
| State | Missing, not the one of this browser. It is taken out of the session first |
| Discovery | Not reachable, redirect, another issuer |
| Code | The provider refuses it. One retry with the other way to send the client secret, not after `invalid_grant`, 429 or 5xx |
| id_token | See below |
| Nonce | Missing or not the one of this browser |
| New sign-in (`?reauth=1`) | The provider sends `auth_time` and it is older than the start or than 5 minutes, 60 s leeway. A start older than 10 minutes counts as a normal sign-in |
| Userinfo | Only asked when the id_token lacks the email or the groups. Ignored when it names another subject |
| Settings | Read again: changed since the callback began |
| Lists | Emails, then `email_verified`, then groups. Both empty: refused, unless any account is allowed |
| Session | `signin.Sessions.Start` with the epoch of the settings that were checked |

## Confirming with a new sign-in

Only a sign-in started with `?reauth=1` confirms sensitive actions (`internal/confirm`). The start puts its time into the session as `oidc_reauth_started`, which confirms nothing. Only the callback that finished it sets `oidc_reauth`. Both are taken out at every start and at every callback, refused or not. Such a sign-in ends at `/?signed_in_again=1`: the page there tells the page that asked (`static/js/core.js`, `_tmSignInWindow`) over a `BroadcastChannel`, and closes when that one waits. The page that asked holds its own requests back meanwhile, since every answer renews the session cookie, and then sends its request again.

| Provider | Someone with the open browser who takes `prompt=login` and `max_age=0` out of the address |
|---|---|
| Sends `auth_time` | Refused with a message, the session stays as it was |
| Sends none | Counts, with a log line each time. OpenID Connect asks for `auth_time` whenever `max_age` was sent, but a provider that never sends it cannot be told apart from a changed address |

## id_token

| Rule | |
|---|---|
| Algorithms | RS, PS, ES and HS 256 to 512, only those the provider lists. No list: all. A list without one Go knows: all but HS |
| HS | Only with the client secret, never with a published key. A client secret that is a public key is refused |
| Keys | RSA 1024 to 16384 bits, P-256, P-384, P-521. Private keys in the list are skipped |
| Key list | Kept 10 minutes, at most 8. A key id that is not in it: one refresh, at most every 30 seconds |
| Claims | `exp`, `iat`, `iss`, `aud` required, `nbf`, `azp` with several audiences, 60 s leeway |
| Header | `crit` and `b64` refused |
| Size | 256 KiB, 500 levels |

## Requests to the provider

| Rule | |
|---|---|
| Addresses | `reach.CheckTarget` before, the dial check of `internal/reach` while connecting. Private addresses are allowed |
| Redirects | Never, except for the key list: 5, not from https to http |
| https provider that names an http address | Refused at sign-in and by the Test button, which names the addresses. Allowed with `oidc_allow_http`, with a warning in the log. A provider set up with `http://` works |
| Limits | 1 MiB for an answer, 10 s (token request 16 s) in total |
| Text of the provider | One line, 300 characters, secret, code and verifier hidden |

## Callback address

`OIDC_REDIRECT_URI`, else scheme and host of the request (`X-Forwarded-*` from trusted proxies only) with `BASE_PATH`.

## Rules of its own

| Case | Rule |
|---|---|
| Start on an address with a language (`/de/...`) | The callback address never has the language. It is kept in the session (`oidc_lang`) and used afterwards |
| Link-local, multicast and reserved addresses | Refused |
| Redirect of userinfo | Not followed |
| `authorization_endpoint` with a query | Joined with `&` |
| `authorization_endpoint` that is no web address | "OIDC provider unavailable" |
| `email_verified` and the email | Both must name the same address: either answer counts, the userinfo first |
| `?reauth=1` | Only this sign-in confirms, checked with `auth_time` |
| Callbacks | 30 a minute per address, then 429 |
| `email: null` | Counts as missing, the userinfo is asked |
| Settings changed while the provider answers | Refused |
| Unknown key id | At most every 30 seconds |
| RSA key under 1024 bits, private key in the list, `crit`, `b64` | Refused |
| Token or userinfo answer that is no object, state or nonce not ASCII | Refused with a message |
| https provider that names an http address | Refused, unless `oidc_allow_http` is on |
| Reasons in the log | One line |
| Email, name and messages in the session | Cut to fit the cookie |
| Odd `Host` header without `OIDC_REDIRECT_URI` | 400 |

## Tests

| Test | |
|---|---|
| `TestViewsMatchV1` | 4,772 answers of the real v1 views from `testdata/gen.py`: status, headers, cookie, `manager.yml`, notifications, counters, log lines, random values, every request to the provider. Keys and signatures are the same on every run. `differs` cases carry their reason |
| `security_test.go` | The whole sign-in against a real provider on this machine: state, nonce, PKCE, tokens, keys, redirects, addresses, endless answers, texts, lists, session, settings, secrets |
