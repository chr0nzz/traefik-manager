# dockerhost

Reads `DOCKER_HOST` and the Docker TLS variables, for the host (`internal/traefikctl`) and the agent (`internal/agentrole`). No host code in here: the agent links it.

## DOCKER_HOST forms

| Form | Host | Agent (`Direct`) |
|---|---|---|
| Unset, `unix://...` | Socket | Same. Any absolute or `@` path |
| `tcp://host:port`, `host:port` | HTTP, or HTTPS when `DOCKER_TLS_VERIFY` or `DOCKER_CERT_PATH` is set | Same, see "Upgrade of an agent" |
| `http://host:port` | Always HTTP | Same |
| `https://host:port` | HTTPS | HTTPS, always checked: system certificates, the bundle and `ca.pem` |
| No port, credentials in the URL | Error, as in v1 | Read, as the v1 agent did |
| `ssh://` | Error that names the forms to use | Error that names the forms to use |
| Other schemes, a query, `..` in the path | Error, as in v1 | Error |

An address nobody can use: "Docker restart failed", no labels, and one log line at the start that names the forms to use.

| TLS | |
|---|---|
| Files | `cert.pem`, `key.pem`, `ca.pem` in `DOCKER_CERT_PATH`, else in `$HOME/.docker`. Read again for every connection. A missing file is an error |
| `DOCKER_TLS_VERIFY` set | Server checked with `ca.pem` |
| Only `DOCKER_CERT_PATH` | Server not checked, like the Docker libraries. With `REQUESTS_CA_BUNDLE` or `CURL_CA_BUNDLE` it is checked with that file, like v1 |
| `https://` without these variables | System certificates, or the bundle |
| Socket | TLS variables are ignored (v1 host: error when `DOCKER_HOST` is unset or a file is missing) |

`dockerproxy:2375` (a name of letters only, no scheme) works, v1 needs a scheme there.

## Upgrade of an agent

An agent of 1.x did not use `DOCKER_TLS_VERIFY` and `DOCKER_CERT_PATH`. One that has them set and reaches a proxy without TLS must go on working.

| `tcp://` or no scheme, one of the variables set | |
|---|---|
| Order | TLS first, for every request |
| Without TLS | Only when the server does not speak TLS: another protocol, a closed connection, no answer in 5 s, a proxy that refuses the tunnel. Or when the certificate files are missing. One log line per start |
| Never without TLS | The server showed a certificate that is refused, asked for a client certificate, or answers 400 to the plain request (what a TLS server does) |
| Never again without TLS | An address that answered over TLS once is kept in `BACKUP_DIR/.docker-tls`. If it stops using TLS: an error, nothing is sent |
| Nothing is sent twice | The plain request is only made when no TLS connection was set up. Once the handshake is done, the address counts as TLS, also when the answer is lost |
| `.docker-tls` | Deleted, or another address: a first contact again. There, but not usable (no permission, link, folder, over 64 KiB, empty, no addresses): counts as "TLS was used", nothing goes without TLS, one log line. The file is not replaced. Host names are compared in lower case |
| TLS only | `DOCKER_HOST=https://...` |

What is left: the very first contact with a server without TLS is not encrypted, also a login in `DOCKER_HOST` (`tcp://user:password@host`). `https://` never goes without TLS.

## Direct (agent)

`OpenDirect` takes every value from the caller and never reads the environment. It sends what the v1 agent sent: `/containers/...` without an API version and without `GET /version`, so allow lists on a socket proxy keep working. `Proxy` is used for TCP only. Redirects are never followed. `Reason` gives the short texts of `reach`.
