# From v1 to v2

Version 2 is one Go program, host and agent. Same pages, same API, same ports, folders and variables. You update as always, there are no steps.

Update Traefik Manager first, then the agents. Until 2.0.0 is out, version 2 is the [beta](beta.md), where you also find the [way back](beta.md#back-to-version-1).

## What you will notice

| | |
|---|---|
| Sign in once more | The session cookie is new and encrypted. API keys, the mobile app and agents are not affected |
| The settings are in `manager.json` | Also `agents.json`, `dashboard.json`, `templates.json` and `notifications.json`. The `.yml` files stay as a copy and are not read anymore. Installs that set `SETTINGS_PATH` keep their file, as JSON. Traefik's files stay YAML. See [manager.json](manager-yml.md#format) |
| Comments stay | Comments, anchors and the layout of your Traefik files survive every edit |
| An edit can be refused | When it cannot be made safely. The message names the file, the line and the reason, and nothing is changed |
| Names in use are refused | Also when you switch on a route whose name another route has taken |
| It is smaller | The image is 116 MB instead of 341 MB, and there is no Python in it |

## What you do not have to change

| | |
|---|---|
| Compose files, Unraid templates, Quadlet units | Same image name, ports, folders and variables |
| `command: gunicorn ...`, `GUNICORN_BIND`, `GUNICORN_CMD_ARGS` | Still work. The log says when a line can go |
| `flask reset-password` | Still works. The new name is `traefik-manager reset-password` |
| Linux service | The old unit and the old update steps start version 2, see [Linux](linux.md#from-version-1) |
| `TRUSTED_PROXIES` | An updated install keeps the default of version 1. Only new installs have a [smaller one](env-vars.md#trusted-proxies) |
| Agents 1.x | Work with Traefik Manager 2 |

## What a few have to look at

### Start and image

| You have | In version 2 |
|---|---|
| Your own `gunicorn` config file, in Docker | Read, not run. Traefik Manager does not start when a setting it needs is computed in there, and the log names the line. See [Own start command](docker.md#own-start-command) |
| Your own `gunicorn` config file, in a Linux unit | Does not start. [Change the start line](linux.md#move-an-old-unit-to-the-new-start-line) before you update |
| `WEB_CONCURRENCY`, `GUNICORN_THREADS`, `GUNICORN_TIMEOUT` and the like | No effect, can be removed |
| The `python3 -c "import bcrypt ..."` line for a password hash | Use `traefik-manager hash-password`, see [Reset Password](reset-password.md#method-4-write-a-password-hash-into-manager-json) |
| Scripts that run Python in the container | There is no Python. Use your own image or the [API](api.md) |
| Scripts that change lines of `manager.yml` | Use `manager.json`. The lines look different: `"auth_enabled": false,` instead of `auth_enabled: false` |
| A Docker API that Traefik Manager reaches only through `HTTP_PROXY` | The host does not use the proxy for Docker any more. Agents do |
| Your own `Content-Security-Policy` in the proxy in front | Must allow what [Traefik Manager needs](security.md#what-the-browser-may-load) |
| No way from the container to `cdn.jsdelivr.net` | App icons are fetched by Traefik Manager, not by the browser. Without it, two letters are shown |
| A browser older than Chrome 111, Safari 16.4 or Firefox 128 | Update it, the pages need one of these or newer |

### Sign-in

| You have | In version 2 |
|---|---|
| An OIDC provider with an `https` URL that names `http` addresses | Refused. Correct the addresses at the provider, or turn on **Allow unencrypted provider addresses**. See [OIDC](oidc.md#security-notes) |
| **Allowed Emails** and a provider that sends the address and `email_verified` in two different answers | Refused. Send both in the id_token or both in userinfo, or use **Allowed Groups** |
| OIDC as your sign-in | Creating keys and changing sign-in settings asks for a new sign-in (**Sign in again**), good for 5 minutes |
| A damaged settings file | Traefik Manager answers `503` with the reason until the file is repaired. See [Editing by hand](manager-yml.md#editing-by-hand) |

### Agents, git backup, restart

| You have | In version 2 |
|---|---|
| Links in an agent's config folder that lead out of it | Followed when `root` or the agent's user owns the link. Change the owner of the others, see [Links in the config folder](agent.md#links-in-the-config-folder) |
| Extra agent keys that create or delete keys | Use `TMA_API_KEY` for that |
| `DOCKER_TLS_VERIFY` or `DOCKER_CERT_PATH` on an agent | Used now, see [Docker address](agent.md#docker-address) |
| A git backup folder that belongs to another user or that others can write to | Replaced by a new clone with the next push. Commits that were never pushed are lost |
| A git restore on an agent | Files deleted since that commit do not come back. They are named |
| A link or a pipe as `SIGNAL_FILE_PATH` | An error. Use a regular file |

### API clients

| Change | |
|---|---|
| `409` | Unsafe edits and taken names, mostly with `code` and `params` (file, line). See [Edits of config files](api.md#edits-of-config-files) |
| `503` | Another change is being saved, send the request again. Or the settings file cannot be read |
| `400` and `413` | A body that is not an object, a field of the wrong type, a body that is too large |
| `server` | Means the same as `agent_id` in every edit. An unknown agent is a `404` |
| `POST /api/crowdsec/decisions` | Only addresses and ranges. Ranges have the scope `Range` |
| `POST /api/static/config` | Only the Host's file. For an agent use the proxy |

## Still on version 1

This documentation describes version 2. Most of it is also right for version 1.17. The differences:

| Here | In version 1 |
|---|---|
| `traefik-manager reset-password` | `flask reset-password`, same options |
| `traefik-manager hash-password` | `python3 -c "import bcrypt; print(bcrypt.hashpw(b'yourpassword', bcrypt.gensalt()).decode())"` in the image |
| The settings file as JSON | The same settings as YAML: `default_theme: dark` |
| [Linux install](linux.md) | [The page of version 1](https://github.com/chr0nzz/traefik-manager/blob/v1.17.1/docs/linux.md) |
| `TM_BIND` | `GUNICORN_BIND` |

`:latest` is version 1 until 2.0.0 is out. The image tag `:1` stays on version 1 after that.
