# recorder

One image for every recording of v1, so an answer never depends on the machine: Python 3.11 and the packages of the released 1.17.1 image with their hashes, Debian packages of one day, a normal user, UTC, no network.

```bash
python -I contract/tools/record.py --check                    # compare all
python -I contract/tools/record.py routesapi settings/gen     # record a package or one generator again
python -I contract/tools/record.py --list
```

Needs Docker. The image is built when it is missing (about 1 minute).

| File | |
|---|---|
| `Dockerfile` | The image. A change of it or of `packages.lock` makes a new one |
| `packages.lock` | Python packages with hashes |
| `generators.txt` | Every generator. A new one goes in here, the run fails for a generator with `--check` that is not listed |

| Rule for a generator | |
|---|---|
| v1 | `import host_v1` and `host_v1.use()`, or `internal/viewtest/harness.py` |
| Machine | No answer that depends on the user, the time zone, `/proc`, the time of a file in the checkout or a proxy |

v1 reads agents and Traefik in parallel threads. A generator that differs in `--check` is asked once more at the end, with nothing beside it, and has to be equal then.
