# Reset Password

This page covers all methods for recovering access to Traefik Manager. All of them need shell or file access to the host.

---

## Method 1 - tm CLI (recommended)

If the stack was installed with [tm](tm-cli.md), one command covers every install type. It works out where Traefik Manager keeps its settings, and runs the reset below as the user that owns them.

```bash
tm password reset
```

You are asked for the new password twice, hidden, and can log in with it straight away. Add `--disable-otp` if you have also lost your authenticator, `--stdin` to pipe it from a script, or `--random` for a temporary password instead.

Needs Traefik Manager v1.12.0 or newer. On older versions `tm` says so and points you at `--random`.

---

## Method 2 - reset-password command

On [version 1](upgrade-v2.md#still-on-version-1) it is `flask reset-password`, with the same options. That name still works in version 2, in the image and as `venv/bin/flask` on Linux.

### Set your own password

| Option | Use it for |
|---|---|
| `--prompt` | Typing the password yourself. Asked twice, never echoed |
| `--stdin` | Scripts and automation |
| `--password TEXT` | One-off scripted calls. Visible in `ps` output and shell history, so prefer `--stdin` |

Minimum 8 characters, maximum 72 bytes - the bcrypt limit. Accented and non-Latin characters take more than one byte each, so a passphrase can pass 72 bytes at well under 72 characters.

Pass only one of the three. Nothing is written if the password is rejected. All three refuse to run while [`ADMIN_PASSWORD`](env-vars.md#admin-password) is set - change or unset that variable instead.

:::tabs
== Docker
```bash
docker exec -it traefik-manager traefik-manager reset-password --prompt
```

From a script:
```bash
printf '%s' "$NEW_PASSWORD" | docker exec -i traefik-manager traefik-manager reset-password --stdin
```

== Podman
```bash
podman exec -it traefik-manager traefik-manager reset-password --prompt
```

From a script:
```bash
printf '%s' "$NEW_PASSWORD" | podman exec -i traefik-manager traefik-manager reset-password --stdin
```

== Unraid
Open the Unraid dashboard → Docker tab → click the Traefik Manager icon → **Console**, then run:
```bash
traefik-manager reset-password --prompt
```

== umbrelOS
Open a terminal on the Umbrel, over SSH or from **Settings**, **Advanced settings**, **Terminal**, then run:
```bash
sudo docker exec -it tm-traefik-manager_web_1 traefik-manager reset-password --prompt
```

== Linux (native)
Use the `SETTINGS_PATH` of your service: `systemctl cat traefik-manager` shows it. Older installs have `manager.yml`.

```bash
SETTINGS_PATH=/var/lib/traefik-manager/manager.json \
  /opt/traefik-manager/traefik-manager reset-password --prompt
```

From a script:
```bash
printf '%s' "$NEW_PASSWORD" | sudo -u traefik-manager \
  env SETTINGS_PATH=/var/lib/traefik-manager/manager.json \
  /opt/traefik-manager/traefik-manager reset-password --stdin
```
:::

If `manager.json` was missing, empty or cut off, the command says so and asks for a restart: a running Traefik Manager does not take over such a file.

The password is confirmed but not printed back. Log in with it straight away: no forced change screen, and `/setup` stays closed.

::: info Lost your authenticator too?
Two-factor authentication is **preserved** by default. Add `--disable-otp` to any form of the command to reset the password and turn 2FA off in one step, then re-enable it from **Settings → Authentication → Password & 2FA**.

When the 2FA secret can no longer be read, for example after `.otp_key` or `OTP_ENCRYPTION_KEY` was lost, the reset page refuses the temporary password and asks for `--disable-otp`.
:::

### Temporary password

Run the command with no password option. A random password is printed to the terminal, and on your next login you are sent to a forced password-change screen before you reach the dashboard.

:::tabs
== Docker
```bash
docker exec traefik-manager traefik-manager reset-password
```

== Podman
```bash
podman exec traefik-manager traefik-manager reset-password
```

== Unraid
Open the Unraid dashboard → Docker tab → click the Traefik Manager icon → **Console**, then run:
```bash
traefik-manager reset-password
```

== umbrelOS
Open a terminal on the Umbrel, over SSH or from **Settings**, **Advanced settings**, **Terminal**, then run:
```bash
sudo docker exec tm-traefik-manager_web_1 traefik-manager reset-password
```

== Linux (native)
Use the `SETTINGS_PATH` of your service: `systemctl cat traefik-manager` shows it. Older installs have `manager.yml`.

```bash
SETTINGS_PATH=/var/lib/traefik-manager/manager.json \
  /opt/traefik-manager/traefik-manager reset-password
```
:::

::: info Temporary passwords only
This form also sets `"setup_password_reset": true` in `manager.json`, which opens a reset page at `/setup`. The page asks for the temporary password, plus a current code when two-factor is on. Wrong temporary passwords count towards `LOGIN_FAILURE_LIMIT`. The flag clears on any password change and on your next successful sign-in, by password, two-factor or OIDC. With `ADMIN_PASSWORD` set, or local login turned off, the page refuses and clears the flag. `--prompt`, `--stdin` and `--password` never set it.

Every reset signs out all browser sessions.
:::

---

## Method 3 - Manual reset via manager.json

Use this if you cannot exec into the container (e.g. the container won't start).

**1. Delete the `password_hash` line** from `manager.json`.

If two-factor is on and you no longer have the authenticator, also set `"otp_enabled": false`, since sign-in asks for a current code.

A comma too many is no problem. Until the restart nobody can sign in with the old password, and signed-in browsers get the message that `manager.json` cannot be read.

**2. Restart:**

:::tabs
== Docker
```bash
nano /path/to/traefik-manager/config/manager.json
docker compose restart traefik-manager
```

== Podman
```bash
nano /path/to/traefik-manager/config/manager.json
podman restart traefik-manager
```

== Unraid
```bash
nano /mnt/user/appdata/traefik-manager/config/manager.yml
```
Then Docker tab → click the Traefik Manager icon → **Restart**.

== umbrelOS
```bash
sudo nano ~/umbrel/app-data/tm-traefik-manager/data/tm/config/manager.json
sudo docker restart tm-traefik-manager_web_1
```

== Linux (native)
Use the `SETTINGS_PATH` of your service: `systemctl cat traefik-manager` shows it. Older installs have `manager.yml`.

```bash
nano /var/lib/traefik-manager/manager.json
systemctl restart traefik-manager
```
:::

**3. Read the temporary password** from the log: look for `AUTO-GENERATED PASSWORD` (`docker logs traefik-manager`, or `journalctl -u traefik-manager` on Linux). Sign in with it and choose a new password on the next screen. Your settings and routes stay as they were.

::: tip After a repair of manager.json
Check **Settings → Authentication → Password & 2FA** and your other settings, or put back a copy of the whole file.
:::

---

## Method 4 - Write a password hash into manager.json

Use this if you cannot run the CLI at all. The command asks for the password twice and prints only its bcrypt hash, nothing is saved. It refuses a password on the command line. The limits are the ones of [Method 2](#set-your-own-password). The image must be [version 2](upgrade-v2.md#still-on-version-1).

:::tabs
== Docker
```bash
docker run --rm -it ghcr.io/chr0nzz/traefik-manager:latest traefik-manager hash-password
```

From a script:
```bash
printf '%s' "$NEW_PASSWORD" | docker run --rm -i ghcr.io/chr0nzz/traefik-manager:latest traefik-manager hash-password --stdin
```

== Podman
```bash
podman run --rm -it ghcr.io/chr0nzz/traefik-manager:latest traefik-manager hash-password
```

== Unraid
Open a terminal from the Unraid dashboard, then run:
```bash
docker run --rm -it ghcr.io/chr0nzz/traefik-manager:latest traefik-manager hash-password
```

== Linux (native)
Use the `SETTINGS_PATH` of your service: `systemctl cat traefik-manager` shows it. Older installs have `manager.yml`.

```bash
/opt/traefik-manager/traefik-manager hash-password
```
:::

::: info The python3 line from version 1
The image of version 2 has no Python. The old `python3 -c "import bcrypt ..."` line stops with an error that names this command.
:::

Change these lines in `manager.json`:

```json
"password_hash": "$2b$12$...",
"must_change_password": false,
"setup_complete": true,
```

Restart Traefik Manager - no wizard, no forced change, log in immediately with the password you set.

Browsers signed in before the change stay signed in unless you also raise `session_epoch` by one.

See [manager.json reference](manager-yml.md) for all available fields.

---

## Two-factor authentication

### Enable 2FA

1. **Settings → Authentication → Password & 2FA → Enable 2FA**
2. Scan the QR code with your TOTP app (Google Authenticator, Authy, 1Password, etc.)
3. Enter the 6-digit code to confirm - 2FA is now active

### Disable 2FA (while logged in)

**Settings → Authentication → Password & 2FA → Disable 2FA**. Asks for the password and the current code.

### Disable 2FA (locked out)

Use the `--disable-otp` flag with the CLI reset command shown above.
