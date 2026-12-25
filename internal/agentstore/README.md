# agentstore

The registered agents, stored in `agents.yml` as JSON content through `internal/ownfile` in its private mode.

| Call | |
|---|---|
| `Open(settingsPath, secrets, info, warn)` | One store per process |
| `Prepare()` | At the start: moves agents of an old `manager.yml` over, encrypts secrets written in clear, stores YAML as JSON. `true` when a secret was encrypted (the launcher raises the Security notification) |
| `Load()` | The agents, secrets in clear. `*RefusedError` when the file cannot be read |
| `List()` | `Load()`, an unreadable file reads as no agents and is logged once |
| `Find(id)` | One agent; `false` when the file cannot be read or old agents were not moved yet |
| `Lock()` | `agents.yml.lock`, Held for load, change and save. Lock order: this lock, then `config:agent:<id>` |
| `Save(agents)` | Under the lock. Refuses with `*RefusedError` instead of replacing a file it cannot read |

| Rule | |
|---|---|
| Secrets | `api_key`, `crowdsec_api_key`, `crowdsec_machine_password`, `git_backup_token` are encrypted. One the key does not open reads as empty and its stored value goes back to the file unchanged (`HasSecret` tells it from no secret) |
| Key that cannot be used | A save is refused, the message names `OTP_ENCRYPTION_KEY` or `.otp_key`, never the value |
| Mode | At most 600, a stricter mode is kept. Same for `agents.yml.before-json` |
| Backup | Never holds a secret in clear: it is encrypted in the old YAML first, then the backup is made |
| Entries without `id`, `name` or `url` | Not listed, kept in the file |
| `agents.yml.before-json`, `.tmp.*`, `.corrupt-*` | Own files: refused as log, static or config path (`internal/settings`) |

## Tests

| File | |
|---|---|
| `testdata/store.json.gz` from `testdata/gen.py` | 1,110 files read and saved by v1: 14 upgrade fixtures that have one, 27 fields x 24 values, odd shapes, tokens of another key, 400 random files; 5 old `manager.yml` files. Same fields, same refusals, same bytes after a save (tokens compared by content) |
| `agentstore_test.go` | Modes, backup without clear secrets, unreadable files, wrong and missing key, parallel changes |
