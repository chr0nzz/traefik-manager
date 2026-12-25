# Upgrade fixtures

One `/app/config` folder per v1 minor release, made by the real release image with the same steps each time, so v2 can be tested against what every version left on disk.

Agents have their own: [`agent/`](agent/README.md).

| File | What |
|---|---|
| `generate.py` | Starts `ghcr.io/chr0nzz/traefik-manager:<version>` in a throwaway container, drives it over HTTP, copies `/app/config` and `/app/backups` out |
| `fixtures/<version>/config` | The config folder as that version wrote it |
| `fixtures/<version>/backups` | Backups made by that version |
| `fixtures/<version>/manifest.json` | Password, 2FA secret and every step with its answer |
| `fixtures/<version>/container.txt` | Container log, temporary password removed |
| `back_to_v1.py` | Needs Docker. Starts the program twice on each fixture, and 24 simulated hours of use (`internal/launcher` `TestADay`), then v1.17.1 on the same files: settings, routes, agents, notifications and 9 more answers must be the same. `back_to_v1.py day 1.17.1` runs a part |
| `tests/test_upgrade_fixtures.py` | Starts the current code on each fixture twice: sign-in with 2FA, routes, disabled route, API key, agent key, no decrypt errors |

## Steps (same for every version)

Sign in with the temporary password, setup, forced password change, HTTP and TCP routes, two middlewares, a middleware on a route, a disabled route, an API key, dashboard groups, a middleware template, an agent, a notification channel, a webhook, 2FA, a backup. Steps a version does not have answer 404 and are kept in the manifest.

## Regenerate

```bash
cd contract/upgrade
~/.venvs/traefik-manager/bin/python generate.py 1.0.4 1.1.0 1.2.0 1.3.2 1.4.1 1.5.2 1.6.1 1.7.3 1.8.0 1.9.1 1.10.3 1.11.2 1.12.2 1.13.5 1.14.2 1.15.9 1.16.3 1.17.1
```

Needs Docker. Each container is started once, restarted once (older versions with two workers each made their own session key on first start), and removed. Add the newest release after each v1 release.

## Data

Every value is made up: `example.com`, private test addresses, password `Fixture-pass-123`, generated keys. The keys in `.otp_key` and `.secret_key` exist only here.
