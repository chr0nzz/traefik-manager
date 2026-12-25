# Native installs

Installs an old version with its own docs, in a throwaway container with real systemd, uses it, and updates it to the current commit (as version 2.0.0). `github.com` is a server in the container with this repository and release files built from it.

```bash
python3 contract/upgrade/native/run.py --tm <released tm for amd64>
```

| Run | |
|---|---|
| By hand from v1.17.1 and v1.10.0 | The unit and steps of the old docs. A missing and a changed download leave v1 running, then update, stop, restart, HUP, reset, back to v1.17.1, forward, unit moved to the new start line |
| HTTPS in the old unit | `--certfile`, `--keyfile`, renewal, health check |
| New install from the docs | The unit in `docs/linux.md` |
| `tm install`, `tm update` | A released `tm` over v1.17.1, and as installer of this version. Only with `--tm` |

After each update: same address, user, environment, file owners, routes and settings, and a sign-in with password and code.

Needs Docker 28 or newer, Go, and access to PyPI and npm. The container is not privileged, it only gets its own writable cgroup. Uses the last commit, not changed files.
