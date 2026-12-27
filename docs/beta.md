# Beta

::: warning The beta is version 2
Installs on `:beta` or the beta channel get version 2 with their next update. To stay on version 1, switch to `:1` or the stable channel first, see [Stay on version 1](#stay-on-version-1).
:::

Version 2 is Traefik Manager as one Go program, host and agent. The pages and the API are the same, and the update needs no steps. What changes is in [From v1 to v2](upgrade-v2.md).

| Try the beta when | Stay on version 1 when |
|---|---|
| You can sign in to the server and change a tag back | Others depend on this Traefik and you cannot |
| You have a copy of the config folder | You have your own `gunicorn` config file and have not read [what it means](docker.md#own-start-command) |

## Image tags

| Tag | Host and agent |
|---|---|
| `:beta` | The newest beta of version 2. Moves only when a beta is released |
| `:2.0.0-beta.1`, and so on | One beta, never changes |
| `:1` | The newest version 1, also after 2.0.0 is out |
| `:latest` | The newest release: version 1 until 2.0.0 is out, then version 2 |
| `:v1-beta` | Fixes for version 1 before their release |

Every beta has [release notes](https://github.com/chr0nzz/traefik-manager/releases), marked as a pre-release.

## Stay on version 1

| Install | How |
|---|---|
| Docker, Podman, Unraid | Set the image to `ghcr.io/chr0nzz/traefik-manager:1`, pull, start again |
| [tm](tm-cli.md) | `tm update --channel stable` |
| Linux service by hand | `git checkout main` in the install directory, then the [update steps of version 1](https://github.com/chr0nzz/traefik-manager/blob/v1.17.1/docs/linux.md#updating) |

The stable channel and `main` move to version 2 when 2.0.0 is released.

## Switch to the beta

Copy the config folder first (`manager.yml` or `manager.json`, its companion files and the keys). Update Traefik Manager first, then the agents.

### With tm

```bash
tm update --channel beta
```

It works for Docker installs and the Linux service. `tm` remembers the channel, and `tm status` shows it. See [Release channel](tm-cli.md#release-channel).

::: warning Switched to beta with tm 1.16.0 or older
Update `tm`, then run `tm update --channel beta` once so the channel is saved.
:::

### Docker

```yaml
image: ghcr.io/chr0nzz/traefik-manager:beta
```

```bash
docker compose pull traefik-manager && docker compose up -d traefik-manager
```

### Linux service

As the user that owns the install directory:

```bash
cd /opt/traefik-manager
git fetch origin dev && git checkout dev && git pull
bash scripts/setup-assets.sh && sudo systemctl restart traefik-manager
```

Keep the old start line and the `venv` folder in the unit while you try the beta: the way back needs them. When `setup-assets.sh` stops with an error, do not restart. The running version goes on.

### Agents

| Traefik Manager | Agent 1.x | Agent 2.x |
|---|---|---|
| 2.x | Works | Works |
| 1.x | Works | Not supported |

| Agent | Beta |
|---|---|
| Docker | `ghcr.io/chr0nzz/traefik-manager-agent:beta`, or `tm update --channel beta` on its machine |
| Binary | Stays on 1.x with `tm`. By hand: `tma-linux-<arch>` from the files of the pre-release, see [Updating](agent.md#updating) |

## Check it

| | |
|---|---|
| You sign in once more | Old sessions end with the update |
| **Settings - About** | Shows version 2 |
| `manager.json` in the config folder | The settings in use. `manager.yml` is the copy from before the update. Installs with [`SETTINGS_PATH`](env-vars.md#settings-path) keep the file named there |
| Routes, middlewares, agents, notifications | As before |

## Back to version 1

Version 1.17.2 reads everything version 2 wrote. Take the agents back first, then Traefik Manager.

Version 1 reads `manager.yml` only. To take the changes made in version 2 along, stop Traefik Manager and keep a copy of the config folder, then run this in it, as root or as the owner of the files:

```bash
for f in manager agents dashboard templates notifications; do
  if [ -f $f.json ]; then cp -p $f.json $f.yml; fi
done
```

| Without the copy | |
|---|---|
| Settings, password, 2FA, API keys, agents | As on the day of the update. API keys deleted since then work again |
| Routes switched off in version 2 | Missing in version 1. Switch them on first, or make the copy |
| Installed new with 2.0.0-beta.2 or later | Version 1 finds no settings and starts as a new install |

| Version 2 again later | |
|---|---|
| Changes made in version 1 | Not taken over, `manager.json` counts again. Routes switched off in version 1 are missing. To use the changes, delete the `.json` files named above first |

| Install | How |
|---|---|
| Docker, host and agent | Set the image to `:1`, pull, start again, on the same folders |
| tm | `tm update --channel stable` |
| Linux service | [Back to version 1](linux.md#back-to-version-1) |

| | |
|---|---|
| Kept, with the copy above | Routes, settings, passwords, 2FA, API keys, agents and their keys, notifications, backups. Changes made in version 2 too |
| Not kept | [Customize](customize.md) options that version 1 does not have. Sign in once more |
| Back to 2.0.0-beta.1 | The same way, it reads `manager.yml` too |
| A version older than 1.17.1 | Not tested. Go back to `:1` |
| The settings from before the update | Leave out the copy. Without a `manager.json`: stop Traefik Manager and rename `manager.yml.before-json` to `manager.yml` |

## Not in the beta

| | |
|---|---|
| umbrelOS | No beta app |
| `tm` | `tm` 1.17 works with version 2. It still needs Python for Linux service installs |
| Linux on arm64 and armv7 | Built, not tried on real machines. Tell us how it goes |

## Report a problem

[Open an issue](https://github.com/chr0nzz/traefik-manager/issues/new/choose), or [start a discussion](https://github.com/chr0nzz/traefik-manager/discussions) if you are not sure that it is a bug.

| Please add | |
|---|---|
| Version | **Settings - About**, and that it is the beta |
| What you did, what happened, what you expected | |
| Logs from that moment | `docker compose logs traefik-manager`, or `journalctl -u traefik-manager` |
| Does version 1 do the same? | When you know |
| Your setup | Docker or Linux, a proxy in front, agents, OIDC provider, CrowdSec |

Remove passwords, tokens and domains you want to keep private. Report a security problem [in private](https://github.com/chr0nzz/traefik-manager/security/advisories/new).

## Test one fix

| Fix for | Image | |
|---|---|---|
| Version 2 | `:beta` | In the next beta |
| Version 1 | `:v1-beta` | Before the next 1.x release |

Switch, try what failed, tell us in the issue, and switch back if you like.

---

## Mobile app

| Platform | Beta |
|---|---|
| iPhone, iPad and Apple silicon Mac | [Join the TestFlight beta](https://testflight.apple.com/join/zjT2P6JN) |

Install the [TestFlight](https://apps.apple.com/app/testflight/id899247664) app, open the link and tap **Accept**. TestFlight updates the app when a new beta build is out. Send feedback from TestFlight or [open an issue](https://github.com/chr0nzz/traefik-manager-mobile/issues).

To leave the beta, install [Traefik Manager from the App Store](https://apps.apple.com/us/app/traefik-manager/id6826725061).
