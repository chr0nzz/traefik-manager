# Beta

::: warning `:beta` is version 2
Installs on `:beta`, the beta channel of `tm` or the `dev` branch get version 2 with their next update. Read the [beta page of version 2](https://dev.traefik-manager.pages.dev/beta) first: how to switch, what changes and the way back.
:::

## Stay on version 1

| Install | How |
|---|---|
| Docker, Podman, Unraid, host and agent | Set the image tag to `:1` or `:latest`, pull, start again |
| [tm](tm-cli.md) | `tm update --channel stable` |
| Linux service by hand | `git checkout main` in the install directory, as the user that owns it, then the [update steps](linux.md#updating) |

`:latest` moves to version 2 when 2.0.0 is released. `:1` stays on version 1.

## Test a fix for version 1

`:v1-beta` has the fixes for version 1 before their release, for the host and the agent:

```yaml
image: ghcr.io/chr0nzz/traefik-manager:v1-beta
```

```bash
docker compose pull traefik-manager && docker compose up -d traefik-manager
```

The agent image is `ghcr.io/chr0nzz/traefik-manager-agent:v1-beta`. Take a backup first (**Settings - Backups**), try what failed, tell us in the issue, and go back to `:1` afterwards.

## Report a problem

[Open an issue](https://github.com/chr0nzz/traefik-manager/issues/new/choose) with your version (**Settings - About**), what you did, what happened and the logs from that moment, or [start a discussion](https://github.com/chr0nzz/traefik-manager/discussions) if you are not sure that it is a bug.

## Mobile app

| Platform | Beta |
|---|---|
| iPhone, iPad and Apple silicon Mac | [Join the TestFlight beta](https://testflight.apple.com/join/zjT2P6JN) |

Install the [TestFlight](https://apps.apple.com/app/testflight/id899247664) app, open the link and tap **Accept**. TestFlight updates the app when a new beta build is out. Send feedback from TestFlight or [open an issue](https://github.com/chr0nzz/traefik-manager-mobile/issues).

To leave the beta, install [Traefik Manager from the App Store](https://apps.apple.com/us/app/traefik-manager/id6826725061).
