# Agent upgrade fixtures

Folders of an agent, made by the real v1 images, one per minor release since the first with an agent. Tests only.

| File | What |
|---|---|
| `generate.py` | Drives `ghcr.io/chr0nzz/traefik-manager-agent:<version>` over HTTP: keys, saves, a raw save, backups, git pushes. Kinds: `folder`, `single` (one config file), `puid` (since 1.15) |
| `fixtures/<version>/<kind>.tar.gz` | `config`, `backups` (keys, `.bak` files, git clone), `traefik` (static config, certificate store) and `remote` (the git repository), with modes and owners |
| `fixtures/<version>/<kind>.json` | Every step with its answer, the keys, file modes and owners |
| `internal/agentrole` `TestUpgradeFromEveryRelease` | CI, no Docker: the v2 agent twice (no file changes), old keys, every backup, git history, then the frozen v1 agent on the same folder |
| `check.py` | The same with real images: v2 in a container, then the image that made the folder. Owners with `PUID`, and `PUID` on a folder of root |
| `live.py` | A v2 host, the v2 agent and Traefik 3.8.3 that watches the agent's folder, then one mounted file: route, middleware, raw save, delete, restore, certificate delete, restart. Then a save every second with 400 routes, while the router count in Traefik and the file are read all the time. `live.py 30 file`: 30 saves, only the mounted file |
| `tmcli/` | The 18 agent cases of the tm CLI (`testdata/golden/ag*`), agent files only, secrets are placeholders |
| `internal/agentrole` `TestEveryAgentOfTheTMCLIStarts` | CI: v1 and v2 with the variables of each case, same answers |
| `tmcli.py` | The same in containers: compose services with v1.17.1, then v2 on the same folders, port, mounts and restart method. The units in a real systemd (podman): v1, then the program replaced and `systemctl restart` as `tm update` does. `--golden <tm CLI>/testdata/golden` checks the copies |
| `lab.py` | Containers on an internal network, removed at the end |

```bash
cd contract/upgrade/agent
~/.venvs/traefik-manager/bin/python generate.py          # all, or versions: 1.17.1
~/.venvs/traefik-manager/bin/python check.py
```

Every value is made up. The keys and the certificate exist only here.

## Seen in v1

| Release | |
|---|---|
| 1.5 | The branch must exist in the repository |
| 1.5, 1.6 | The v2 agent rewrites the address of `origin` in the clone with its first push |
| 1.7 to 1.16 | Use a `.git-askpass.sh` that is already there. The script of v2 works for them (`check.py`) |
