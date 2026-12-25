# tlsnames

TLS versions, cipher suites and curves Traefik accepts, and the checks of v1's `core/transport_tls.py`. Used by the route form (`internal/routes`) and the static config system section, and by TLS options.

| Function | v1 |
|---|---|
| `Parse` | `parse`: only the fields that were sent, the first problem wins |
| `Fields.CheckAgainst` | `check_against`: a new minimum against the stored maximum and the other way round |
| `Fields.Each` | `apply`: an empty value removes the field |
| `Invalid.Message` | `_tp_tls_message` |

`testdata/gen.py` (`--check`) writes `vectors.json` from the Python module, including both name lists.
