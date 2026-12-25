# command

The commands of the program. Only `gunicorn` starts Traefik Manager.

| Command | |
|---|---|
| `reset-password` | Options, texts and exit codes of v1's `flask reset-password` |
| `healthcheck` | `GET /` on the address of `TM_BIND`, else `GUNICORN_BIND`, 3 s, exit 1 from status 400 on, like `curl -f`. Asks again over HTTPS when the answer says so |
| Called as `gunicorn` | The old start command: `--bind`, `--graceful-timeout`, `--env`, `--user`, `--group` and the HTTPS files (`internal/launcher/https.go`), from the line, from `GUNICORN_CMD_ARGS` and from the config file. Everything else is ignored |
| `--version` | The version, `setup-assets.sh` compares it |
| Called as `flask` | Knows only `reset-password`, anything else names the new command, exit 2 |

| `reset-password` when | |
|---|---|
| `manager.yml` cannot be read | Error, nothing written |
| It runs as root | `manager.yml` and new files keep the owner of the program |
| `--prompt` has no terminal | Error that names `--stdin` |
| `manager.yml` was missing, empty or cut off | Two lines that say so and ask for a restart: a running program keeps such a file locked (`internal/gate/README.md`) |
| An option is unknown | No "Did you mean" |

The output has no line of the start, and no first password is made on the way.

## The config file of gunicorn

`gunicornfile.go` reads it, nothing in it runs. `pytokens.go` splits it like Python does.

| | |
|---|---|
| Which file | `--config`, else the one of `GUNICORN_CMD_ARGS`, else `gunicorn.conf.py` in the working directory (never in `--chdir`, like gunicorn). Without a start command `/app/gunicorn.conf.py`, if someone mounted it, and `GUNICORN_CMD_ARGS`: the image of v1 always started gunicorn |
| Counts | A top-level `name = value` with a literal, for the names in `fileNames` |
| Stops the start, exit 2 | One of the names bound in any other way, unless the line or `GUNICORN_CMD_ARGS` has the option. `exec`, `eval`, `modules`, `__globals__` and other names that can set every name, also as a member of anything or in a text. A name that counts written as a text, such as `server.cfg.set('certfile', ...)`, unless it is in a plain value of a name that is ignored. A file that cannot be read or split |
| The shipped file of v1 | `shippedValues`: its `bind` and `graceful_timeout` are what the program does itself. It may be missing at its old path |
| Native | Real gunicorn runs there. An own file hides ours, then `app.py` stops with exit 3 |

| Test data | |
|---|---|
| `testdata/gen.py` | 55 resets of v1 |
| `testdata/genconfig.py` | Over 500 config files and command lines, answered by the gunicorn of the 1.17.1 image. The program has the same values or does not start |
| `testdata/config-answers.txt` | What the program says to each. `TM_WRITE_ANSWERS=1` writes it again |
