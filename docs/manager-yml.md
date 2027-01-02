# manager.json Reference

`manager.json` is Traefik Manager's settings file, stored at `/app/config/manager.json` by default (override with [`SETTINGS_PATH`](env-vars.md)).

::: info
You don't normally need to edit this file by hand - all settings are managed through the **Settings** panel in the UI. This page is a reference for advanced use, scripted deployments, or bypassing the setup wizard.
:::

## Format

Since version 2 the settings are JSON, in `manager.json`.

| Install | File |
|---|---|
| New | `manager.json` |
| Updated from version 1 or from 2.0.0-beta.1 | The first start copies `manager.yml` to `manager.json` and uses that one. `manager.yml` stays as it was |
| [`SETTINGS_PATH`](env-vars.md#settings-path) is set: Linux services, `tm`, Unraid | The file named there, often still `manager.yml`. It is never moved |
| `manager.yml` is mounted as a single file, empty or broken, or the folder is read-only | `manager.yml` stays in use |
| `manager.yml` is a link | The first start replaces the link with a normal file, the next one moves it to `manager.json` |

`agents`, `dashboard`, `templates` and `notifications` follow the settings file: `.json` beside `manager.json`, `.yml` beside `manager.yml`. When both `manager.json` and `manager.yml` are there, `manager.json` counts. The log says so when `manager.yml` is the newer one.

| File | Format |
|---|---|
| `manager.json`, `agents.json`, `dashboard.json`, `templates.json`, `notifications.json` | JSON |
| The same files as YAML, from version 1 or put there by hand | Still read. Stored as JSON at the next start or save, the old file is [kept](#copy-of-the-old-file) |
| Traefik's own files: `dynamic.yml`, `traefik.yml` and the others in your config folder | YAML, never converted |

## Companion files

TM stores some data in separate files alongside `manager.json` in the same config directory:

| File                        | Contents                                                                                                                        |
| -----------------------------| ---------------------------------------------------------------------------------------------------------------------------------|
| `manager.json`               | All TM settings - auth, domains, tabs, notification channels, OIDC, git backup, CrowdSec, disabled routes                                    |
| `manager.yml.before-json` | The settings as they were before the upgrade to v2, which stores them as JSON. See [Copy of the old file](#copy-of-the-old-file) |
| `agents.json`                | Remote agent registrations as JSON (encrypted API keys). Created with the first agent |
| `agents.yml.before-json`    | The agent registrations as they were before the upgrade to v2, which stores them as JSON. Written once, holds secrets, safe to delete |
| `templates.json`             | Custom middleware templates created from the Middlewares tab toolbar, as JSON                                                      |
| `templates.yml.before-json` | The templates file as it was before the upgrade to v2, which stores it as JSON. Written once, safe to delete                    |
| `notifications.json`         | Recent notification history as JSON, capped at the 200 newest entries                                                                   |
| `notifications.json.lock`    | Empty lock file. `manager.json`, `agents.json`, `dashboard.json` and `templates.json` have one too. Safe to delete while TM is stopped |
| `notifications.json.next_id` | The next notification id, so ids are never reused after a clear. Safe to delete while TM is stopped                             |
| `notifications.yml.before-json` | The notification history as it was before the upgrade to v2, which stores it as JSON. Written once, safe to delete |
| `notification_queue.json`   | What a digest or quiet-hours window is holding, up to 500 per channel. Safe to delete while TM is stopped                        |
| `.rate_limits.json`         | Rate limit and wrong two-factor code counts, with its `.lock` file. Safe to delete while TM is stopped     |
| `monitor.json`              | Last results of the background checks, with `.monitor.lock`. Safe to delete while TM is stopped |
| `crowdsec-decisions.json`, `crowdsec-alerts.json` | Cache of the CrowdSec tab. Safe to delete while TM is stopped |
| `cache/`, `geoip/`          | App icons and the GeoIP database |
| `.trusted_proxies_default`  | Which [`TRUSTED_PROXIES`](env-vars.md#trusted-proxies) default this install has |
| `dashboard.json`             | Dashboard custom groups and per-card overrides as JSON, kept per server                                                         |
| `dashboard.yml.before-json` | The dashboard file as it was before the upgrade to v2, which stores it as JSON. Written once, safe to delete                    |
| `.secret_key`, `.otp_key`   | Auto-generated session key and the Fernet key for every encrypted field below. Lose `.otp_key` and those secrets are unreadable |

None of these need to be edited by hand. Back up the entire config directory to preserve all TM state.

### Copy of the old file

| Install | The settings from before version 2 |
|---|---|
| Moved to `manager.json` | `manager.yml`, unchanged. The same for the other files above |
| Still on `manager.yml`, and every install that ran 2.0.0-beta.1 | `manager.yml.before-json` |

| | |
|---|---|
| Holds | Your old password hash and the encrypted secrets. At most the owner can read it |
| `manager.json` is gone at a start | `manager.yml` is copied again, with the old password and API keys |
| Delete it | Once you do not want to go back to v1 |
| Back to v1 | See [Back to version 1](beta.md#back-to-version-1) |
| `.before-json` when you go to v2 again | A new copy with the next name, `manager.yml.before-json-1` up to `-99`. Older copies are never changed |
| No copy possible, a plain secret that cannot be encrypted, or a result v1 could not read or over 16 MB | The file stays YAML and is still used, the container log says why. The next start tries again |

---

## Hand-written secrets

Encrypted fields are marked **Fernet-encrypted** below. You can write any of them in plain text and TM will read the value as written. On the next start TM encrypts it in place and raises a Security notification saying it did.

| You write | TM does |
| ---| ---|
| `"oidc_client_secret": "my-secret"` | Reads `my-secret`, rewrites the key encrypted on next start |
| `"oidc_client_secret": "gAAAAA..."` | Decrypts it, leaves the file alone |
| A value encrypted with a different `.otp_key` | Reads it as empty and logs a warning |

`agents.json` works the same way, so a hand-written `api_key`, `crowdsec_api_key`, `crowdsec_machine_password` or `git_backup_token` is read and then encrypted. A value that does not decrypt stays in `agents.json` until you enter a new one.

The rewrite needs the config directory to be writable. If it is not, the plain text keeps working and TM keeps the file as it is.

Prefer [environment variables](env-vars.md) for scripted deployments: `OIDC_CLIENT_SECRET` and the other `OIDC_*` variables never put the secret in the file in the clear.

---

## Editing by hand

Safest is to stop Traefik Manager, edit, and start it again. While it runs, a save in the UI writes the whole file again.

| In the file | |
|---|---|
| A comma too many or missing at the end of a line, `# note` lines | Read. The next save writes clean JSON without the notes |
| A line in YAML style, such as `default_theme: light`, in the braces or after the last one | Read. After the last brace it wins over the same key above |
| A key twice in the braces, a missing quote, a missing end | Cannot be read, see below |
| No braces, YAML of version 1: a quote in the name of a setting, such as `auth_enabled": false` | Read without that setting. The log names the line at the start |

`jq . manager.json` shows the place of a mistake.

### Editing while Traefik Manager runs

Changes count with the next request. When the file is broken, deleted or emptied, or a line that protects the sign-in is gone, Traefik Manager locks itself: it writes nothing and pauses its background checks until the file is repaired.

| Who | Gets |
|---|---|
| Signed-in browsers, `ADMIN_PASSWORD` | `503` with the file, the line and the reason |
| API keys and the mobile app, new sign-ins with the stored password | Refused as if the key or password was wrong |

The log has the reason too.

| Gone or broken | To go on |
|---|---|
| The file, its end, or everything in it | Put it back |
| `password_hash`, `setup_complete`, `otp_enabled` or `oidc_enabled` that was on | Put the line back, or restart to use the file as it is |
| A mistake in the text | Correct it |

To switch something off, set it to `false` instead of deleting its line: `"otp_enabled": false` works without a restart. To delete `password_hash` and get a new password, see [Reset Password](reset-password.md#method-3-manual-reset-via-manager-json).

---

## Example

The file of a new install, before a password is set.

```json
{
  "domains": [
    "example.com"
  ],
  "cert_resolver": "cloudflare",
  "traefik_api_url": "http://traefik:8080",
  "auth_enabled": true,
  "auth_external_ack": false,
  "password_hash": "",
  "visible_tabs": {
    "dashboard": false,
    "routemap": false,
    "docker": false,
    "kubernetes": false,
    "swarm": false,
    "nomad": false,
    "ecs": false,
    "consulcatalog": false,
    "redis": false,
    "etcd": false,
    "consul": false,
    "zookeeper": false,
    "http_provider": false,
    "file_external": false,
    "internal": false,
    "certs": false,
    "tls": false,
    "crowdsec": false,
    "plugins": false,
    "logs": false,
    "static": false
  },
  "must_change_password": false,
  "setup_password_reset": false,
  "setup_complete": false,
  "session_epoch": 0,
  "admin_password_fp": "",
  "otp_secret": "",
  "otp_enabled": false,
  "disabled_routes": {},
  "managed_middlewares": {},
  "api_keys": [],
  "api_key_enabled": false,
  "self_route": {
    "domain": "",
    "service_url": ""
  },
  "acme_json_path": "",
  "access_log_path": "",
  "static_config_path": "",
  "oidc_enabled": false,
  "oidc_provider_url": "",
  "oidc_client_id": "",
  "oidc_client_secret": "",
  "oidc_display_name": "OIDC",
  "oidc_allowed_emails": "",
  "oidc_allowed_groups": "",
  "oidc_allow_any_authenticated": false,
  "oidc_auto_login": false,
  "default_theme": "dark",
  "default_language": "",
  "ui_prefs": {},
  "geoip_enabled": false,
  "geoip_db_path": "",
  "route_check_enabled": true,
  "route_check_interval": 300,
  "provider_tabs_seen": [],
  "oidc_groups_claim": "groups",
  "notification_channels": [],
  "notifications_read_until": 0,
  "webhook_url": "",
  "webhook_type": "discord",
  "webhook_username": "",
  "webhook_password": "",
  "crowdsec_lapi_url": "",
  "crowdsec_api_key": "",
  "crowdsec_alert_limit": "",
  "crowdsec_machine_id": "",
  "crowdsec_machine_password": "",
  "crowdsec_client_cert": "",
  "crowdsec_client_key": "",
  "crowdsec_ca_cert": "",
  "traefik_api_user": "",
  "traefik_api_password": "",
  "git_backup_enabled": false,
  "git_backup_repo": "",
  "git_backup_branch": "main",
  "git_backup_username": "",
  "git_backup_token": "",
  "git_backup_commit_message": "traefik-manager: {action} at {timestamp}",
  "git_backup_auto_push": true,
  "agent_api_rate_limit": 30,
  "backup_keep_count": 0,
  "log_line_steps": [
    100,
    200,
    500,
    1000
  ]
}
```

---

## Connection

### `domains`

**Type:** list - **Default:** `["example.com"]` - **Env:** `DOMAINS`

Base domains shown as options in the Add Route form. In **Settings - Connection - Domains** and in `DOMAINS`, separate them with commas, spaces or new lines; each one is trimmed and lowercased, and empty entries and duplicates are dropped. Connection changes are written only when you click **Save** (or press Enter in a field); the panel shows **Unsaved changes** until then. Removing a Settings domain chip in the route form also removes it here.

```json
"domains": ["example.com", "home.lab"]
```

---

### `cert_resolver`

**Type:** string - **Default:** `"cloudflare"` - **Env:** `CERT_RESOLVER`

One or more ACME cert resolver names, comma-separated. The first is the default for new routes. Set to `none` if you manage certificates externally.

```json
"cert_resolver": "letsencrypt, cloudflare"
```

---

### `traefik_api_url`

**Type:** string (URL) - **Default:** `"http://traefik:8080"` - **Env:** `TRAEFIK_API_URL`

Internal URL of the Traefik API. Must be reachable from inside the TM container.

```json
"traefik_api_url": "http://traefik:8080"
```

---

### `traefik_api_user` / `traefik_api_password`

**Type:** string - **Default:** `""` - **Env:** `TRAEFIK_API_USER` / `TRAEFIK_API_PASSWORD`

HTTP Basic Auth credentials for the Traefik API, needed only when it sits behind basic auth. Both are required together. The password is stored encrypted. Set via **Settings - Connection**.

---

## Authentication

### `auth_enabled`

**Type:** boolean - **Default:** `true` - **Env:** `AUTH_ENABLED`

Set to `false` when TM is protected by an external auth provider (Authentik, Authelia, etc.).

```json
"auth_enabled": false
```

::: warning
When `false` and OIDC is also disabled, the UI is fully open (TM logs a SECURITY warning at startup). If `oidc_enabled` is `true`, OIDC login is still enforced. Only disable behind another auth layer.
:::

---

### `auth_external_ack`

**Type:** boolean - **Default:** `false`

Confirms the open-UI state above is deliberate. When `true` the startup SECURITY warning becomes an informational line. Set by **Acknowledge and hide** in Settings - Authentication.

---

### `password_hash`

**Type:** string (bcrypt hash) - **Default:** `""`

Managed by the UI (Settings - Authentication) or the [CLI reset command](reset-password.md). Left empty, TM generates a random password on start and prints it to the container log (see [Reset Password](/reset-password#method-3-manual-reset-via-manager-json)). To generate a hash manually:

```bash
docker run --rm -it ghcr.io/chr0nzz/traefik-manager:latest traefik-manager hash-password
```

The command needs [version 2](upgrade-v2.md#still-on-version-1).

---

### `must_change_password`

**Type:** boolean - **Default:** `false`

When `true`, a browser signed in with the local password stays on a forced password-change screen until a new password is set, going through the setup wizard first if setup is not finished. API keys, OIDC sign-ins and installs with login turned off are not affected. Set automatically by the CLI reset command when run with no password option.

---

### `setup_password_reset`

**Type:** boolean - **Default:** `false`

When `true`, opening Traefik Manager asks for the temporary password and a new password, and nothing else - the setup wizard is
skipped and the rest of `manager.json` is left alone. It clears on any password change and on the next
successful sign-in, by password, two-factor or OIDC. Set by the CLI reset command when run with no password option.

---

### `session_epoch`

**Type:** integer - **Default:** `0`

Every browser session remembers the value it signed in under, and is signed out once it no longer matches. Changing or resetting the password, turning off two-factor, changing `ADMIN_PASSWORD`, and **Sign out other sessions** each raise it by one. Raise it by hand after writing a password hash into this file.

---

### `admin_password_fp`

**Type:** string - **Default:** `""`

A keyed fingerprint of `ADMIN_PASSWORD`, never the password itself. When it changes between starts, every session is signed out. Managed automatically.

---

### `setup_complete`

**Type:** boolean - **Default:** `false`

Set to `true` automatically at the end of the setup wizard. Pre-set to `true` to skip the wizard entirely (see [Bypassing the setup wizard](#bypassing-the-setup-wizard)).

---

## Two-Factor Authentication

### `otp_enabled`

**Type:** boolean - **Default:** `false`

Whether TOTP 2FA is active. Managed via **Settings - Authentication - Two-factor**.

---

### `otp_secret`

**Type:** string (Fernet-encrypted) - **Default:** `""`

The TOTP secret, encrypted at rest. Generated when 2FA is enabled, cleared when disabled. Do not edit by hand.

---

## API Keys

### `api_key_enabled`

**Type:** boolean - **Default:** `false`

Whether API key authentication is active. When `true`, requests with a valid `X-Api-Key` header bypass the session login. Set automatically when any key exists.

---

### `api_keys`

**Type:** list - **Default:** `[]`

List of active API keys. Each entry contains `id`, `name`, `hash`, `preview`, and `created_at`. Managed via **Settings - Authentication - API Keys**. Up to 10 keys can exist.

```json
"api_keys": [
  {
    "id": "k3f9a0c2d1b4e5f60",
    "name": "My Phone",
    "hash": "sha256:3f9a...",
    "preview": "abcd1234...ef56",
    "created_at": "2026-04-03 12:00"
  }
]
```

---

## OIDC / SSO

### `oidc_enabled`

**Type:** boolean - **Default:** `false`

When `true`, a "Sign in with [display name]" button appears on the login page.

---

### `oidc_provider_url`

**Type:** string - **Default:** `""`

Issuer URL of the OIDC provider, without the `/.well-known/openid-configuration` suffix. Must match the `issuer` in the discovery document, apart from a trailing `/`.

```json
"oidc_provider_url": "https://keycloak.example.com/realms/myrealm"
```

---

### `oidc_client_id`

**Type:** string - **Default:** `""`

The client ID registered with your OIDC provider.

---

### `oidc_client_secret`

**Type:** string (Fernet-encrypted) - **Default:** `""`

The client secret. Stored encrypted at rest. Set it in the Settings UI, with `OIDC_CLIENT_SECRET`, or in plain text here - see [Hand-written secrets](#hand-written-secrets).

---

### `oidc_display_name`

**Type:** string - **Default:** `"OIDC"`

Label on the login button: "Sign in with [display name]".

---

### `oidc_allowed_emails`

**Type:** string (comma-separated) - **Default:** `""`

Restrict login to specific email addresses. Leaving this **and** `oidc_allowed_groups` empty denies all OIDC logins unless `oidc_allow_any_authenticated` is `true`.

---

### `oidc_allowed_groups`

**Type:** string (comma-separated) - **Default:** `""` (skip check)

At least one group must match. Leave empty to skip group enforcement.

---

### `oidc_allow_any_authenticated`

**Type:** boolean - **Default:** `false`

Allow every account the provider authenticates, with no email or group allowlist. Set in **Settings - Authentication - OIDC / SSO - Access Control**.

---

### `oidc_allow_http`

**Type:** boolean - **Default:** `false`, only written after it was switched on

Allow `http` addresses named by a provider whose URL uses `https`. The client secret is then sent unencrypted. Set in **Settings - Authentication - OIDC / SSO - Provider**.

---

### `oidc_groups_claim`

**Type:** string - **Default:** `"groups"`

The claim name in the userinfo response that contains groups. Varies by provider (Keycloak: `groups`, some use `roles`).

---

### `oidc_auto_login`

**Type:** boolean - **Default:** `false`

Redirect straight to the provider instead of showing the login page. Append `?auto=0` to the login URL to reach the password form.

---

## Notifications

### `notification_channels`

**Type:** list - **Default:** `[]`

Notification destinations, each with its own type, credentials, filters and schedule. Managed via **Settings - Notifications**. See [Notifications](webhooks.md) for setup.

| Key | Type | Notes |
|---|---|---|
| `id` | string | Generated, e.g. `ch_1a2b3c4d` |
| `name` | string | Label shown in the UI |
| `kind` | string | `discord`, `slack`, `ntfy`, `unifiedpush`, `generic`, `gotify`, `pushover`, `pushbullet`, `telegram` |
| `enabled` | boolean | Default `true` |
| `url` | string | Webhook, topic or server URL |
| `token` | string (Fernet-encrypted) | Gotify app token, Pushover app token, Pushbullet access token, Telegram bot token |
| `token2` | string (Fernet-encrypted) | Pushover user key, Telegram chat ID |
| `username` | string | Basic auth username for ntfy or generic |
| `password` | string (Fernet-encrypted) | Basic auth password for ntfy or generic |
| `categories` | list | Any of `config`, `backup`, `security`, `traefik`, `certs`, `crowdsec`, `agent`, `update`. Empty means all |
| `min_severity` | string | `info`, `success`, `warning` or `error`. Default `info` |
| `digest` | string | `immediate`, `hourly` or `daily`. Default `immediate`. A summary that cannot be delivered is tried again every minute until its events are older than a day (`daily`: two days) |
| `quiet_hours` | string | `HH:MM-HH:MM`, e.g. `22:00-07:00`. Empty means always on |
| `break_through` | boolean | Send `error` messages during quiet hours. Default `false` |

```json
"notification_channels": [
  {
    "id": "ch_1a2b3c4d",
    "name": "Phone",
    "kind": "telegram",
    "enabled": true,
    "url": "",
    "token": "gAAAAAB...",
    "token2": "gAAAAAB...",
    "username": "",
    "password": "",
    "categories": ["security", "traefik"],
    "min_severity": "warning",
    "digest": "immediate",
    "quiet_hours": "22:00-07:00",
    "break_through": true
  }
]
```

Entries with an unknown `kind` are not used and dropped at the next save. Secrets are encrypted at rest - always set them through the UI.

---

### `webhook_url` / `webhook_type` / `webhook_username` / `webhook_password`

**Type:** string - **Default:** `""`, `"discord"`, `""`, `""`

The single webhook from before v1.12.0. Still read as a channel named **Webhook** while `notification_channels` is absent. Once channels exist these keys are ignored.

---

## File Paths

These can be changed without a container restart via **Settings - System Monitoring - File Paths**. The UI setting takes priority over the env var.

A path set here is refused when it is under `/proc`, `/sys` or `/dev`, is one of Traefik Manager's own files, or has the wrong type:

| Field | Must be |
|---|---|
| `acme_json_path` | `.json` files or a directory |
| `access_log_path` | a file, not a directory |
| `static_config_path` | an existing `.yml`, `.yaml` or `.toml` file |

A refused path is not saved, and one already in `manager.json` is ignored with a warning in the container log. Env var paths are not checked.

### `acme_json_path`

**Type:** string - **Default:** `""` (falls back to `ACME_JSON_PATH`, then `/app/acme.json`)

Path to Traefik's `acme.json` inside the TM container. Required for the Certificates tab.

Accepts several files comma-separated, or a directory whose `.json` files are all read - useful when you run more than one cert resolver, since Traefik gives each its own storage file.

```json
"acme_json_path": "/letsencrypt/ovh.json, /letsencrypt/lan.json"
```

---

### `access_log_path`

**Type:** string - **Default:** `""` (falls back to `ACCESS_LOG_PATH`, then `/app/logs/access.log`)

Path to Traefik's access log. Required for the Logs tab.

```json
"access_log_path": "/var/log/traefik/access.log"
```

TM's own files and backups, ACME files, certificates, keys, `usersFile` files and everything in `/run/secrets` and `/run/credentials` are not shown as a log. In `/etc` and in TM's config folder the file or its folder must have `log` or `access` in its name. Directly in the config folder or in an ACME folder, the file itself. A saved path that is not allowed is ignored, and the Logs tab says why. `ACCESS_LOG_PATH` is used as it is.

---

### `static_config_path`

**Type:** string - **Default:** `""` (falls back to `STATIC_CONFIG_PATH`; there is no built-in default path)

Path to Traefik's static config. Required for the Plugins tab and Static Config editor - both stay unconfigured while this and the env var are empty.

```json
"static_config_path": "/etc/traefik/traefik.yml"
```

---

### `log_line_steps`

**Type:** list of 4 integers - **Default:** `[100, 200, 500, 1000]` - **Env:** `LOG_LINE_STEPS`

The Logs tab line count buttons. Each 1 to 50000, all different, saved sorted. The largest sets the Host's max for `GET /api/traefik/logs` (never under 1000). An invalid value falls back to the default. Set in **Settings - System Monitoring - Logs**.

```json
"log_line_steps": [5000, 10000, 25000, 50000]
```

---

## Backups

### `backup_keep_count`

**Type:** integer - **Default:** `0` (keep all) - **Env:** `BACKUP_KEEP_COUNT`

How many timestamped `.bak` files to keep per config file. Set in **Settings - Backups**.

---

## UI & Tabs

### `default_theme`

**Type:** string - **Default:** `dark`

The default theme for the UI and the login page. One of `dark`, `light`, or `system` (follows the OS preference). Set by the theme toggle in the nav bar or in **Settings - Interface - General - Appearance**.

```json
"default_theme": "light"
```

### `default_language`

**Type:** string - **Default:** `''`

The interface language, for the UI and the login page. Empty follows each browser's language, falling back to English when Traefik Manager does not have it. Otherwise a language tag such as `de`, `fr` or `zh-Hans`, from the languages this release ships. Set by the language button in the nav bar or in **Settings - Interface - General - Language**. A tag that is not available is ignored and the browser's language is used.

```json
"default_language": "de"
```

### `ui_prefs`

**Type:** map - **Default:** `{}`

Display preferences, stored here rather than in the browser so they follow you across browsers, devices and private windows. Set in the [Customize](customize.md) panel, by the toggles in **Settings - Interface** and by the card/list buttons on the Routes, Middlewares and Services tabs. Managed automatically; there is no need to edit it by hand.

| Key | Values | Default |
|---|---|---|
| `showStatCards`, `compactStatCards`, `showEntrypoints`, `showPqCard` | boolean | `true`, `false`, `true`, `true` |
| `layoutMode` | `fluid` \| `fixed` | `fluid` - fills the screen, or capped width |
| `staticPlacement` | `off` \| `settings` \| `tab` | Where the Static Config editor lives. Unset follows `visible_tabs.static` |
| `dashPodDensity` | `list` \| `icons` | `list` - dashboard categories as rows with domains, or a compact grid of app icons |
| `statBarScope` | `all` \| `dashboard` | Which tabs show the stat cards and entry points. `all` (default) means Dashboard, Routes, Middlewares and Services; `dashboard` limits them to the Dashboard tab. Only these two values are stored - any other value (including `none` or a comma-separated list) is discarded when the file is loaded. |
| `logLines`, `pqLines` | One of the `log_line_steps` | Lines the Logs tab and the Post-quantum card read |
| `pqWhole` | `true` or `false` | `true`: the Post-quantum card counts the whole log, `pqLines` is not used |
| `themePreset` | `default` \| `classic` \| `graphite` \| `clay` \| `black` \| `harbor` | `default` |
| `accentColor` | `#rrggbb` | Empty: the accent of the preset. A shade that is hard to read is corrected on the page, not in the file |
| `contrast` | `normal` \| `high` | `normal` |
| `density` | `comfortable` \| `compact` | `comfortable` |
| `navOrder`, `navPinned` | lists of tab names | Empty: the order of Traefik Manager, nothing pinned |
| `navHidden` | `middlewares`, `live` | Empty. The other tabs are in `visible_tabs` |
| `navFoldProviders` | boolean | `false` |
| `startTab` | a tab name | Empty: Dashboard when it is on, else Routes |
| `dashColumns` | `auto` \| `1` \| `2` \| `3` \| `4` | `auto`. A phone always has one column |
| `dashFields` | `domain`, `service`, `provider`, `entrypoints`, `middlewares`, `status` | `domain`, `status` |
| `logsAutoRefresh` | boolean | `false` - poll the access log while the Logs tab is open and visible |
| `showDocsLink`, `showApiLink`, `showShortcutsBtn`, `showIpDiagBtn`, `showLangPicker` | boolean | `true`, `false`, `true`, `true`, `true` |
| `showTraefikBadge`, `showTmBadge`, `showRouteIcons` | boolean | `true`, `true`, `false` |
| `routeViewMode`, `mwViewMode`, `svcViewMode` | `grid` \| `list` | `grid` |
| `staticOpenSections`, `settingsOpenSections` | list | Which accordion sections were left open |

```json
"ui_prefs": {
  "showApiLink": true,
  "compactStatCards": true,
  "svcViewMode": "list"
}
```

Unknown keys are dropped rather than stored. A few things stay in the browser deliberately, because they describe that device rather than a preference: the active server, dismissed notices, and notification read markers.

---

### `geoip_enabled`

**Type:** boolean - **Default:** `false`

Enables [IP geolocation](geoip.md) - country flags and a world map in the Logs and CrowdSec tabs. Toggle in **Settings - Interface - General - Geolocation**.

```json
"geoip_enabled": true
```

### `geoip_db_path`

**Type:** string - **Default:** `""` (auto-download DB-IP Lite) - **Env:** `GEOIP_DB_PATH`

Path to a custom GeoIP `.mmdb` database. Leave empty to use the free DB-IP Lite country database TM downloads automatically.

```json
"geoip_db_path": "/data/GeoLite2-Country.mmdb"
```

It must be an existing GeoIP database or a new `.mmdb` file, see [Allowed paths](geoip.md#allowed-paths).

### `visible_tabs`

**Type:** map of string - boolean - **Default:** all `false`

Controls which optional tabs are shown. Managed via the setup wizard, **Settings - Route Monitoring** (providers), **Settings - System Monitoring** (certs, plugins, logs, CrowdSec) and **Settings - Interface - Tabs** (dashboard, routemap, tls, static).

| Key | Tab |
|---|---|
| `dashboard` | Dashboard tab |
| `routemap` | Route Map tab |
| `docker` | Docker provider |
| `kubernetes` | Kubernetes provider |
| `swarm` | Docker Swarm provider |
| `nomad` | Nomad provider |
| `ecs` | Amazon ECS provider |
| `consulcatalog` | Consul Catalog provider |
| `redis` | Redis KV provider |
| `etcd` | etcd KV provider |
| `consul` | Consul KV provider |
| `zookeeper` | ZooKeeper KV provider |
| `http_provider` | HTTP provider |
| `file_external` | File provider (external) |
| `internal` | Internal tab, Traefik's own routers |
| `certs` | Certificates tab |
| `tls` | TLS Options tab |
| `crowdsec` | CrowdSec tab |
| `plugins` | Plugins tab |
| `logs` | Logs tab |
| `static` | Static Config tab - kept in step with `ui_prefs.staticPlacement` |

---

### `route_check_enabled` / `route_check_interval`

**Type:** boolean / integer - **Default:** `true` / `300`

The background [route checks](webhooks.md#background-checks). The interval is in seconds: `60`, `300`, `900` or `1800`. Set in **Settings - Notifications - Route checks**.

---

### `provider_tabs_seen`

**Type:** list - **Default:** `[]`

Providers whose tab was switched on by itself once. A tab you turn off stays off. Managed automatically.

---

### `notifications_read_until`

**Type:** integer - **Default:** `0`

Epoch seconds of the last time notifications were marked read, so the unread badge survives a restart. Set by the bell menu; do not edit by hand.

---

## Route State

### `disabled_routes`

**Type:** map - **Default:** `{}`

Stores the full config of disabled routes so they can be re-enabled without data loss. Managed automatically by the enable/disable toggle. Do not edit by hand. An agent's snapshots are keyed `agent_<id>::` and are removed when that agent is removed.

---

### `managed_middlewares`

**Type:** map - **Default:** `{}`

Ownership ledger for the middlewares and `serversTransports` that traefik-manager generated on your behalf. Each entry records that the tool created it, so it will only ever update or remove what it owns, and refuses to overwrite a same-named entry you wrote by hand. Managed automatically; do not edit by hand.

| Key | What it owns |
|---|---|
| `<route>-headers` | The middleware created by the [Security headers preset](./tab-routes#security-headers-preset) |
| `tp::<name>` | A generated `serversTransport`. Written whenever a route needs one, including Skip TLS verification as well as the streaming preset |
| `tcptp::<name>` | A generated TCP `serversTransport` (`<route>-transport` under `tcp`), written by the Backend TLS, Timeouts and PROXY protocol tabs of a TCP route. Removed with the route, or when the route is renamed |
| `svc::<name>` | A composite service ([Services tab](./tab-services)) - the parent, and one entry per generated `<name>-backend-<n>` child. The entry records the type and child list, and ownership only holds while the file still matches it, so a hand edit or a restore makes the service read only instead of being overwritten |
| `agent_<id>::...` | The same, on a remote agent - each server is tracked separately |

Deleting a route removes the transport it owns (`<route>-transport` from the route form, or the one its service links to) and its ledger entry, unless another service or a disabled route still references it. Renaming a route removes the old one the same way. Removing an agent drops every `agent_<id>::` entry.

```json
"managed_middlewares": {
  "jellyfin-headers": {
    "kind": "route-headers",
    "route": "jellyfin"
  }
}
```

---

## Self Route

### `self_route`

**Type:** map - **Default:** `{"domain": "", "service_url": ""}`

Stores TM's own Traefik route so it can be managed from within the UI. Set via **Settings - Connection - Self Route**.

```json
"self_route": {
  "domain": "manager.example.com",
  "service_url": "http://traefik-manager:5000",
  "router_name": "traefik-manager",
  "entry_point": "websecure"
}
```

---

## CrowdSec and Git backup

These sections are documented on their own pages. All are set through the UI and stored here; the secrets are Fernet-encrypted.

| Keys | Set in | Reference |
|---|---|---|
| `crowdsec_lapi_url`, `crowdsec_api_key`, `crowdsec_machine_id`, `crowdsec_machine_password`, `crowdsec_client_cert`, `crowdsec_client_key`, `crowdsec_ca_cert`, `crowdsec_alert_limit` | Settings - System Monitoring - CrowdSec | [CrowdSec tab](tab-crowdsec.md) |
| `git_backup_enabled`, `git_backup_repo`, `git_backup_branch`, `git_backup_username`, `git_backup_token`, `git_backup_commit_message`, `git_backup_auto_push` | Settings - Backups - Git | [Git Backup](git-backup.md) |

`crowdsec_read_timeout` is read from this file if you add it by hand, but TM never writes it - the next save drops it. Use [`CROWDSEC_READ_TIMEOUT`](env-vars.md) instead.

`agent_api_rate_limit` is stored here but not enforced in this release. Registered agents live in `agents.json`, not in this file.

---

## Bypassing the Setup Wizard

Pre-create `manager.json` in your config volume before the first container start:

**1. Generate a password hash**

```bash
docker run --rm -it ghcr.io/chr0nzz/traefik-manager:latest traefik-manager hash-password
```

The command needs [version 2](upgrade-v2.md#still-on-version-1).

**2. Create the file**

```json
{
  "domains": ["yourdomain.com"],
  "cert_resolver": "cloudflare",
  "traefik_api_url": "http://traefik:8080",
  "password_hash": "$2b$12$...",
  "setup_complete": true,
  "must_change_password": false
}
```

**3. Start the container**

The wizard and auto-generated password are skipped. Log in immediately with the password you hashed above.
