# reach

Outbound HTTP for Go routes, like v1 `core/reachability.py` (`ssrf_ok`, `safe_get`, `failure_reason`) and `core/http_ua.py`.

| Go | v1 |
|---|---|
| `Address`, `Usable`, `HostOf` | The one parser for saved addresses. The host it finds is the host that is checked and the host that is dialled (`TestTheCheckedHostIsTheDialledHost`, 200,000 random addresses) |
| `Blocked` | `ip.is_link_local or is_multicast or is_reserved or is_unspecified` (Python 3.14 `ipaddress`, IPv4-mapped read as IPv4, `::1` is reserved) |
| `SSRFOK` | `ssrf_ok`: every resolved address checked |
| `Client.SafeGet` | `safe_get`: no automatic redirects, 5 hops, scheme and address checked on every hop, same messages |
| `HTTPError` | `raise_for_status` text |
| `FailureReason`, `FailureText` | `failure_reason` texts (`check failure` context) |
| `HTTPGetter` | `http_ua.get`: `traefik-manager/<version>` user agent, connect, TLS and header timeouts from `Request.Timeout` (5 s by default; only 2, 3, 4, 5, 8, 10 and 15 s, others refused with `ErrTimeout` so per-timeout transports stay a fixed set), whole request capped at twice that, `REQUESTS_CA_BUNDLE` or `SSL_CERT_FILE`, proxy from the environment |
| `Prober.Probe` | `probe`: `HEAD`, then `GET` when the server drops `HEAD` or answers 405, 501, 502, 503 or 504; the backend address when the proxy is down or redirects to a sign-in host |
| `Prober.PoolHealth`, `PoolResult` | `pool_health`, `pool_result`: 2 or more servers, 6 at once, no verdict when one is unknown |
| `Prober.Alone`, `CheckTarget`, `Prober.ProbeProxy` | For the background checks: any address `net/url` reads (upper case, `_`, user info), texts as specs for `monitor.json`, `verify_backend=False`. The address that is dialled is still checked |
| `RedirectTargetHost` | `redirect_target_host` |

| `Request.Connect`, `Files`, `MaxBody`, `Total` | `requests` `timeout=(connect, read)`, `cert=`, `verify=<file or folder>` for the CrowdSec LAPI and downloads: whole seconds up to 120, the read timeout counts between bytes, files read again when they change and only for `https`, the 4 clients used last are kept, each request has its own connection (never sent twice) |
| `NewClient(getenv)` | The same client with the proxy and CA settings `getenv` gives instead of the environment of the process. For the agent: `reach.NewClient(a.cfg.Getenv)`. `Default` stays the client of the host |
| `HTTPGetter.Stream` | `get(..., stream=True)` for large downloads: `https` only on every hop, 5 redirects, never with credentials |

| Added in Go | |
|---|---|
| Connections | `GET` and `HEAD` share connections. Every other method has its own: on a used one that the server is just closing the change is lost, and Go does not send it again |
| Names of routes | The route check asks for the whole name (`Request.FullName`, `WithFullName`): a name with a dot never gets a search domain added, so a wildcard there makes no route look up. Names without a dot, backends and every configured address still use the search domains, as Traefik does (`TestAWildcardOfTheSearchDomainMakesNoRouteUp`) |
| Dial-time check | The address actually dialled is checked with `Blocked` (not only the earlier lookup). Connections to the configured proxy are not checked |
| Body cap | 8 MiB, or `Request.MaxBody` |
| Time cap | `Request.Total`; twice the timeout by default, with `Connect` or `Files` the connect plus 4 times the read timeout and at least 60 s |

## Rules in detail

| Case | Rule |
|---|---|
| `inet_aton` forms (`127.1`, `0177.0.0.1`, `0x7f000001`), a backslash, port 0 or above 65535 | Refused |
| Uppercase host, user info, `%`, query, trailing dot, IPv6 zone, unicode host | Read. The user info becomes `Authorization`, never shown in a text or log |
| `Location` outside a strict form (spaces, backslash, fragment, `https:x`) | Refused as not an allowed address |
| Transport errors | `failure_reason` text |

## Tests

| File | |
|---|---|
| `testdata/blocked.json` from `testdata/gen.py` | 12,073 addresses with the Python answer |
| `testdata/walk.json` from `testdata/walk_gen.py` | `ssrf_ok` with a fake DNS table, `urljoin`, `safe_get` walks with scripted answers |
| `testdata/redirect.json` from `testdata/redirect_gen.py` | 11,680 redirect answers: the host v1 sees for each base, code and `Location` |
| `probe_transport_test.go` | Real HTTP: user agent, certificate not checked, `GET` after a refused or dropped `HEAD` without reading the body, no redirects followed, blocked address at dial time, stops with the request, 6 servers at once |
| `custom_test.go` | Real TLS: client certificate, own CA, replaced files, client cap, timeout between bytes, streaming redirects |
| `proxy_test.go` | `ProxyFrom` picks the proxy `net/http` picks, every kind of request goes there, the environment of the process is not read |
| `writes_test.go` | A server that hangs up on every used connection: each change arrives once |
| `transport_test.go` | Dial-time block, no redirects followed, reason and user agent, body cap, error kinds, strict URL form |
