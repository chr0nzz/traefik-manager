# setup

The setup wizard, the page after `reset-password` and the three checks of the wizard, in Go.

| Address | Handler | Limits (POST, in this order) |
|---|---|---|
| `/setup` | `wizard` | After `reset-password` only: `LOGIN_FAILURE_LIMIT`, and `OTP_FAILURE_LIMIT` when two-factor is on. Always: 5 a minute per address |
| `/setup/test-crowdsec`, `/setup/test-git` | `probe` | 10 a minute per address |
| `/api/setup/test-connection` | `probe` | - |

## Who gets in

| State | `/setup` | Checks |
|---|---|---|
| `manager.yml` cannot be read, or lost settings while the program runs (`internal/gate/README.md`) | 503 from the gate, nothing is written | 503 |
| Setup complete | To `/`, or to `/force-change-password` | 404, `test-connection` 403 |
| Sign-in off | To `/` | Open until setup is complete |
| A password or `ADMIN_PASSWORD` exists, not signed in | To `/login` | 404, `test-connection` 401 |
| No password | Open | Open |
| `setup_password_reset` | Reset form: temporary password, code when two-factor is on | As without it |

| Rule | |
|---|---|
| Two people at once | The settings are compared again under the lock of `manager.yml`, right before the write. The first one owns the instance, the other is sent to `/setup`. The route file is written under the same lock, so it always belongs to the owner |
| Order of locks | `config:local` edit lock, edit slot, `manager.yml` |
| Forms and JSON that cannot be read | 400 |
| Session | New after the wizard and after a reset, with the epoch of the settings that were checked |

## Detection

| Value | Where, first hit |
|---|---|
| Domain and service | `self_route` in `manager.yml`, a route in the config files that leads to `traefik-manager` or port 5000, the labels of the own container |
| Own container | Id from the mounts of `/etc/hostname`, `/etc/hosts` or `/etc/resolv.conf`, else `HOSTNAME` when it is a container id. No id: no labels |
| Entry point | `self_route`, else the first one on port 443, else the first one, else `websecure` |
| Tabs | Providers of `/api/overview` |

## Rules of its own

| Case | Rule |
|---|---|
| Session ended by a password change or by inactivity | To `/login` |
| Two forms at the same moment | The first one wins |
| Own labels | Only the own container |
| `` ` ``, `{`, `}` or line breaks in the domain, service or entry point of the own route | Refused |
| Own route into one of Traefik Manager's own files | Refused |
| Broken config file | File, line and reason |
| Body over 64 KiB or 1000 fields, not UTF-8, odd multipart, `NaN` | 400 |
| Connection errors of the checks | Short reason, translated |
| Login in an address of a check | Hidden |
| Reset with two-factor on and a secret that cannot be read | Refused after the temporary password, names `--disable-otp` |


## Tests

| Test | |
|---|---|
| `TestPagesLikeV1` | Every page of `internal/pagecorpus` for `/setup` |
| `TestViewsMatchV1` | 8,288 answers of the real v1 views from `testdata/gen.py`: status, headers, cookie, `manager.yml`, config files, notifications, counters, log lines, outbound requests, git calls. `differs` cases carry their reason |
| `security_test.go` | One owner under parallel forms and with two processes, changes between check and write, closed states, reset window and its limits, tokens, secrets, hostile values in both files, own files, addresses, redirects, endless servers, own container, the 18 upgrade fixtures |
