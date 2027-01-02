# API Reference

Traefik Manager exposes a REST API used by the web UI and official mobile app.

::: tip Interactive reference
Every TM instance has a built-in API reference with live **Try It** at `/api`, or the **API** button in the top bar. Requests go to your own instance with your session already authenticated.
:::

---

## Authentication

**API key** *(recommended)* - generate a key in **Settings → Authentication → API Keys** and pass it as a header. API keys bypass CSRF checks entirely. Turning sign-in on or off, turning 2FA on, the external auth acknowledgement and saving OIDC need a session.

```
X-Api-Key: your-api-key
```

**Session cookie** - log in via the web UI. The browser session cookie is used automatically.

### When authentication fails

Every `/api/` endpoint except `GET /api/health` and `GET /api/way/{token}` answers an unauthenticated or expired request with **`401`** and a JSON body. It never redirects.

```json
{ "ok": false, "error": "Not authenticated", "auth_required": true }
```

Treat `401` with `auth_required` on any `/api/` path as "log in again", not as an empty result. A `401` without it, under `/api/agents/proxy/`, comes from the agent: it refused its API key. Sessions expire on inactivity (`INACTIVITY_TIMEOUT_MINUTES`, default 120), so a long-lived script on session auth will start getting `401` even though it authenticated earlier. API keys do not expire.

Page routes (everything outside `/api/`) still redirect to `/login` as a browser expects.

### Language of error messages

`error` and `message` texts are for people, so a browser session gets them in the interface language: the saved language setting, else the browser's `Accept-Language`, else English.

Requests authenticated with an API key always get English, whatever the settings or headers say, so scripts and the mobile app see the same text on every instance. Add `?lang=de` (any language the instance ships) to ask for one explicitly.

Branch on the status code and fields such as `ok` and `code`, not on the wording.

### Confirmation

These actions take a confirmation in the JSON body of the same request:

| Action | Endpoint |
|---|---|
| Turn 2FA off | [`POST /api/auth/otp/disable`](#post-api-auth-otp-disable) |
| Set 2FA up again while it is on | [`POST /api/auth/otp/setup`](#post-api-auth-otp-setup) |
| Turn sign-in off | [`POST /api/auth/toggle`](#post-api-auth-toggle) with `"auth_enabled": false` |
| Create an API key | [`POST /api/auth/apikey/generate`](#post-api-auth-apikey-generate) |
| Add an agent | [`POST /api/agents`](#post-api-agents) |
| Remove an agent | [`DELETE /api/agents/{id}`](#delete-api-agents-id) |
| Replace an agent's key | [`POST /api/agents/{id}/rotate-key`](#post-api-agents-id-rotate-key) |
| Create an agent key | `POST /api/agents/proxy/{id}/keys` |
| Change who can sign in with OIDC | [`POST /api/auth/oidc`](#post-api-auth-oidc) when it turns OIDC on or off, or changes the provider, client, secret, allowed emails, groups, groups claim or allow-any while OIDC is on |

| Field | Value |
|---|---|
| `confirm_password` | The admin password (`ADMIN_PASSWORD` when it is set) |
| `confirm_otp` | The current 2FA code, when 2FA is on and `ADMIN_PASSWORD` is not set |

```json
{ "device_name": "My Phone", "confirm_password": "...", "confirm_otp": "123456" }
```

| Caller | Without a confirmation |
|---|---|
| Browser session, password sign-in | Refused |
| Browser session, OIDC sign-in | Accepted within 5 minutes of a sign-in started at `/auth/oidc/login?reauth=1`, which asks the provider for a new login. Or send the password when password sign-in is on |
| API key | Refused. With password sign-in off it cannot confirm (`confirm_unavailable`) |
| Sign-in off | Accepted, nothing to confirm |

Refusals are `403` with `{ "ok": false, "code": "...", "error": "...", "confirm": {...} }`:

| `code` | Meaning |
|---|---|
| `confirm_required` | No confirmation sent |
| `confirm_otp_required` | 2FA is on and `confirm_otp` is missing |
| `confirm_invalid` | Password or code is wrong |
| `confirm_unavailable` | This caller cannot confirm here, for example an API key with password sign-in off |

Wrong confirmations are limited to 5 per minute per address (`429`, `code` `confirm_rate_limited`) and count towards `LOGIN_FAILURE_LIMIT` and `OTP_FAILURE_LIMIT`. Requests without a confirmation are not counted. TM never forwards the two fields to an agent.

[`GET /api/auth/apikey/status`](#get-api-auth-apikey-status) returns the `confirm` object for the caller. It is missing on versions before 1.16.1.

---

## Response format

All `/api/` endpoints return JSON. The form endpoints `POST /save`, `POST /delete/{id}`, `POST /save-middleware` and `POST /delete-middleware/{name}` return JSON only when the request sends `X-Requested-With: fetch`; otherwise they redirect (302) to the UI.

| Outcome | Shape |
|---|---|
| Success | `{ "ok": true }` or `{ "success": true }` |
| Error | `{ "ok": false, "message": "..." }` or `{ "error": "..." }`, mostly both. Often with a stable `code`, and `params` with the values in the text, such as `file` and `line` |

Common status codes:

| Code  | Meaning                                                                       |
| -------| -------------------------------------------------------------------------------|
| `400` | Invalid or missing parameters                                                 |
| `401` | Not authenticated, or the session expired                                     |
| `403` | CSRF token missing or invalid, a missing or wrong [confirmation](#confirmation), or an API key on an address that needs a session |
| `404` | Object not found                                                              |
| `409` | The change does not fit what is there now, for example a taken name or a config file that cannot be parsed. Nothing was saved |
| `413` | The body is too large, `code` `too_large`: 1 MB for JSON, 500 kB for forms, 16 MB through the agent proxy |
| `429` | Rate limit exceeded                                                           |
| `502` | An upstream (Traefik, an agent, CrowdSec, a remote repo) could not be reached |
| `503` | Busy or not ready. `code` `edit_busy`: another change is being saved, and `try_again`: send the request again. `settings_unreadable`: [`manager.json` cannot be read](manager-yml.md#editing-while-traefik-manager-runs), the text says why. API keys get `401` then, because the keys are in that file |

A request that cannot be read (JSON that is not an object, `NaN`, a field of the wrong type, a form that is cut off) answers `400` with `code` `bad_request` and what is wrong. An agent that is down or answers something else gives `502` with `code` `agent_unreachable`. Nothing is written in both cases.

State-changing endpoints (POST / PUT / DELETE / PATCH) require an `X-CSRF-Token` header when using session auth. API key requests skip this.

## Caching

Responses are sent with `Cache-Control: no-store, no-cache, must-revalidate` by default. Two things keep their own caching: anything under `/static/`, and any endpoint that sets the header itself - `GET /api/dashboard/icon/<slug>` serves icons with `max-age=86400`.

---

## Edits of config files

These rules hold for every request that changes a dynamic or static config file, on the Host and on agents.

| | |
|---|---|
| Comments, anchors, templates | Kept. In a file with anchors, merge keys, tags or comments at the edited entry, only the lines that change are written |
| `409` | The edit is not safe, or something it needs is not there. `message` or `error` says why, mostly with file and line, and often with a `code` and `params`. Nothing is written |
| `400` with `curve_no_field` | `curvePreferences` was added to a servers transport, and this server's Traefik would not read the file any more. Nothing is written |
| `400` with `curve_not_accepted` or `curve_none_accepted` | A name was added to `curvePreferences` that this server's Traefik does not accept. `params` has `names`, `version` and `accepted`. Nothing is written |
| `200` with `warnings` | Saved, with something to check: a list of texts. For example the Traefik version is not known, so new names in `curvePreferences` were not checked |
| `409` with `raw_file_changed` | The file changed on disk during the edit. Send it again |
| `503` | Another change is being saved. Nothing is written, send it again |
| `agent_id` or `server` | Both name the agent of an edit, in the body or the URL. Two different names: `400`. An unknown one: `404`, the Host is never changed instead. Raw saves and `POST /api/static/config` only edit the Host and answer `400` |

A refusal with its place in the file:

```json
{
  "ok": false,
  "code": "raw_duplicate_key",
  "error": "dynamic.yml cannot be edited here: api is there twice, on line 3 and on line 6. Remove one of them.",
  "message": "dynamic.yml cannot be edited here: api is there twice, on line 3 and on line 6. Remove one of them.",
  "params": { "file": "dynamic.yml", "name": "api", "first": 3, "line": 6 }
}
```

## Routes & Middlewares

### `GET /api/routes`

All managed routes and middlewares from every loaded config file.

**Response**

```json
{
  "apps": [ /* Route[] */ ],
  "middlewares": [ /* Middleware[] */ ],
  "configErrors": [ { "file": "dynamic.yml", "error": "line 5: a key was expected" } ],
  "services": { "http": ["app-service"], "tcp": [], "udp": [] }
}
```

`services` lists the service names defined in the config files, per protocol - what `serviceRef` accepts.

`configErrors` lists problems in the config files. Routes from the other files are still returned.

| Problem | `error` | From that file |
|---|---|---|
| YAML does not parse, characters that are not allowed | `line <n>: <reason>` | Nothing |
| Duplicate key | `while constructing a mapping` | Everything, read with the first value of each key |
| `http`, `tcp`, `udp`, `tls` or a section in them (`routers`, `services`, ...) is not a map | `<section> is not a map, so it is not shown` | Everything except that section |
| The file is not a map | `The file is not a map of sections, so nothing in it is shown` | Nothing |
| The file cannot be read | `Could not read this file` | Nothing |

When multiple config files are loaded, route `id` is prefixed as `configFile::name`. Strip the prefix before using the name as a YAML key.

**Route object**

| Field | Type | Description |
|---|---|---|
| `id` | string | Unique identifier |
| `name` | string | Router name |
| `service_name` | string | Service the router points at, as written (may be `svc@docker`) |
| `enabled` | boolean | |
| `protocol` | string | `http`, `tcp`, or `udp` |
| `rule` | string | Traefik rule expression |
| `entryPoints` | string[] | Router entrypoints |
| `target` | string | First backend. Kept for backwards compatibility; same as `servers[0]` |
| `servers` | string[] | All backends. URLs for HTTP, `host:port` for TCP and UDP |
| `sticky` | object | `loadBalancer.sticky.cookie`, or `{}` when off. HTTP only |
| `stickyEnabled` | boolean | Whether a sticky block is present. HTTP only |
| `healthCheck` | object | `loadBalancer.healthCheck`, or `{}` when unset. HTTP only |
| `priority` | integer \| null | Router priority, `null` when unset. HTTP and TCP only |
| `middlewares` | string[] | Applied middleware names |
| `tls` | boolean \| object \| null | Boolean for HTTP and UDP. For TCP it is the router's `tls` mapping (e.g. `{"passthrough": true}`), or `null` when TLS is not set |
| `certResolver` | string | ACME resolver name, or empty for external certs |
| `configFile` | string | Source config file |
| `provider` | string | `file` for managed routes, otherwise the Traefik provider it was discovered from |

HTTP routes also carry `passHostHeader`, `tlsDomains`, `tlsOptionsProfile`, `insecureSkipVerify`, `serverName`, `streaming`, `serviceType`, and the transport TLS fields `stMinVersion`, `stMaxVersion`, `stCipherSuites` and `stCurvePreferences` (lists for the last two).

TCP routes also carry `tcpTransport` (the linked serversTransport name, empty when none), `tcpDialTimeout`, `tcpDialKeepAlive`, `tcpTerminationDelay`, `tcpProxyProtocol` (`1`, `2` or empty), `tcpBackendTls`, `tcpBackendServerName`, `tcpInsecureSkipVerify`, `tcpPeerCertSans`, `tcpStMinVersion`, `tcpStMaxVersion`, `tcpStCipherSuites`, `tcpStCurvePreferences` (lists for the SANs, ciphers and curves) and `tcpTransportFiles` (`true` when the transport has `certificates`, `rootCAs` or `spiffe`).

Disabled routes return the same fields, read from the saved configuration.

A route whose service is composite additionally carries `compositeChildren` - one
`{name, url, weight, percent}` per backend, with `url` filled only for children Traefik Manager
generated - and `serviceOwned`, true when Traefik Manager manages the service so the route form can
edit it. For a composite, `passHostHeader` and friends are read from the first generated child.

---

### `GET /api/routes/all`

Same shape as `GET /api/routes`, and nothing is filtered out: routes from other Traefik providers (Docker, Kubernetes, and the rest) are enriched from the live Traefik API, and Traefik's own `@internal` routers are included.

Use this for everything Traefik is serving, and `/api/routes` for only what this instance manages in its own config files.

---

### `POST /save`

Create or update a route. Accepts `application/x-www-form-urlencoded`.

| Field | Type | Description |
|---|---|---|
| `serviceName` | string | Route name. Required |
| `protocol` | string | `http`, `tcp`, or `udp` (default: `http`) |
| `subdomain` | string | Hostname. A value containing a dot is used as-is; a bare label is combined with the configured domain(s). Becomes `Host()` for HTTP and `HostSNI()` for TCP |
| `domains` | string | Repeatable. Domains used to build the rule. Defaults to the first configured domain |
| `httpRule` / `tcpRule` | string | Raw Traefik rule expression. Overrides `subdomain` |
| `targetIp` | string | Backend host, repeated per protocol - see below. Ignored when the matching `backendsJson*` field is sent |
| `targetPort` | string | Backend port, repeated per protocol |
| `serviceRef` | string | Reference an existing service instead of creating `<name>-service`. Writes only the router; target and load-balancing fields are ignored. A bare name must exist in the file config for that protocol (400 otherwise); a provider-qualified name (`svc@docker`) is written verbatim |
| `detachServiceRef` | string | `true` on an edit: a router pointing at another provider's service (`svc@docker`) gets its own `<name>-service` from the posted backends. Ignored when `serviceRef` is sent and for file services |
| `backendsJsonHttp` | string (JSON) | HTTP service definition - see [Multiple backends](#multiple-backends) below |
| `backendsJsonTcp` | string (JSON) | TCP service definition |
| `backendsJsonUdp` | string (JSON) | UDP service definition |
| `entryPoints` | string | Comma-separated, repeated per protocol. HTTP defaults to `https`. UDP uses `udpEntryPoint` instead |
| `middlewares` | string | Comma-separated middleware names. HTTP only; TCP uses `middlewaresTcp` |
| `scheme` | string | `http` or `https` (default: `http`). HTTP only |
| `passHostHeader` | boolean | Send `true` to keep the host header. Omitting the field writes `passHostHeader: false` into the service |
| `insecureSkipVerify` | boolean | `true` writes a `<serviceName>-transport` serversTransport that skips backend certificate checks |
| `backendServerName` | string | Hostname written as `serverName` on the `<serviceName>-transport` serversTransport (SNI sent to the backend). An empty value removes it; omitting the field leaves it unchanged. HTTP only |
| `routerReadTimeout` / `routerWriteTimeout` | string | `respondingTimeouts` of the router (Traefik 3.8+), e.g. `30s`. An empty value removes it; omitting both fields leaves them unchanged. The read timeout must not be longer than the write timeout. HTTP only |
| `backendReadTimeout` / `backendWriteTimeout` | string | `readTimeout` and `writeTimeout` under `forwardingTimeouts` on the `<serviceName>-transport` serversTransport (Traefik 3.8+). Empty removes it; omitting both leaves them unchanged. HTTP only |
| `peerCertSans` | string | Newline-separated names the backend certificate must carry, written as `peerCertSANs` on the same transport (Traefik 3.8+). A value with a colon is a `URI`, anything else a `DNSName`. Empty removes it; omitting it leaves it unchanged. HTTP only |
| `stMinVersion` / `stMaxVersion` | string | `minVersion` / `maxVersion` on the same transport (Traefik 3.7+): `VersionTLS10` to `VersionTLS13`. The minimum must not be above the maximum. Empty removes it; omitting it leaves it unchanged. HTTP only |
| `stCipherSuites` | string | Newline-separated `cipherSuites` on the same transport (Traefik 3.7+). Names as in Traefik's TLS options. Duplicates are dropped, unknown names refused. Empty removes it; omitting it leaves it unchanged. HTTP only |
| `stCurvePreferences` | string | Newline-separated `curvePreferences` on the same transport (Traefik 3.7.22+ or 3.8.2+), e.g. `X25519MLKEM768`. Duplicates are dropped, unknown names refused. Empty removes it; omitting it leaves it unchanged. HTTP only |
| `certResolver` | string | ACME resolver name, repeated per protocol. Use `none` to write `tls: {}` with no resolver (external certs), or `__disabled__` to write no `tls` block at all. On TCP `useTls` decides that, so `__disabled__` there means `none` |
| `tcpBackendTls` | string | TCP only. `true` writes a `tls` block on the `<serviceName>-transport` serversTransport under `tcp`, `false` removes it but keeps `certificates`, `rootCAs` and `spiffe`. Omitting it leaves TLS unchanged. Refused together with `tlsPassthrough` |
| `tcpBackendServerName` / `tcpInsecureSkipVerify` / `tcpPeerCertSans` | string | TCP only, read when `tcpBackendTls` is `true`: `tls.serverName`, `tls.insecureSkipVerify` and newline-separated `tls.peerCertSANs` (a value with a colon is a `URI`, anything else a `DNSName`) |
| `tcpStMinVersion` / `tcpStMaxVersion` / `tcpStCipherSuites` / `tcpStCurvePreferences` | string | TCP only, read when `tcpBackendTls` is `true`. Same values and rules as the HTTP `st*` fields, written under the transport's `tls` |
| `tcpDialTimeout` / `tcpDialKeepAlive` / `tcpTerminationDelay` | string | TCP only. Durations on the same transport, e.g. `30s`. `tcpTerminationDelay` also takes a negative value for no deadline. Empty removes it; omitting all three leaves them unchanged |
| `tcpProxyProtocol` | string | TCP only. `1` or `2` writes `proxyProtocol.version`, empty removes it, omitting it leaves it unchanged |
| `useTls` / `tlsPassthrough` | boolean | TCP only. `tlsPassthrough` wins and writes `tls: {passthrough: true}`. Editing a route with `useTls` keeps its `tls.domains` and `tls.options` |
| `tlsWildcardMain` | string | Main domain for `tls.domains` (e.g. `example.com`). Use with DNS challenge resolvers for wildcard certs. On an edit it replaces the first entry and keeps the others; leaving it empty removes `tls.domains` |
| `tlsWildcardSans` | string | Newline-separated SANs for `tls.domains` (e.g. `*.example.com`) |
| `tlsOptionsProfile` | string | `tls.options` profile name to attach to the router. HTTP only. Empty removes it. When it is not sent, a route keeps the profile `compatible` or `tm-compatible` |
| `configFile` | string | Target config file (multi-config only) |
| `agent_id` | string | Write to this agent instead of the Host. An unknown id is a `404`, nothing is written |
| `isEdit` | boolean | `true` when updating an existing route |
| `originalId` | string | Original route ID when renaming. A new or renamed route whose name another route of the same protocol already uses on that server gets `409` |
| `originalProtocol` | string | `http`, `tcp` or `udp`: the type the edited route has now. Send it on every edit, see [Routes that share a name](#routes-that-share-a-name) |
| `originalConfigFile` | string | The file the edited route is in now, as `configFile` in the route list. `configFile` is the file to save it in. Send both on every edit |
| `cloneOf` | string | ID of the route a new one is cloned from, on the same server. Copies the TLS settings the form does not show: the other `tls.domains` entries on HTTP, `tls.domains` and `tls.options` on TCP. Ignored on an edit |
| `cloneOfFile` | string | Config file of the `cloneOf` route, used when its ID has no `file::` prefix. Without either, the target file is searched first, then the others |

`backendsJsonHttp` may also carry `children` and `compositeType` to make the route's service a
`weighted`, `mirroring` or `failover` composite - see the [OpenAPI spec](#openapi-spec) for the row
shape. The key only takes effect when present, so older clients cannot flatten a composite, and
`"children": []` reverts to a plain `loadBalancer`.

#### Multiple backends

A service can point at several servers. Send the `backendsJson*` field matching the protocol; it takes precedence over `targetIp`/`targetPort`, which stay supported for single-backend clients.

```json
{
  "servers": [
    { "scheme": "http", "host": "192.168.1.10", "port": "8080" },
    { "scheme": "http", "host": "192.168.1.11", "port": "8080" }
  ],
  "sticky":      { "enabled": true, "cookieName": "tm_sticky", "secure": true, "httpOnly": true },
  "healthCheck": { "enabled": true, "path": "/health", "interval": "10s", "timeout": "3s" },
  "priority": 10
}
```

- A `host` already starting with `http://` or `https://` is used verbatim; otherwise `scheme://host:port` is built.
- Rows with an empty `host` are skipped. Invalid JSON falls back to `targetIp`/`targetPort` rather than failing the save.
- `healthCheck` needs a `path`; without one the whole block is dropped. `interval` and `timeout` take a Go duration of one unit (`10s`, `1m`, `500ms`); a bare number is read as seconds, anything else is dropped.
- A `priority` of `0` is treated as unset.
- `sticky`, `healthCheck`, and `priority` apply to HTTP. TCP accepts `servers` and `priority`; UDP accepts `servers` only.
- `targetIp`, `targetPort`, `certResolver` and `entryPoints` are repeated fields indexed by protocol - index 0 for HTTP, 1 for TCP, 2 for UDP - so a TCP save must send two `targetIp` values (the first may be empty). `certResolver` and `entryPoints` only use indexes 0 and 1.
- For TCP and UDP you may instead send the joined `host:port` form in `targetIp` at that index and leave `targetPort` empty.

::: warning Sending `backendsJson*` replaces the whole service
A save whose `backendsJson*` yields at least one valid server row is authoritative: `servers` is replaced outright, and `sticky` or `healthCheck` absent from the payload are **deleted**. A client that edits backends must read the route first and echo `sticky`, `healthCheck` and `priority` back, or it will silently drop them. Omit `backendsJson*` to get the merge behaviour below instead.
:::

::: tip Editing from a single-backend client
A save that omits `backendsJson*` on an edit replaces only the **first** backend. Further backends, plus `sticky`, `healthCheck` and `priority`, are preserved, so the mobile app and older cached pages cannot wipe a multi-backend route.

The same protection covers shared services: an edit that omits `serviceRef` on a router pointing at a shared or cross-provider service keeps the reference and ignores the posted target fields, unless `detachServiceRef=true` is sent for a cross-provider service.
:::

---

### Routes that share a name

Routes of different types, and routes in different files, can have the same ID. These fields name the one that is meant. Take both values from the route list: `protocol` and `configFile`. Leave `configFile` out when the list has none.

| Call | Type | File |
|---|---|---|
| `POST /save` with `isEdit` | `originalProtocol` (form) | `originalConfigFile` (form) |
| `POST /delete/{route_id}` | `protocol` (form) | `configFile` (form) |
| `POST /api/routes/{route_id}/toggle` | `protocol` (JSON) | `configFile` (JSON) |
| `GET /api/routes/{route_id}/raw` | `protocol` (query) | `configFile` (query) |
| `POST /api/routes/{route_id}/raw` | `protocol` (JSON) | `configFile` (JSON) |

The raw calls take the same fields through `/api/agents/proxy/{agent_id}/routes/{route_id}/raw`. A type that is not `http`, `tcp` or `udp` counts as not sent. A server that knows the file fields names `originalConfigFile` in `/openapi.yaml`.

| Answer | When |
|---|---|
| `404` | The type is sent and no route with this ID has it |
| `409`, `code` `route_type_needed` | The type is not sent and several routes have this ID, live or disabled. A delete and switching off always need it then. Three calls still work: an edit whose `protocol` is the type of one of them, a raw read, which shows the first, and a raw save that keeps that first route under its name. The order is `http`, `tcp`, `udp`. A raw save through an agent that does not know the field yet always needs it |
| `409`, `code` `route_type_unsupported` | The raw YAML of a name with several types on an agent that does not know the type field yet. Update the agent. Every other action works |
| `409` `A service named 'x' already exists` | `POST /save` moves the route to a file, or an older app changes its type, and another route there already uses a service with that name |

`POST /save` also answers `409` when the route would move into a file that already has another route with that name and type, live or disabled.

| Which file | Rule for every route call, on the Host and on agents |
|---|---|
| ID with a file (`other.yml::web`) | Only that file, never another one |
| File sent | Only that file. `404` when the route is not there, or when the ID names another file (`409` `raw_file_unlisted` for a raw save on the Host) |
| No file sent, ID without a file | The one file that has the route. None has it: `404`. A `configFile` in `POST /save` is only the file to save in |
| Several files have it | `409`, `code` `route_file_needed`. Send the file field above, or the file in the ID |
| The file is not there | `404` (`409` `raw_file_unlisted` for a raw save on the Host) |
| A file of `CONFIG_PATHS` that is not on disk yet | The same. A raw save without `protocol` creates it |
| The file cannot be read | `409` |
| The Host has one config file, not a folder, and it got a new name | The old name still works. The same for an agent from 1.17.0 on. An older agent does not say that it has only one file: `404` |
| Two config files with one name in different folders | The one that has the route. Both have it: `409`. A delete and an edit take the full path as `configFile` |
| `configFile` of an edit that cannot be used | `409` |

Switching a disabled route on when its own file is gone: a folder gets the file back with this route. With `CONFIG_PATHS` the route goes into the first config file. `409` when a live route has its name and type. When only one config file is left, the list shows that file for such a route, and sending it switches the route on in it.

With `originalProtocol`, another `protocol` changes the type: the old route goes and the new one appears. `409` when a route of the new type already has the name.

---

### `POST /delete/{route_id}`

Delete a route by ID. Accepts `application/x-www-form-urlencoded`. Removes the router and, unless another router still uses it, its service. `404` when no config file and no disabled-route record holds that router. A disabled route is only deleted on its own server. One with a type that is not `http`, `tcp` or `udp` counts as another type: delete it with `enabled=false`.

| Param | Description |
|---|---|
| `route_id` | Route ID (path) |
| `configFile` | Config file basename (body, multi-config only). Without it the file in `route_id` counts. Only this file and its disabled routes are looked at |
| `protocol` | `http`, `tcp` or `udp`: only delete a route of this protocol (body). Needed when several routes have this ID, else the delete answers `409` and nothing is deleted |
| `enabled` | `true` deletes only the live route, `false` only the saved copy of a disabled route (body). `404` when that one does not exist |
| `agent_id` | Delete on this agent instead of the Host (body). An unknown id is a `404`, nothing is deleted |

---

### `POST /api/routes/{route_id}/toggle`

Enable or disable a route without deleting it. Config is preserved in `manager.json`. Pass `agent_id` to toggle a route on an agent. An unknown id is a `404`, nothing is changed.

```json
{ "enable": true, "agent_id": "", "protocol": "http" }
```

`409` when a disabled route with the same id is saved: switching this one off would replace its settings. `message` names both. Delete or rename the disabled one first.

`409` when switching a route on and a live route of the same protocol already has its name, in any config file of that server. `message` names the file. Nothing is changed. The same while a config file cannot be read (`code` `raw_name_unchecked`), because the name may be in it.

---

### `GET /api/routes/{route_id}/raw`

The YAML for one route and its service, as stored, with their comments. `route_id` is either the router name or `file.yml::router` on a multi-file install. Go template expressions are preserved rather than being expanded.

```json
{ "raw": "http:\n  routers:\n    my-app:\n      ...", "configFile": "dynamic.yml", "proto": "http",
  "origins": {}, "fingerprints": { "dynamic.yml": "..." }, "warnings": [] }
```

`origins` names the file of every definition that comes from another one, `warnings` the definitions that point at something missing. Send `fingerprints` back on save: a file that changed since then refuses the save.

`404` if no config file contains that router. `409` if the file cannot be edited: `error` says why and on which line.

---

### `POST /api/routes/{route_id}/raw`

Replace that route's YAML. A backup is taken first, and Go templates in your content are preserved.

```json
{ "content": "http:\n  routers:\n    my-app:\n      rule: Host(`app.example.com`)" }
```

Comments, anchors and tags are kept, and the rest of the file is not changed by an edit next to them.

| Status | When |
|---|---|
| `400` | Empty content or invalid YAML |
| `404` | The route cannot be located |
| `409` | The save needs a confirmation, or was refused. Nothing is written |

`needsConfirm` with `sharedChanges` lists changed middlewares, services, transports and TLS profiles that are in another file, or in the same file and used by other routes. A route counts when it uses the definition through a chain, a weighted service, an error page, an entry point or the TLS profile `default`, and when it is disabled. `usedBy` has the number and the first three names. Send the content again with `applyShared: true` to save them.

A refusal that names a place in the file has a `code` and `params` next to `error`:

```json
{
  "ok": false,
  "error": "The anchor &r in web is also used on line 5 of dynamic.yml. Saving would change or break that place too. Edit the file itself.",
  "code": "raw_anchor_used",
  "params": { "anchor": "r", "name": "web", "file": "dynamic.yml", "line": 5 }
}
```

Only listed `.yml` and `.yaml` config files can be edited. Content that is not part of a route, such as `tls.certificates`, is refused. A service left out of the content stays when the route still names it or something else uses it. A route name that another route of the same protocol already has, in any config file, is refused.

---

### `GET /api/configs`

List all loaded dynamic config files.

```json
{
  "files": [{ "label": "routes.yml", "path": "/config/routes.yml" }],
  "configDirSet": true
}
```

---

### `POST /save-middleware`

Create or update a middleware. Config is provided as raw YAML. Accepts `application/x-www-form-urlencoded`.

| Field | Description |
|---|---|
| `middlewareName` | Middleware name |
| `middlewareContent` | Raw YAML body |
| `mwProtocol` | `http` (default) or `tcp` |
| `configFile` | Target config file |
| `agent_id` | Write to this agent instead of the Host |
| `isMwEdit` | `true` when updating |
| `originalMwId` | Original ID when renaming |
| `originalMwProtocol` | Original protocol when moving between `http` and `tcp` |

| Answer | When |
|---|---|
| `400` | No name, a name with forbidden characters, content that is not a middleware, or a `configFile` that cannot be used |
| `404` | Unknown `agent_id` |
| `409` | The name is taken, a config file cannot be parsed, the agent cannot read the chosen file, or the protocol changes while something still uses the middleware |

A rename changes the routes, chains and disabled routes that use the middleware, in every file. References to a middleware of another provider (`auth@docker`) stay as they are.

---

### `POST /delete-middleware/{name}`

Delete a middleware by name. Accepts `application/x-www-form-urlencoded`.

| Param | Description |
|---|---|
| `name` | Middleware name (path) |
| `configFile` | Config file basename (body, multi-config only) |
| `agent_id` | Delete on this agent instead of the Host (body) |
| `force` | Remove the middleware from the routes using it, then delete it (body) |
| `mwProtocol` | `http` or `tcp`. Needed when both have a middleware of that name (body) |

Refused with `409` while a router, a chain or a disabled route still references it. That includes routers from other providers
(Docker labels, Kubernetes and so on) that Traefik lists in the middleware's `usedBy`. The response
carries `inUseBy` with the router names (routers from other providers keep their `@provider` suffix)
and `externalUsers` with only those from other providers. Send `force` to remove it from the routers
in the config files and delete it; routers from other providers keep the reference and fail until it
is removed there. When the Traefik API cannot be reached, only the config files are checked.

When `configFile` is sent and another file defines the name too, no route changes: they use the other definition afterwards. The `409` then has `needsConfirm`, `definedIn` with those files, `keptBy` with the routes, chains and entry points that keep the name, and an empty `inUseBy`. Send `force` to delete this one definition.

When routes would lose their sign-in or allow list, the `409` names them under `opens`, with the same as a sentence in `warning`. `mayOpen` names routes that may lose it: the middleware is a plugin, or a chain with a plugin or with a middleware that is not in the config files, for example one of another provider. `entryPoints` names entry points of the static config that use the middleware: take it out there first, with `force` their routes stop working. With `force`, a chain that had only this middleware stays with an empty list (`chain: {middlewares: []}`), and its routes run without it. `404` when no middleware has that name.

---

### `GET /api/routes/health`

The last result of the background route reachability check, per route id. Pass `agent_id` for an agent's routes.

```json
{
  "enabled": true,
  "interval": 300,
  "checked_at": 1757200000,
  "routes": {
    "photos": { "state": "up", "source": "ping", "latency_ms": 42, "status_code": 200, "at": 1757200000 },
    "api":    { "state": "down", "source": "traefik", "servers": { "up": 0, "total": 2 }, "at": 1757200000 },
    "blog":   { "state": "pending", "pending": true, "source": "ping", "status_code": 502, "error": "The proxy answered 502, the backend is not reachable", "at": 1757200000 }
  }
}
```

| Field | Description |
|---|---|
| `state` | `up`, `degraded`, `down`, or `pending` (one failed check, not yet confirmed) |
| `source` | `traefik` when the service has a health check, `ping` when the route was requested |
| `servers` | `up` and `total` from Traefik, `traefik` source only |
| `via_target` | `true` when the proxy answered a gateway error or an auth redirect and the backend answered directly |
| `unverified` | `true` when the proxy redirected to another host and the backend could not be checked from Traefik Manager; `note` says why |
| `at` | Unix time of the observation |

Routes only appear after their first check. `enabled: false` means the check is off in Settings and `routes` is empty.

---

## Traefik

These endpoints proxy read-only data from the Traefik API. They require a valid Traefik API URL in settings.

### `GET /api/traefik/overview`

Router, service, and middleware counts plus Traefik feature flags. Passes through the Traefik dashboard overview object.

---

### `GET /api/traefik/routers`

All routers across HTTP, TCP, and UDP, following Traefik's pagination.

```json
{ "http": [...], "tcp": [...], "udp": [...], "reachable": true, "complete": true }
```

`reachable` is `false` when no protocol could be fetched, which separates an unreachable Traefik from one with no routers. `complete` is `false` when a list is missing or cut.

---

### `GET /api/traefik/services`

All services across HTTP, TCP, and UDP, in the same `{http, tcp, udp, reachable, complete}` shape as
`GET /api/traefik/routers`, plus two lists naming what Traefik Manager manages:

| Field | Meaning |
|---|---|
| `ownedServices` | Composite services Traefik Manager manages, so they can be edited rather than being read only |
| `ownedChildren` | The `<name>-backend-<n>` services it generated. Clients hide these from the list and show them on their parent |

---

### `GET /api/traefik/middlewares`

All middlewares across HTTP and TCP.

```json
{ "http": [...], "tcp": [...] }
```

Returns `502` with `{"error": "Traefik API unreachable"}` if the Traefik API cannot be reached.

---

### `GET /api/traefik/entrypoints`

All configured entrypoints.

```json
[{ "name": "websecure", "address": ":443" }]
```

Returns `502` with `{"error": "Traefik API unreachable"}` if the Traefik API cannot be reached.

---

### `GET /api/traefik/router/{protocol}/{name}`

Details for a specific router. `protocol` is `http`, `tcp`, or `udp`. `name` is URL-encoded.

---

### `GET /api/traefik/version`

Traefik version string and codename.

---

### `GET /api/traefik/ping`

Ping the Traefik API and return latency.

```json
{ "ok": true, "latency_ms": 3 }
```

Returns `503` with `{ "ok": false, "latency_ms": null }` when the ping fails.

---

### `GET /api/traefik/curves`

What the Traefik of a server accepts in `curvePreferences`. The table is in [Post-quantum TLS](post-quantum.md#traefik-versions).

| Query param | Description |
|---|---|
| `server` | Agent id. Omit it for the Host |

```json
{ "ok": true, "known": true, "version": "3.7.16",
  "accepted": ["X25519MLKEM768", "SecP256r1MLKEM768", "SecP384r1MLKEM1024"],
  "strict": ["X25519MLKEM768", "SecP256r1MLKEM768", "SecP384r1MLKEM1024"],
  "classic": ["X25519", "x25519", "CurveP256", "secp256r1"],
  "default": true, "warns": false, "logsCurve": false, "newer": false }
```

| Field | Description |
|---|---|
| `known` | `false` when Traefik cannot be reached or its version is not a release. The lists are then empty and saves are not refused |
| `accepted` | Post-quantum names. The lower case spelling works too |
| `strict` | The names the preset **Post-quantum only** writes |
| `classic` | Other names, accepted by every version |
| `default` | Offers post-quantum without `curvePreferences` |
| `warns` | Logs a warning for profiles that are not post-quantum only |
| `logsCurve` | Writes `TLSCurve` to the JSON access log |
| `newer` | Newer than the last version TM knows. Names that are not in the lists only warn |

`404` for an unknown agent, `502` when the agent address cannot be used.

---

### `GET /api/traefik/plugins`

List plugins defined under `experimental.plugins` in the static config.

```json
{ "plugins": [{ "name": "crowdsec", "moduleName": "github.com/org/repo", "version": "v1.4.5", "settings": null }] }
```

Returns `200` with an `error` string and an empty list when no static config path is configured or the file is missing.

---

### `GET /api/plugins/catalog`

Latest known version per plugin module, as `{ "plugins": { "github.com/org/repo": "vX.Y.Z" } }`. Module paths are lowercased. Fetched from the Traefik plugin catalog and cached for 24 hours; returns an empty map when the catalog is unreachable, and retries after 15 minutes.

---

### `GET /api/traefik/certs`

List TLS certificates from ACME (`acme.json`) and from `tls.certificates` entries in the loaded dynamic config files. ACME entries need an `acme.json` path, from `ACME_JSON_PATH` or Settings; it can be a comma-separated list or a directory.

```json
{ "certs": [ ... ] }
```

| Field | Description |
|---|---|
| `resolver` | ACME resolver name, or `file` for file-provider certificates |
| `main` | Primary domain |
| `sans` | Subject alternative names |
| `not_after` | Expiry timestamp (ISO 8601), `null` if the certificate cannot be parsed |
| `source` | acme.json file the certificate came from (ACME entries) |
| `certFile` | Certificate path (file-provider entries) |

When a store cannot be read, the response also carries an `error` string. Config files that cannot be read are in `configErrors`, as in [`GET /api/routes`](#get-api-routes).

### Restoring a certificate store

`POST /api/restore/<filename>` also accepts an `acme.json` backup, which `GET /api/backups` reports with `kind: certs`. It writes the file back in place, keeps mode `600` and restarts Traefik, and answers `400` when the backup is not a valid store, `403` when the mount is read only or no restart method is set, `429` when the restart limit is reached. `restarted` and `restart_error` tell whether Traefik was restarted. When two stores share a file name, their backups carry the store's folder, for example `a-acme.json.20260914_101010.bak`, and restore into that store. An older backup that matches more than one store answers `409`.

### `GET /api/certs/manage`

Whether this server can remove certificates from `acme.json`. Pass `?server=<agent-id>` for an agent.

| Field | Description |
|---|---|
| `available` | `acme.json` is writable and a restart method is configured |
| `writable` | The mount is read-write |
| `restart_method` | The configured method, empty when there is none |
| `reason` | Why it is not available |
| `paths` | acme.json files that would be edited |

For an agent, `reason` also covers the agent itself:

| Agent answer | `reason` |
|---|---|
| `404` | The agent is too old to manage certificates |
| `401` | The agent refused the API key |
| Other error | The agent's error, or the HTTP status |
| No answer | Cannot reach agent |

### `POST /api/certs/delete`

Remove certificate entries from `acme.json` and restart Traefik. Requires `available` above.

```json
{ "server": "", "certs": [{ "resolver": "letsencrypt", "main": "old.example.com" }] }
```

Answers `{"ok": true, "removed": 1, "backup": "acme.json.20260912_191028.bak", "restarted": true}`. `403` when the mount is read-only or no restart method is set; `404` when nothing matched; `429` when the restart limit is reached (see `POST /api/static/restart`).

### `GET /api/certs/usage`

Which certificates nothing uses, and which were issued by a resolver that no longer exists. Pass `?server=<agent-id>` for an agent; without it the Host is analysed. Repeat `?exclude=<route-id>` to answer as if those routes were already deleted.

```json
{ "certs": [ ... ], "unused_known": true, "why": "", "resolvers_known": true }
```

| Field | Description |
|---|---|
| `certs[].main` | Primary domain, matching `/api/traefik/certs` |
| `certs[].resolver` | ACME resolver name, or `file` |
| `certs[].source` | acme.json file the certificate came from |
| `certs[].expired` | Already past its expiry |
| `certs[].unused` | No router serves a domain it covers. Always `false` when `unused_known` is `false` |
| `certs[].orphaned` | Its resolver is not in the static config. Always `false` when `resolvers_known` is `false` |
| `certs[].why` | Why this certificate could not be judged |
| `unused_known` | Whether unused could be determined at all |
| `why` | Why it could not, when `unused_known` is `false` |
| `resolvers_known` | Whether the static config could be read |

---

### `GET /api/traefik/logs`

Tail Traefik access logs. Requires an access log path, from `ACCESS_LOG_PATH` or Settings.

| Query param | Default | Max |
|---|---|---|
| `lines` | `100` | Largest `log_line_steps` value, at least `1000`, at most `50000` |

`lines` must be a positive whole number, otherwise the request answers `400`. A larger value is lowered to the max. Line data stops at 20 MB; older lines past it are left out. Of one agent three requests run at a time, a further one waits up to 20 seconds and then answers `503`. Large answers (over 1 MB) pass two at a time per agent and four in all.

```json
{ "lines": ["..."] }
```

---

### `GET /api/logs/pq`

Counts the key exchanges in the access log. Same access and same log file as [`GET /api/traefik/logs`](#get-api-traefik-logs). The answer holds no addresses, paths or headers.

| Query param | Description |
|---|---|
| `lines` | Count only the last lines, at most the same number as `GET /api/traefik/logs`. A larger number is lowered. Reads up to 64 MiB or 1 second, then `stopped` says so. Omit it for the whole log |

`400` with `invalid_lines` when `lines` is not a positive whole number. For an agent that cannot count, the host reads its last lines, one request at a time, and keeps the answer for 10 seconds.

```json
{ "ok": true, "known": true, "reason": "", "version": "", "source": "log",
  "whole": true, "stopped": "", "behind": false, "read": 857000, "size": 857000,
  "from": "2026-12-30T08:00:00Z", "to": "2026-12-30T21:14:03Z",
  "lines": 1000, "broken": 0, "notJson": 0, "plain": 120, "unclear": 0,
  "pq": 700, "classic": 180, "other": 0, "without": 0,
  "routers": [ { "router": "web@file", "entryPoint": "websecure", "pq": 700, "classic": 180, "other": 0, "without": 0,
                 "conflicted": 0, "first": "2026-12-30T08:00:00Z", "last": "2026-12-30T21:14:03Z", "lastClassic": "2026-12-30T20:01:44Z" } ],
  "rest": { "pq": 0, "classic": 0, "other": 0, "without": 0 },
  "curves": [ { "name": "X25519MLKEM768", "n": 700, "pq": true, "known": true } ] }
```

| Field | Description |
|---|---|
| `known` | `false` when no request with a key exchange was found. `reason` then says why. Do not show a share |
| `pq`, `classic` | TLS requests by key exchange |
| `other` | TLS requests with a key exchange TM does not know |
| `without` | TLS requests without one: written by an older Traefik, a dropped field, or TLS 1.2 without a key exchange group |
| `plain`, `notJson`, `unclear`, `broken` | Requests without TLS, lines that are not JSON, JSON lines without the TLS fields, lines nobody can read |
| `from`, `to` | Time of the first and last request with a key exchange, without days that have only one. When there is none, of any request. Or `null` |
| `older`, `later` | Lines without a key exchange before and after the first one that has it. Requests to no route and without TLS are left out |
| `stray` | Requests that matched no route: no `RouterName`, status 404 or 421. They are part of the other numbers |
| `left`, `bots` | Requests from the internet that look like scanners, see [What is counted](post-quantum.md#what-is-counted). `bots` is their number. `left` has those that are not `stray` by kind, also per route, day and curve. They are part of the other numbers |
| `search` | Requests of search engines without post-quantum encryption, also per route and day |
| `strayHome` | The part of `stray` that did not come from the internet |
| `days` | The newest 90 days with requests to a route that have a key exchange, in UTC. `first` and `last` are `null` on days with only stray requests |
| `rotated`, `start` | Older files such as `access.log.1` lie next to the log, they are not read. Time of the first line read, of any kind |
| `whole` | The file was read from its start |
| `stopped` | `size` or `time`: the limit that kept older lines out. Else empty |
| `behind` | More new lines than one call reads. The next call goes on |
| `source` | `log`, or `lines` when an older agent sent its last lines |
| `routers` | Up to 500 rows, one per router and entry point, most classic requests first. What does not fit is in `rest` |
| `conflicted` | Requests Traefik logged as `<entry point>-conflicted-<router>`, because two routes of one host use different TLS profiles |
| `curves` | Up to 32 names as Traefik writes them |

| `reason` | |
|---|---|
| `no_path`, `unreadable` | No access log, or it cannot be read |
| `not_json` | The log is not JSON |
| `too_old` | The Traefik in `version` does not log the key exchange |
| `no_field` | TLS requests, but the field is missing |
| `no_requests`, `no_tls` | Nothing to count |

---

### `GET /api/readiness`

Says whether a server could accept only post-quantum encryption without locking anybody out. Reads only. Same access as `GET /api/tls-options`.

| Query param | Description |
|---|---|
| `server` | Agent id. Omit it for the Host |

```json
{ "ok": true, "result": "not_ready",
  "reasons": [ { "code": "classic", "stops": true, "text": "3 requests came without post-quantum encryption. ...", "routers": { "list": ["tv@docker"], "all": 1 } } ],
  "version": { "version": "3.8.3", "known": true, "default": true, "strict": ["X25519MLKEM768"], "logsCurve": true },
  "period": { "from": "...", "to": "...", "days": 10, "requests": 4000, "pq": 3997, "classic": 3, "source": "log" },
  "profiles": [ { "name": "default", "file": "", "state": "default", "routes": { "list": ["web@file"], "all": 1 }, "clientCerts": false, "own": false } ],
  "conflicts": [ { "host": "a.example.com", "entryPoint": "websecure", "routes": [ { "router": "a@file", "profile": "default" } ] } ],
  "classic": [ { "router": "tv@docker", "entryPoint": "websecure", "classic": 3, "requests": 9, "lastClassic": "..." } ],
  "quiet": { "list": [], "all": 0 },
  "hidden": { "tcp": { "list": [], "all": 0 }, "unlogged": { "list": [], "all": 0 }, "passthrough": { "list": [], "all": 0 } },
  "backends": [ { "name": "nas", "kind": "http", "file": "a.yml", "state": "classic" } ],
  "clients": { "checked": "2026-12-30", "list": [ { "name": "curl", "since": "...", "source": "..." } ] },
  "notes": [ { "code": "older", "text": "...", "since": "..." } ],
  "stray": { "requests": 12, "classic": 9 },
  "limits": { "days": 7, "requests": 200, "perRoute": 20 } }
```

| Field | Description |
|---|---|
| `result` | `ready`, `unused_routes` (nothing speaks against it, but the routes in `quiet` were hardly used), `not_ready` or `cannot_tell`. Treat every other value as `cannot_tell` |
| `reasons` | Why it is not ready. `stops`: something is known to break, else something is not known. `text` is in the language of the caller |
| `state` | `strict`, `preferred`, `classic`, `default`, `refused` (this Traefik does not accept it) or `unknown` (not in the config files) |
| `notes` | What the result does not cover. `static`: the static config is not known. `part`: older parts of the log were not read. `bots`: requests from the internet that look like scanners and did not decide, with their number and routes. `bots_before`: how many more an earlier version left out at most. `no_route`: requests that matched no route. `search`: routes search engines would no longer reach. `curve_names`: the saved days do not name the key exchange, so one this Traefik refuses is only seen in the current log. `older`: older lines have no key exchange. `strict`: routes that are post-quantum only already. `entrypoints`: used routes with an entry point nobody used. They do not change the result |
| `period` | `days` counts different days with at least 2 encrypted requests to routes, `from` and `to` are the first and last of them |
| `stray` | Requests that matched no route |
| `quiet` | Encrypted routes with fewer than `limits.perRoute` requests in the log |
| Lists of names | At most 50 names, `all` is the real number |

| `code` | Result |
|---|---|
| `traefik_old`, `classic`, `curve`, `conflict` | `not_ready` |
| `quiet`, when it is the only one | `unused_routes`, or `cannot_tell` when it is more than half of the encrypted routes |
| `version`, `routers`, `no_routes`, `no_names`, `config`, `count`, `count_<reason of GET /api/logs/pq>`, `old_agent`, `filtered`, `behind`, `broken`, `unclear`, `filling`, `no_days`, `short`, `stale`, `few`, `without`, `other`, `hidden` | `cannot_tell` |

`404` for an unknown agent, `502` for one that does not answer.

---

### `GET /api/post-quantum-only`

The state of one server and its sites. Changes nothing.

| Query param | Description |
|---|---|
| `server` | Agent id. Omit it for the Host |
| `hostname`, `port` | The name and port under which you open TM. The host of the request is always used |
| `after` | `1`: only asks Traefik about errors and tries two handshakes. Answers with `after` |
| `mark` | `new` gives a mark. Ask again with that mark from the browser to test |
| `curve` | A used mark: what the access log says about that request. `browser` is `pq`, `classic` or `unknown` |

| Field | Description |
|---|---|
| `state` | `off`, `on`, `changed` (somebody changed what TM wrote) or `by_hand` (strict, but not by TM) |
| `left` | Seconds until TM goes back by itself, `0` when nothing waits for an answer |
| `more` | The longer time was used already |
| `late` | The time is over, and TM could not go back yet |
| `wait` | The sites that accept older devices are ready, nothing is post-quantum only yet |
| `lost`, `lostText` | Answer to `off` and `unkeep`, only when it happened: sites that did not get their own TLS profile back, as `name (profile)`, and the sentence with the reason for each: gone or weaker, route disabled, route missing |
| `tmStays` | The last change was taken back, but TM accepts older devices since then |
| `went` | How the last switch ended: empty, `auto` (nobody confirmed) or `changed` (could not go back completely) |
| `strict`, `open` | Number of sites |
| `rows` | The sites. `state`: `open`, `default` or `strict`. `can`: TM can change it, else see `why` and `label`. `keep`: the switch: what is in place or was chosen, a proposal only before the first choice. `listed`: shown in the first step. `signIn`: a sign-in page, `maySignIn`: perhaps one. `seen`: devices without post-quantum encryption, `ago` in days |
| `tm` | The way to TM: `state` is `open`, `keep` (can be kept open), `blocked` (cannot, see `why`) or `none`. `strict`: TM refuses older devices, or that was chosen before it was turned off. `can`: this can be changed, else see `no` |
| `undo` | Not finished: without `on` TM goes back by itself |
| `profile`, `defined` | The TLS profile for older devices, and whether it exists already. A label may name it only then |
| `reopened` | With `wait`: all sites are open until `on`, or until TM goes back by itself |
| `prove` | Confirming needs a mark from a browser with post-quantum encryption |
| `offer`, `reasons` | Whether it can be switched, and why not |
| `counted` | What the daily counts hold. `names` is `false` while the log leaves the `User-Agent` out |
| `idle` | Seconds until Traefik ends a silent connection |

### `POST /api/post-quantum-only`

Session with CSRF token, or an API key. The order is `look`, `prepare`, `on`, `confirm`.

```json
{ "server": "", "do": "look", "open": ["jellyfin@file"] }
```

| `do` | |
|---|---|
| `look` | What would be written when the sites in `open` accept older devices and all others are post-quantum only. Answers with `opens`, `closes` (names of the sites that change), `merged` (routes that move from `tm-compatible` to `profile`), `instead` (why `profile` is not `compatible`), `changes` and `seen`. Changes nothing |
| `prepare` | Gives the sites in `open` and TM their TLS profile. `next` is `false` when nothing has to become strict afterwards |
| `on` | Tests the sites in `open`, then switches all others. TM goes back after 60 seconds without `confirm` |
| `confirm` | It stays on |
| `more` | 5 more minutes, once |
| `back` | The same devices can connect as before. `409` with `too_late` when somebody confirmed already |
| `off` | Turns it off, the sites keep their profile |
| `unkeep` | Removes the TLS profile TM gave to the routes, only while it is off |

| Field | Description |
|---|---|
| `open` | Ids from `rows`, for `look`, `prepare` and `on` |
| `seen` | From `look`, for `prepare` and `on` |
| `lockout` | `true`: for `on` when TM cannot be kept open |
| `tmStrict` | `true`: TM refuses older devices too, for `look`, `prepare` and `on`. Without it TM accepts older devices. `on` then needs `mark` |
| `anyway` | `true`: for `on`, skips the test of the sites |
| `mark` | For `confirm` when `prove` is `true`: a mark this browser used |
| `force` | `true`: for `off` from `changed` or `by_hand` |

| `409` code | |
|---|---|
| `not_seen`, `changed_since` | Look first, or look again |
| `test_failed` | Nothing is strict. `failed` lists the sites with `name`, `host`, `result` and `text` |
| `waiting` | A switch waits for its answer, confirm or go back first |
| `too_late` | The time is over, or somebody answered already |
| `not_proven`, `needs_lockout`, `needs_confirm`, `still_on` | A confirmation or a step before is missing |
| `tm_open`, `link` | TM cannot become strict: see the text, or it would lose the agent |
| `version`, `traefik_old`, `routers`, `providers`, `no_file_provider`, `other_provider`, `no_proof`, `two_files`, `unreadable`, `no_file`, `not_safe`, `own_route`, `raw_...` | Not possible, nothing was changed |

While the way to TM is kept open, every call that saves a route or a TLS profile can answer `409` with `way_closed` when the save would close it. It carries a text in `warnings` when TM added the profile, when an agent saved it and TM could not put it right, or when the routes of Traefik or the files of the agent could not be read.

### `GET /api/way/{token}`

No authentication. Used by TM to test its own address: `{"way": "..."}` with a value only this TM can compute for the token. The token has 32 hex characters, anything else gets `404`.

---

### `GET /api/diagnostics/client-ip`

Read-only diagnostic for the current request: the client Traefik Manager sees behind its trusted proxies, the raw socket peer, the forwarding headers as received, the trusted proxy hop count (`PROXY_FIX_HOPS`), whether the peer is in [`TRUSTED_PROXIES`](env-vars.md#trusted-proxies), and a scope class (`public`, `private`, `cgnat`, `loopback`, `link-local` or `unknown`) per observed IP.

```json
{
  "effective_ip": "203.0.113.5",
  "effective_class": "public",
  "socket_peer": "172.20.0.1",
  "socket_peer_class": "private",
  "headers": {
    "X-Forwarded-For": "203.0.113.5",
    "X-Real-IP": "",
    "CF-Connecting-IP": "",
    "X-Forwarded-Proto": "https",
    "X-Forwarded-Host": "example.com"
  },
  "forwarded_for_chain": ["203.0.113.5"],
  "proxy_hops": 1,
  "proxy_trusted": true,
  "trusted_proxies": ["127.0.0.0/8", "::1/128", "172.16.0.0/12"],
  "classes": { "203.0.113.5": "public", "172.20.0.1": "private" }
}
```

---

## Dashboard

### `GET /api/dashboard/config`

Get saved dashboard configuration - custom groups and per-route icon, name, link and hidden overrides.

Pass `?server=<agent-id>` to read an agent's configuration. Without it you get the Host's. Each server keeps its own groups and overrides.

```json
{
  "custom_groups": [{ "name": "Media" }],
  "route_overrides": {
    "dynamic.yml::jellyfin": {
      "display_name": "Jellyfin",
      "icon_type": "slug",
      "icon_slug": "jellyfin",
      "icon_url": "",
      "group": "Media",
      "url": "https://jellyfin.example.com",
      "hidden": false,
      "link_disabled": false
    }
  },
  "tm_route_name": "traefik-manager"
}
```

Keys of `route_overrides` are route ids (`<config-file>::<router-name>`, or just the router name on a single-file install). `tm_route_name` is read-only and names the router that points at Traefik Manager itself, so a client can give it TM's own icon.

---

### `POST /api/dashboard/config`

Save dashboard configuration. Replaces that server's section of `dashboard.json`, leaving the other servers untouched. `409` when the stored file can neither be read nor kept aside.

Pass `?server=<agent-id>`, or a `server` key in the body, to write an agent's configuration. Without it the Host's is written.

```json
{
  "custom_groups": [{ "name": "Media" }],
  "route_overrides": {
    "plex": { "display_name": "Plex", "icon_type": "slug", "icon_slug": "plex", "group": "Media",
              "url": "https://plex.example.com", "link_disabled": false }
  }
}
```

`icon_type` is `auto`, `slug`, or `url`. `url` overrides the URL the dashboard card opens and must start with `http://` or `https://` - anything else is dropped on save. `link_disabled: true` makes the card non-clickable.

`group_order` is a list of section names in their order. Without the key the saved order stays, an empty list removes it.

---

### `GET /api/dashboard/icon/{slug}`

Serve a cached app icon by slug (e.g. `plex`, `grafana`). On a cache miss it fetches the [selfh.st](https://selfh.st/icons/) icon set from jsDelivr and stores the PNG on disk, with `Cache-Control: max-age=86400`.

Misses are cached too: a slug with no icon returns `404` at once for 7 days, then it is looked up again. When jsDelivr cannot be reached, it is not asked again for a minute. The pages of Traefik Manager use this route for every icon. Prefer this over the CDN directly - a client hitting the CDN itself makes one request per route on every render and loses the negative cache.

The slug is lowercased and stripped to `a-z0-9-`; anything else returns `404`.

#### Resolving a route's icon

The dashboard resolves icons client-side. To match it:

1. `icon_type: "url"` - use `icon_url` as-is.
2. `icon_type: "slug"` - use `icon_slug`.
3. Route name equals `tm_route_name` - use Traefik Manager's own icon.
4. Otherwise (`icon_type: "auto"`, or no override) - derive the slug from `service_name`, falling back to the route name:
   - drop anything from `@` onward, then strip a trailing `:port`
   - strip one trailing `-service`, `-svc`, `-router`, `-app`, `-container` or `-pod`, with an optional `s`, separated by `-` or `_`
   - lowercase, then remove every character that is not `a-z`, `0-9` or `-`

So `Jellyfin-Service` and `jellyfin` both resolve to `jellyfin`. Fall back to a monogram of the route's first letters when the request returns `404`.

---

## Settings

### `GET /api/settings`

Get current application settings. Every secret is stripped. Five come back as a `*_set` boolean - `traefik_api_password_set`, `oidc_client_secret_set`, `crowdsec_api_key_set`, `crowdsec_machine_password_set`, `git_backup_token_set`; `password_hash` becomes `has_password`; `webhook_password` and `otp_secret` are removed with no replacement. The `agents` list is stripped too - use `GET /api/agents`.

| Field                      | Description                                        |
| ----------------------------| ----------------------------------------------------|
| `domains`                  | Allowed domains list                               |
| `cert_resolver`            | Default ACME resolver name(s)                      |
| `traefik_api_url`          | Traefik API base URL                               |
| `acme_json_path`           | Path to `acme.json` inside the container           |
| `access_log_path`          | Path to Traefik access log                         |
| `static_config_path`       | Path to `traefik.yml`                              |
| `auth_enabled`             | Password auth on/off                               |
| `auth_env_forced`          | `true` when `AUTH_ENABLED` disables auth from the environment |
| `oidc_enabled`             | OIDC on/off                                        |
| `no_auth`                  | `true` when neither password auth nor OIDC is active |
| `has_password`             | `true` if a login password is set                  |
| `visible_tabs`             | Tab visibility map                                 |
| `ui_prefs`                 | Display preferences, see `GET /api/settings/ui`    |
| `webhook_url`              | Notification webhook URL, masked like a channel `url` |
| `traefik_api_user`         | Traefik API username for basic auth                |
| `traefik_api_password_set` | `true` if a Traefik API password is saved          |
| `crowdsec_lapi_url`        | CrowdSec LAPI URL                                  |
| `crowdsec_api_key_set`     | `true` if a CrowdSec API key is saved              |
| `crowdsec_alert_limit`     | Alert row limit, blank falls back to `CROWDSEC_ALERT_LIMIT` |
| `crowdsec_enabled`         | `true` when a LAPI URL is set plus either a bouncer API key or machine credentials |

---

### `POST /api/settings`

Update settings. Full replace, not a patch: `domains` is required (`400` without it) and any omitted field resets to its default, so send the current values you want to keep.

Exceptions: `git_backup_*`, `backup_keep_count`, `default_theme` and `notification_channels` are updated only when present, and blank `traefik_api_password`, `crowdsec_api_key`, `crowdsec_machine_password`, `webhook_password` and `git_backup_token` keep the stored secret. A stored secret is never sent somewhere new. When its destination changes and the secret is not sent again:

| Secret | Destination | Result |
|---|---|---|
| `traefik_api_password` | `traefik_api_url` (host, port or path) | `400` |
| Channel `token`, `token2`, `password` | The channel's `kind`, or its `url` for kinds that use one | `400` |
| Channel `url` of `discord`, `slack`, `ntfy`, `generic`, `unifiedpush` | The channel's `kind` | `400` |
| `webhook_password` | `webhook_url` or `webhook_type` | Cleared |
| `crowdsec_api_key`, `crowdsec_machine_password` | `crowdsec_lapi_url`, or `CROWDSEC_LAPI_URL` when it is blank | Cleared (`400` when `CROWDSEC_API_KEY` or `CROWDSEC_MACHINE_PASSWORD` is set, unless the new URL is `CROWDSEC_LAPI_URL`) |
| `git_backup_token` | `git_backup_repo` | Cleared |

URLs are compared without case in the scheme and host and without a trailing `/`. Credentials in `traefik_api_url`, `git_backup_repo`, `crowdsec_lapi_url` and `oidc_provider_url` read back as `***@` (an `ssh://` or `git://` user name without a password stays visible). A URL sent back exactly as it was masked keeps the stored one; a masked URL that was edited is refused with `400`.

Returns `{ "success": true, "settings": { ... } }` with secrets stripped. `400` for a missing domain, an invalid `traefik_api_url`, an unsupported `git_backup_repo` scheme, a `crowdsec_alert_limit` that is not a whole number ("Alert limit must be a whole number") or one outside 0-100000 ("Alert limit must be between 0 and 100000").

---

### `POST /api/settings/webhook-test`

Send a test payload to a webhook URL without saving it. Also accepts `webhook_type`, `username` and `password`. A `url` sent exactly as `GET /api/settings` masked it tests the saved webhook URL, with the saved password only when `webhook_type` matches the saved type. An edited masked `url` gets `400`.

```json
{ "url": "https://discord.com/api/webhooks/..." }
```

Returns `400` for a URL that is not `http(s)` or that fails the SSRF guard. A send that fails returns `{"ok": false, "error": "..."}` with the reason, such as `connection refused` or `DNS name hook.example does not resolve`, at most 120 characters, with the URL secrets and the password removed.

---

### `GET /api/settings/self-route`

Get the saved self-route domain. If none is saved and `?hostname=<host>` is supplied, TM scans the config files for an existing route pointing to the TM service. The response always includes `default_entry_point`.

---

### `POST /api/settings/self-route`

Save or remove the self-route. An empty `domain` deletes the self-route file. `router_name` defaults to `traefik-manager` and is what `tm_route_name` reports; `entry_point` defaults to the best entrypoint TM can find.

```json
{ "domain": "manager.example.com", "service_url": "http://traefik-manager:5000",
  "router_name": "traefik-manager", "entry_point": "websecure" }
```

---

### `POST /api/settings/tabs`

Show or hide optional UI tabs. Send the tab keys at the top level; anything that is not a known tab key is ignored.

```json
{ "dashboard": true, "routemap": true, "docker": false }
```

Known keys: `dashboard`, `routemap`, `docker`, `kubernetes`, `swarm`, `nomad`, `ecs`, `consulcatalog`, `redis`, `etcd`, `consul`, `zookeeper`, `http_provider`, `file_external`, `certs`, `tls`, `crowdsec`, `plugins`, `logs`, `static`.

---

### `POST /api/settings/test-connection`

Test connectivity to a Traefik API URL before saving. Accepts optional credentials for auth-protected dashboards. Without `password`, the saved credentials are sent only when `url` matches the saved Traefik API URL. A `url` sent exactly as `GET /api/settings` masked it tests the saved URL; an edited masked `url` gets `400`.

A failed test returns `"ok": false` with an `error` that names the cause, such as `Connection error - check the URL and network. (connection refused)` or `(TLS handshake failed (wrong version number))` for an `https://` URL on a plain HTTP API. A certificate Traefik Manager does not trust returns the `TLS verification failed - the API certificate is not trusted` message with the verification reason in parentheses, such as `self-signed certificate`.

```json
{ "url": "http://traefik:8080", "user": "admin", "password": "secret" }
```

---

### `GET /api/settings/ui`

Display preferences stored server-side, so they follow the user across browsers and devices.

```json
{ "ok": true, "ui_prefs": { "showApiLink": true, "pqLines": 1000 }, "log_line_steps": [100, 200, 500, 1000],
  "accent": { "dark": "#858b94", "light": "#63686e" } }
```

`accent` is the accent colour in use: your own, or the one of the preset. It is not corrected for contrast, so check it against your own background.

`log_line_steps` is the four line count buttons from **Settings - System Monitoring - Logs**.

---

### `POST /api/settings/ui`

Update one or more preferences. Keys not sent keep their current value. A bare object without the `ui_prefs` wrapper is also accepted.

```json
{ "ui_prefs": { "showDocsLink": false, "mwViewMode": "list" } }
```

| Key | Values |
|---|---|
| `showStatCards`, `compactStatCards`, `showEntrypoints`, `showPqCard`, `pqWhole`, `showDocsLink`, `showApiLink`, `showShortcutsBtn`, `showIpDiagBtn`, `showTraefikBadge`, `showTmBadge`, `showRouteIcons`, `logsAutoRefresh` | boolean |
| `routeViewMode`, `mwViewMode`, `svcViewMode` | `grid` or `list` |
| `statBarScope` | `all` (stat cards on every tab) or `dashboard` |
| `logLines` | Lines the Logs tab loads: one of the four line count buttons |
| `pqLines` | Lines the Dashboard Post-quantum card reads: one of the four line count buttons. Not used while `pqWhole` is `true`, or when it is not set |
| `layoutMode` | `fluid` or `fixed` (`modern`/`classic` still accepted as aliases) |
| `dashPodDensity` | `list` or `icons` |
| `staticPlacement` | `off`, `settings` or `tab` - where the Static Config editor appears |
| `themePreset` | `default`, `classic`, `graphite`, `clay`, `black` or `harbor` |
| `accentColor` | `#rrggbb`, or empty for the accent of the preset |
| `contrast` | `normal` or `high` |
| `density` | `comfortable` or `compact`: the spacing of the page |
| `navOrder`, `navPinned` | lists of tab names: `dashboard`, `services` (Routes), `middlewares`, `live` (Services), `routemap`, `logs` and the others of `visible_tabs` |
| `navHidden` | list, `middlewares` and `live` only. The other tabs are switched with `visible_tabs` |
| `navFoldProviders` | boolean |
| `startTab` | a tab name, or empty: Dashboard when it is on, else Routes |
| `dashColumns` | `auto`, `1`, `2`, `3` or `4` |
| `dashFields` | list of `domain`, `service`, `provider`, `entrypoints`, `middlewares`, `status` |
| `staticOpenSections`, `settingsOpenSections` | string arrays of accordion section names |

Anything else is dropped rather than stored. Returns `400` if `ui_prefs` is not an object.

---

### `POST /api/settings/language`

Set the default language. Takes a tag from `available_languages` in `GET /api/settings`, or an empty string to follow each browser's language.

```json
{ "default_language": "de" }
```

`400` for a language that is not available.

---

### `POST /api/settings/theme`

Set the default theme for new browsers. One of `dark`, `light`, `system`.

```json
{ "default_theme": "system" }
```

`400` for any other value.

---

### `POST /api/settings/geoip`

Enable GeoIP and set the database path. Omitted keys keep their current value.

```json
{ "geoip_enabled": true, "geoip_db_path": "/app/config/geoip/dbip-country-lite.mmdb" }
```

`400` for a changed `geoip_db_path` that is [not allowed](geoip.md#allowed-paths).

Returns `{ "success": true, "status": { } }` carrying the same payload as `GET /api/geoip/status`.

---

### `POST /api/settings/route-health`

```json
{ "enabled": true, "interval": 300 }
```

Both fields optional. `interval` is seconds and must be one of `60`, `300`, `900`, `1800`, otherwise `400`. Returns `{ "ok": true, "enabled": true, "interval": 300 }`.

---

### `POST /api/settings/log-lines`

```json
{ "steps": [5000, 10000, 25000, 50000] }
```

Sets the four Logs tab line count buttons. Saved sorted. Returns `{ "ok": true, "steps": [...] }`.

| `400` error | When |
|---|---|
| `Give 4 line counts` | Not a list of 4 |
| `Each line count must be a whole number from 1 to 50000` | A value is not a whole number in range |
| `Each line count must be different` | Duplicates |

---

## TLS Options

All three endpoints accept `?server=<agent-id>` to act on an agent's config files instead of the Host's.

### `GET /api/tls-options`

List all `tls.options` profiles from every mounted config file.

**Response** - array of profiles:

| Field | Type | Description |
|---|---|---|
| `name` | string | Profile key (e.g. `modern`, `default`) |
| `configFile` | string | Source config file basename, empty on a single-file install |
| `configFilePath` | string | Full path of the source file |
| `minVersion` | string | Minimum TLS version (e.g. `VersionTLS12`) |
| `maxVersion` | string | Maximum TLS version |
| `sniStrict` | boolean | SNI strict mode enabled |
| `cipherSuites` | string[] | Cipher suite list |
| `curvePreferences` | string[] | ECDH curve list |
| `alpnProtocols` | string[] | ALPN protocol list |
| `clientAuthType` | string | Client auth type |
| `clientAuthCAs` | string[] | CA file paths, from `clientAuth.caFiles` |
| `yaml` | string | Raw YAML block for display |

---

### `POST /api/tls-options`

Pass `originalName` to rename a profile, which moves every router using it to the new name.

Create or update a TLS options profile. JSON body. Only the fields that are sent and differ from the stored profile change: a field that is not sent keeps its value, an empty one is removed, and settings that are not in the table below (e.g. `disableSessionTickets`) are kept. Without `originalName` an existing profile is edited; send it empty to create one. A new `configFile` moves the profile. `409` when another profile has the name, `404` for an unknown `server`. `clientAuthType: NoClientCert` removes the `clientAuth` block, and `clientAuth` with only `caFiles` keeps that form. `400` without a `name`, for an unknown TLS version, cipher suite, curve or client auth type, and for a minimum above the maximum.

| Field | Type | Description |
|---|---|---|
| `name` | string | Profile name (required) |
| `configFile` | string | Target config file basename (multi-config only) |
| `minVersion` | string | e.g. `VersionTLS12` |
| `maxVersion` | string | Optional upper bound |
| `sniStrict` | boolean | Enable SNI strict |
| `cipherSuites` | string[] | Cipher suite list |
| `curvePreferences` | string[] | Key exchange list, e.g. `X25519MLKEM768`. Empty uses Traefik defaults |
| `alpnProtocols` | string[] | ALPN list |
| `clientAuthType` | string | Client auth type |
| `clientAuthCAs` | string[] | CA file paths |
| `force` | boolean | Rename `default` although routes use it, see the delete below |

---

### `DELETE /api/tls-options/{name}`

Delete a TLS options profile by name. `404` if the profile does not exist, `409` while a router
still uses it, with `inUseBy` naming the routers. An entry point of the static config that uses it counts too (`entryPoints`).

The profile `default` covers every route that has TLS and no profile of its own. Deleting or renaming it is refused with `409` and `needsConfirm: true` when it covers a route or asks for client certificates. `covers` names the routes, `clientCertificates` says whether they would stop asking for one. Send `force` to go on.

| Query param | Description |
|---|---|
| `configFile` | Config file basename (multi-config only) |
| `force` | `true` deletes `default` although routes use it |

---

## Backups

### `GET /api/backups`

List all backup files, newest first. `kind` is `static` for backups of `traefik.yml`, `routes` for everything else.

```json
[{ "name": "dynamic.yml.20260324_220000.bak", "size": 1024, "modified": "2026-03-24 22:00:00", "kind": "routes" }]
```

---

### `POST /api/backup/create`

Create a manual backup of every loaded config file. Returns `{ "success": true, "names": ["dynamic.yml.20260324_220000.bak"], "count": 1 }`, or `400` when there is nothing to back up.

Config files that share a name carry their folder in the backup name, for example `one__routes.yml.20260324_220000.bak`, and restore into that file. An older backup that matches more than one file answers `409`.

---

### `POST /api/restore/{filename}`

Restore configuration from a backup file. Rate-limited to 10/min. The current file is backed up first. `404` if the backup is missing, `400` if its name matches no loaded config file or the static config. A restored file that is not valid YAML adds `warning`.

---

### `POST /api/backup/delete/{filename}`

Delete a backup file.

---

### `POST /api/static/backup/create`

Create a backup of `traefik.yml` on demand. `POST /api/backup/static/create` is an alias for the same handler.

```json
{ "success": true, "name": "traefik.yml.20260812_051500.bak" }
```

Returns `400` if no static config path is configured or the file is missing.

---

### `POST /api/settings/backup-retention`

Set how many backups to keep per file. `0` keeps all of them.

```json
{ "backup_keep_count": 20 }
```

---

## Git backup

Every endpoint here accepts an optional `?agent_id=<agent-id>` to act on an agent's repository instead of the Host's.

### `GET /api/backup/git/status`

```json
{ "enabled": true, "configured": true, "last_sha": "a1b2c3d4", "last_push": "2026-08-12 05:15:00 +0000" }
```

`last_sha` is the short form. Agent requests also return `branch`.

---

### `POST /api/backup/git/push`

Commit and push the current config. An optional `message` overrides the configured commit template for this push only. Returns `400` with the git error on failure, also when the remote cannot be reached.

```json
{ "message": "before the entrypoint change" }
```

Files that were left out are named in `skipped`, with the reasons in `warning`: certificate stores, Traefik Manager's own files, files the agent cannot read, names git cannot use, files excluded by a `.gitignore` in the repository.

---

### `POST /api/backup/git/test`

Test repository credentials without pushing, via `git ls-remote`. Falls back to the saved settings when the body is empty, so it can verify an existing configuration. A `repo_url` sent exactly as `GET /api/settings` masked it tests the saved URL; an edited masked `repo_url` gets `400`.

```json
{ "repo_url": "https://github.com/you/configs", "username": "you", "token": "ghp_..." }
```

Returns `{ "ok": true }`, or `400` with the git error. Tokens are redacted from the message. Link-local, multicast and reserved targets are refused, and redirects are not followed.

---

### `GET /api/backup/git/commits`

The 50 most recent commits. Returns `[]` rather than an error when git backup is not configured.

```json
[{ "sha": "a1b2...", "sha_short": "a1b2c3d4", "timestamp": "2026-08-12 05:15:00 +0000", "message": "Update dynamic config" }]
```

---

### `GET /api/backup/git/commit/{sha}/diff`

The diffstat plus the old and new content of every file in that commit, which is what the UI's diff viewer renders.

```json
{ "stat": " dynamic/app.yml | 4 ++--", "files": [{ "filename": "dynamic/app.yml", "status": "M", "old": "...", "new": "..." }] }
```

`400` if `sha` is not a hex SHA of 7 to 40 characters. `truncated: true` when files or contents were left out: at most 300 files, 1 MiB per side and 8 MiB in total.

---

### `POST /api/backup/git/restore/{sha}`

Restore the config from a commit. On the Host, every config file and the static config are backed up locally first; on an agent the files are pushed back through the agent instead. A file the commit does not hold, or holds empty, stays as it is.

| Case | Answer |
|---|---|
| Commit unknown, or none of its files is used here | `404`, nothing changes |
| A target cannot be written, or a backup fails | `500`, nothing changes |
| A write fails halfway | `500`, the error names the file it stopped at |
| File of the commit that the Host or the agent does not use | Not restored, named in `skipped` and `warning`. An agent without any config file gets all of them |
| Agent without a config file that keeps only one, or does not say so (older agents), and a commit with several | `409`, nothing changes |
| Restored file is not valid YAML | `warning` |

---

### `DELETE /api/backup/git/repo`

Delete the local clone. The next push re-initialises it. Use this when the repository or credentials change and the clone is stale.

---

## Notifications

### `GET /api/notifications`

List stored notifications, newest first. The last 200 are kept. The response is a
plain array, not an object.

```json
[{ "id": 412, "at": 1776112503, "ts": "2026-04-13 20:25:03",
   "type": "success", "msg": "Route my-app saved", "category": "config" }]
```

| Field | Meaning |
|---|---|
| `id` | Stable, increasing, never reused. Use it to delete or to mark read |
| `at` | Unix epoch seconds, UTC. Convert to the reader's own timezone |
| `ts` | Server-local time as a string, kept for older clients |
| `category` | `config`, `backup`, `security`, `traefik`, `certs`, `crowdsec`, `agent`, `update` |

---

### `POST /api/notifications/delete`

Delete a single notification. Prefer `id`, which removes exactly that row.

```json
{ "id": 412 }
```

`ts` is still accepted and behaves as it always has, removing the first row with
that timestamp. Because `ts` is only second-resolution, two notifications logged
in the same second cannot be told apart that way.

```json
{ "ts": "2026-04-13 20:25:03" }
```

Returns `404` when no row carries that `id`.

---

### `POST /api/notifications/read`

Set the shared read marker, so the web bell and every phone agree on what has
been read. Send an `id`, or `all` to mark everything read.

```json
{ "id": 412 }
{ "all": true }
```

---

### `GET /api/notifications/state`

The read marker and what is still unread.

```json
{ "read_until": 412, "count": 200, "unread": 4 }
```

Counting unread from the array length breaks once the 200-entry cap is reached,
because the length stops changing. Use this instead.

---

### `POST /api/notifications/clear`

Clear all notifications.

---

### `POST /api/notifications/add`

Add a notification and send it to the notification channels. `type` is one of `info`, `success`, `warning`, `error` and falls back to `info`; `category` is one of the eight channel categories and falls back to `config`. The message is cut at 2,000 characters.

```json
{ "type": "info", "message": "Deployment finished", "category": "config" }
```

---

### `POST /api/notifications/log`

Record a UI toast in the notification history without firing a webhook. `type` is one of `info`, `success`, `warning`, `error` and falls back to `info`; `category` is one of the eight channel categories and falls back to `config`. The message is truncated to 300 characters.

```json
{ "ok": true, "stored": true }
```

`stored` is `false` when the message is identical to one recorded in the last 8 seconds (duplicate suppression). An empty message returns `400`.

---

### `POST /api/notifications/update`

Record an "update available" notification. `product` is `manager` for Traefik Manager, anything else means Traefik.

```json
{ "version": "2.0.1", "product": "manager" }
```

---

## Notification channels

Channels are where notifications are delivered. Each one has a `kind`, a category filter, a
severity floor and an optional quiet window. Secrets (`token`, `token2`, `password`) read back
as `***`, and for `discord`, `slack`, `ntfy` and `generic` the `url` reads back as
`scheme://host/***` (`unifiedpush` too). In any other `url`, credentials read back as `***@` and a query or fragment as `***`. A `url` still containing
`***` is ignored on write, so a channel can be echoed back unchanged. Changing `url` or `kind`
while keeping a stored secret is refused with `400`: send the secret again.

| Field | Values |
| --- | --- |
| `kind` | `discord`, `slack`, `ntfy`, `unifiedpush`, `generic`, `gotify`, `pushover`, `pushbullet`, `telegram` |
| `categories` | any of `config`, `backup`, `security`, `traefik`, `certs`, `crowdsec`, `agent`, `update` |
| `min_severity` | `info`, `success`, `warning`, `error` |
| `digest` | `immediate`, `hourly`, `daily` |
| `quiet_hours` | `HH:MM-HH:MM`, or `""` for none |
| `break_through` | `true` sends `error` events during quiet hours |

An unknown `kind`, category, `min_severity`, `digest` or a malformed `quiet_hours` returns `400`.

### `GET /api/notifications/channels`

List every channel, secrets redacted.

```json
{ "channels": [{ "id": "ch_1a2b3c4d", "name": "Ops Discord", "kind": "discord", "enabled": true,
  "url": "https://discord.com/***", "token": "", "token2": "", "password": "",
  "categories": ["certs", "crowdsec"], "min_severity": "warning", "digest": "immediate",
  "quiet_hours": "23:00-07:00", "break_through": true }] }
```

---

### `POST /api/notifications/channels`

Create a channel. `kind` is required. The `id` is generated server-side and returned. An empty
`name` falls back to the kind. Omitted fields take their defaults: enabled, every category,
`min_severity` `info`, `digest` `immediate`, no quiet hours.

```json
{ "kind": "gotify", "name": "Phone", "url": "https://gotify.example.com", "token": "A1b2C3" }
```

---

### `PUT /api/notifications/channels/{id}`

Update a channel. Omitted fields keep their value. Send a secret as `***` to keep the stored one,
or any other string to replace it. `404` if the id is unknown.

```json
{ "min_severity": "error", "token": "***" }
```

---

### `DELETE /api/notifications/channels/{id}`

Delete a channel. `404` if the id is unknown.

---

### `POST /api/notifications/channels/{id}/test`

Send a test notification through the channel now, ignoring its category, severity, digest and
quiet-hour filters. A channel missing a required field for its kind returns `400` naming the
field, without attempting delivery. A delivery failure returns `200` with `ok: false`.

```json
{ "ok": true, "detail": "" }
```

---

## Authentication endpoints

### `POST /api/auth/change-password`

Change the login password. Rate-limited to 10/min. The new password must be at least 8 characters and at most 72 bytes, which is the bcrypt limit. `403` if `current_password` is wrong. Every other browser session is signed out; the caller stays signed in.

```json
{ "current_password": "...", "new_password": "...", "confirm_password": "..." }
```

---

### `POST /api/auth/sessions/revoke`

Sign out every other browser session. The caller stays signed in, and API keys keep working.

---

### `POST /api/auth/toggle`

Enable or disable password authentication. The response carries `reauth_required` when the change means the current session must log in again. Session only: a valid API key gets `403`. Turning it off needs a [confirmation](#confirmation).

```json
{ "auth_enabled": false }
```

---

### `GET /api/auth/otp/status`

Check whether TOTP is enabled.

---

### `POST /api/auth/otp/setup`

Generate a TOTP secret and QR code URI for scanning with an authenticator app. Returns `secret` and `uri`. The first setup needs no [confirmation](#confirmation), another one while 2FA is on does.

---

### `POST /api/auth/otp/enable`

Confirm and activate TOTP using a code from the authenticator app.

```json
{ "code": "123456" }
```

---

### `POST /api/auth/otp/disable`

Disable TOTP. Needs a [confirmation](#confirmation).

---

### `GET /api/auth/apikey/status`

List active API keys. Full keys are never returned after generation.

```json
{
  "enabled": true,
  "count": 2,
  "keys": [{ "id": "k3f9a0c2d1b4e5f60", "name": "My Phone", "preview": "abcd1234...ef56", "created_at": "2026-04-03 12:00" }],
  "confirm": {
    "version": 1,
    "required": true,
    "password": true,
    "otp": true,
    "recent_sign_in": false,
    "recent_seconds": 300,
    "actions": ["otp_disable", "auth_disable", "apikey_create", "agent_create", "agent_delete", "agent_rotate_key", "agent_key_create", "oidc_change"]
  }
}
```

`confirm` describes the [confirmation](#confirmation) for the caller:

| Field | Meaning |
|---|---|
| `required` | A missing confirmation is refused for this caller |
| `password` | `confirm_password` is accepted |
| `otp` | `confirm_otp` is needed with the password |
| `recent_sign_in` | A new sign-in through `/auth/oidc/login?reauth=1` within `recent_seconds` counts (OIDC browser sessions) |
| `actions` | Actions that take a confirmation |

---

### `POST /api/auth/apikey/generate`

Generate a new API key. `device_name` is required and truncated to 50 characters. Up to 10 keys can exist. Rate-limited to 5/hour. The full key is returned once - store it securely. Needs a [confirmation](#confirmation).

```json
{ "device_name": "My Phone" }
```

Response: `{ "ok": true, "key": "8Kv2v1s...URL-safe token" }`

---

### `POST /api/auth/apikey/revoke`

Revoke an API key by its `id` from the status list.

```json
{ "id": "k3f9a0c2d1b4e5f60" }
```

| Body | Result |
|---|---|
| `id` | Revokes that key. `404` when no key has it |
| `preview` only | Older clients. Revokes the key with that preview. `409` when more than one key shares it |

---

### `GET /api/auth/oidc`

Get current OIDC configuration. The client secret is replaced by `oidc_client_secret_set`.

---

### `POST /api/auth/oidc`

Save OIDC configuration. This is a full replace: omitted fields fall back to their defaults. Leave `oidc_client_secret` blank to keep the existing secret, unless `oidc_provider_url` changes (`400`, enter the secret again). Session only: a valid API key gets `403`. Changes to who can sign in need a [confirmation](#confirmation); the display name and auto sign-in do not.

| Field | Description |
|---|---|
| `oidc_enabled` | Enable or disable OIDC |
| `oidc_provider_url` | Provider base URL (without `/.well-known/...`) |
| `oidc_client_id` | Client ID |
| `oidc_client_secret` | Client secret (omit to keep existing) |
| `oidc_display_name` | Login button label (default `OIDC`) |
| `oidc_allowed_emails` | Comma-separated allowed emails |
| `oidc_allowed_groups` | Comma-separated allowed groups |
| `oidc_allow_any_authenticated` | Accept any user the provider authenticates |
| `oidc_groups_claim` | Claim name containing groups (default `groups`) |
| `oidc_auto_login` | Send the login page straight to the provider |
| `oidc_allow_http` | Allow `http` addresses named by an `https` provider. Omitted: the stored value stays |

---

### `POST /api/auth/oidc/test`

Test connectivity to an OIDC provider's discovery endpoint. Credentials are not verified. A `provider_url` sent exactly as `GET /api/auth/oidc` masked it tests the saved URL.

```json
{ "provider_url": "https://accounts.google.com" }
```

An `https` provider that names `http` addresses fails the test, unless `allow_http` is `true`. Without `allow_http`, the saved `oidc_allow_http` counts.

---

### `POST /api/auth/external-ack`

Acknowledge that an external provider (a Traefik forward-auth middleware, for example) already protects this instance, which hides the "no authentication" banner. Session only: a valid API key gets `403`.

```json
{ "auth_external_ack": true }
```

```json
{ "success": true, "auth_external_ack": true }
```

Returns `400` if a password or OIDC is active, since there is then nothing to acknowledge. This changes only what the UI reports - it never changes what is enforced. Setting and clearing it are both logged.

---

## Static Config

Requires a static config path, from `STATIC_CONFIG_PATH` or Settings. See [Enable Static Config](/static-enable).

### `GET /api/static/available`

Check whether the static config editor is available.

```json
{ "available": true }
```

---

### `GET /api/static/config`

Read and parse the current static config file. Pass `?server=<agent-id>` to read an agent's instead.

```json
{ "raw": "...", "parsed": { ... }, "path": "/app/traefik.yml" }
```

`404` when the file is missing or no path is configured.

---

### `POST /api/static/config`

Validate and write an updated static config. A timestamped backup is created before writing. The key `raw` is accepted as an alias for `content`.

```json
{ "content": "entryPoints:\n  web:\n    address: ':80'\n" }
```

Returns `400` with `{ "error": "..." }` for empty content, invalid YAML, content that is not a mapping or no configured path, and `403` if the path resolves outside the allowed directories.

Only the Host's file is saved here: requests with `server` or `agent_id` return `400`. For an agent use `POST /api/agents/proxy/<agent-id>/api/static`.

A plugin that is removed while middlewares still use it returns `409` with `inUseBy`. A renamed plugin is renamed in the middlewares too.

When the saved config has an HTTP/3 entrypoint and a `/udp` entrypoint on the same UDP port and address, which Traefik will not start with, the file is still written and the response lists the clashes: `{ "ok": true, "warnings": ["..."] }`. A name in `curvePreferences` is checked as described in [Edits of config files](#edits-of-config-files).

---

### `POST /api/static/restart`

Trigger a Traefik restart using the configured `RESTART_METHOD`. Returns `500` with the reason when the restart could not be triggered.

At most `RESTART_LIMIT` (default `3 per minute`) restarts per address and `RESTART_TOTAL_LIMIT` (default `10 per minute`) in total. Agent restarts through the proxy have their own total per agent. Past it the answer is `429` with a `Retry-After` header:

```json
{ "ok": false, "code": "restart_rate_limited", "retry_after": 42, "error": "..." }
```

---

### `GET /api/static/status`

Whether Traefik is up, plus the static config and restart settings. Agents answer with the same fields.

```json
{
  "up": true,
  "configured": true,
  "path": "/app/traefik.yml",
  "restart_method": "proxy",
  "traefik_container": "traefik",
  "proxy_too_open": false,
  "restart_error": ""
}
```

| Field | |
|---|---|
| `up` | Traefik API answers |
| `configured` | `STATIC_CONFIG_PATH` is set |
| `proxy_too_open` | The socket proxy also lists containers |
| `restart_error` | Why the last restart failed. Agents only, always empty on the Host |

---

### `POST /api/static/section`

Edit one named section of the static config without writing raw YAML. **Nothing is saved**: the endpoint returns the rewritten document and the client persists it with [`POST /api/static/config`](#post-api-static-config), which is why it works the same on the Host and on a remote agent.

```json
{
  "action": "add",
  "section": "entrypoints",
  "name": "websecure",
  "data": { "address": ":443" },
  "current_raw": ""
}
```

`current_raw` is the document to edit; empty reads the file on disk. `old_name` renames an entry on `action: "edit"`.

**Supported sections and actions**

| Section | Actions | Main `data` fields |
|---|---|---|
| `entrypoints` | `add`, `edit`, `remove` | `address`, `redirect_to`, `http3`, `http3_advertised_port`, `as_default`, `middlewares`, `tls_enabled`, `tls_cert_resolver`, `tls_options`, `trusted_ips`, `proxy_trusted_ips`, `read_timeout`, `write_timeout`, `idle_timeout`, `underscore_headers`, `headers_strategy_key` |
| `resolvers` | `add`, `edit`, `remove` | `email`, `storage`, `challenge_type`, `provider`, `http_entrypoint`, `ca_server`, `key_type`, `eab_kid`, `eab_hmac`, `dns_resolvers`, `dns_delay`, `dns_disable_checks`, `reuse_private_key` (Traefik 3.8+, left unchanged when omitted) |
| `plugins` | `add`, `edit`, `remove` | `moduleName`, `version`, `local`. `edit` keeps the plugin's other keys such as `settings`; `hash` is removed when the module or version changes |
| `api` | `set` | `enabled`, `dashboard`, `insecure`, `debug` |
| `log` | `set` | `level`, `log_format`, `log_file`, `log_max_size`, `log_max_backups`, `log_max_age`, `log_compress`, `accessLog`, `accessLogPath`, `al_format`, `al_buffering`, `al_status_codes`, `al_min_duration`, `al_headers_mode` |
| `providers` | `set` | `docker`, `dockerEndpoint`, `dockerExposedByDefault`, `dockerWatch`, `file`, `fileDirectory`, `fileWatch`, `providers_throttle` |
| `providers` | `add`, `edit`, `remove` | `name` = provider type key, `yaml_config` = YAML body |
| `observability` | `set` | `ping`, `prometheus`, `prom_ep_labels`, `prom_router_labels`, `prom_svc_labels` |
| `system` | `set` | `check_new_version`, `send_usage`, `global_alias_headers`, `rule_syntax`, `plugin_runtime` (empty or `v2`, Traefik 3.8+, left unchanged when omitted), `st_insecure`, `st_root_cas`, `st_max_idle`, `st_dial`, `st_resp_header`, `st_idle_conn`, and on Traefik 3.7.22+ or 3.8.2+ `strict_http_st` (boolean), `st_min_version`, `st_max_version`, `st_cipher_suites`, `st_curve_preferences` for the default HTTP transport and the same with `tcp_st_` for `tcpServersTransport.tls` (versions as strings, the others as lists of names). Each of these is left unchanged when omitted and removed when empty |

Returns `{ "ok": true, "raw": "...", "parsed": { } }`. `400` for an unknown section, a missing field, an invalid duration, CIDR or number, invalid YAML in `yaml_config`, or an unknown TLS version, cipher suite or curve. `409` when `old_name` is renamed to a name that is already used.

On `entrypoints`, a save that would leave the saved entrypoint and another one listening on the same UDP port and address, one with HTTP/3 and the other a `/udp` entrypoint, returns `400`, because Traefik does not start with both. Clashes between other entrypoints are left to the raw editor's warning.

On `system`, `global_alias_headers` sets `global.aliasHeadersStrategy` (Traefik 3.7.17+): `keep`, `delete` or `reject`, or empty to remove it. Leave the key out to keep whatever is in the file; older clients do, and the web UI and the mobile apps do on older Traefik or when the version cannot be read. Any other value returns `400`.

On `entrypoints`, `http3_advertised_port` sets `http3.advertisedPort`, the port Traefik advertises for HTTP/3 when clients reach it on a different port than it listens on: a whole number from 1 to 65535, or empty to remove it. Leave the key out to keep whatever is in the file; older clients do. It only applies while `http3` is true, because `false` removes the whole `http3` block. Any other value returns `400`.

On `entrypoints`, `headers_strategy_key` selects which key `underscore_headers` (`keep`, `delete` or `reject`) is written to: `aliasHeadersStrategy` (Traefik 3.7.12+) or `underscoreHeadersStrategy` (3.7.6 to 3.7.11). An empty value with a valid key removes both. Only one is ever written, and saving removes the other. See [Traefik Hardening](hardening.md).

When `headers_strategy_key` is missing or invalid, as from older mobile apps, an entry point that already has `aliasHeadersStrategy` stays on that key: an empty value leaves it in place, and any other value is written to it. Without one, the value is written to `underscoreHeadersStrategy`.

The web UI and the mobile apps follow the running Traefik version. On older Traefik they hide the field and send an empty value with `underscoreHeadersStrategy`. If the version cannot be read, they hide the field and send the value and key already in the file, or `underscoreHeadersStrategy` if there is none.

---

### `POST /api/static/trusted-ips/preview`

Compute the result of adding `forwardedHeaders.trustedIPs` to an entrypoint, without writing anything to disk. Backs the **Trusted IPs** helper in the Static Config editor.

Trusting a proxy's IP makes Traefik believe its `X-Forwarded-For`, which then feeds the access logs, CrowdSec, `ipAllowList`, and the login rate-limiter. Only trust proxies you control.

The merge is **additive with dedup**: existing entries are kept, and ranges already covered are skipped by normalized network (so `10.5.5.5/8` will not re-add `10.0.0.0/8`). Sibling keys under `forwardedHeaders`, other entrypoints and YAML comments are preserved. As with `POST /api/static/section`, the client persists the returned `raw` through [`POST /api/static/config`](#post-api-static-config).

Called in two modes.

**Inspect** (no `entrypoint`) - lists entrypoints and the presets:

```json
{ "current_raw": "entryPoints:\n  websecure:\n    address: ':443'\n" }
```

**Preview** (with `entrypoint`) - also returns the merge:

```json
{
  "current_raw": "entryPoints:\n  websecure:\n    address: ':443'\n",
  "entrypoint": "websecure",
  "cloudflare": true,
  "private": false,
  "custom_cidrs": "203.0.113.10, 198.51.100.0/24"
}
```

| Field | Type | Description |
|---|---|---|
| `current_raw` | string | Static config YAML to operate on. Falls back to the file on disk when empty. |
| `entrypoint` | string | Target entrypoint. Omit for inspect mode. |
| `cloudflare` | boolean | Include the built-in Cloudflare edge ranges. |
| `private` | boolean | Include the private-range preset (`10/8`, `172.16/12`, `192.168/16`, `fc00::/7`). |
| `custom_cidrs` | string \| string[] | Extra CIDRs or IPs, comma/whitespace-separated or an array. Invalid entries are returned in `invalid` and skipped. |

Inspect mode returns `ok`, `entrypoints` (each with `name`, `address`, `trusted_ips`), `cloudflare_captured`, `cloudflare_ranges`, and `private_ranges`. Preview mode adds `entrypoint`, `existing`, `added`, `invalid`, `final`, the merged `raw` YAML, and the `parsed` object.

Returns `400` if the named entrypoint is absent or the config is not a mapping, and `404` if there is no static config on disk and no `current_raw` was supplied.

---

## Utility

### `GET /api/manager/version`

Get the deployed Traefik Manager version.

```json
{
  "version": "2.0.0", "repo": "chr0nzz/traefik-manager", "static_config_configured": true,
  "latest": "2.0.0", "release_url": "https://github.com/chr0nzz/traefik-manager/releases/tag/v2.0.0",
  "release_notes": "...", "release_error": "",
  "traefik_latest": "v3.8.3", "traefik_release_url": "https://github.com/traefik/traefik/releases/tag/v3.8.3",
  "traefik_running": "v3.8.3"
}
```

---

### `GET /api/manager/router-names`

Router names across every protocol, from the first config file only. Useful for autocomplete. With `?server=<agent-id>`, from every config file of that agent. `409` when the file cannot be read.

```json
["my-app", "api"]
```

---

### `POST /api/setup/test-connection`

Test connectivity to a Traefik API URL during first-time setup. Accepts optional `user` and `password`. Requires authentication like every other `/api/` endpoint, and returns `403` once setup is complete.

```json
{ "url": "http://traefik:8080" }
```

---

### `POST /setup/test-crowdsec`

Test a CrowdSec LAPI URL and credentials during first-time setup. `404` once setup is complete, rate limited to 10/min.

```json
{ "url": "http://crowdsec:8080", "key": "..." }
```

---

### `POST /setup/test-git`

Test a git backup remote during first-time setup by running `git ls-remote`. `404` once setup is complete, rate limited to 10/min. Restricted by URL scheme (`https`, `http`, `ssh`, `git`) and by destination address, and git connects to the checked address.

```json
{ "repo_url": "https://github.com/you/traefik-backups.git", "username": "you", "token": "..." }
```

---

### `GET /api/ping`

Send a `HEAD` request to a route's domain from the TM server and return latency. Backs the route health check in the Routes tab. If the server drops the `HEAD` request, or answers it with 405, 501, 502, 503 or 504, the check is repeated once with a `GET` (the body is not downloaded) and that answer is used.

| Query param | Description |
|---|---|
| `url` | Full URL to ping (must start with `http://` or `https://`) |
| `fallback` | Optional second URL, tried when the first attempt fails |
| `servers` | Optional, repeatable. Two or more backend server URLs. Each is checked directly and the answer describes the pool, so a dead member reads as degraded instead of online |

```json
{ "ok": true, "latency_ms": 42, "status_code": 200 }
```

On failure: `{ "ok": false, "error": "Timeout", "latency_ms": null }`

With two or more `servers` the reply is `{ "ok": true, "state": "degraded", "source": "servers", "servers": { "up": 1, "total": 2 }, "down_servers": ["http://10.0.0.22:80"] }`. `state` is `up`, `degraded` or `down`; `ok` is false only when every server is down. Each server passes the SSRF guard on its own, and if any is unreachable for a reason that proves nothing (DNS failure, timeout) the pool is ignored and the route is checked through the proxy instead. Fewer than two `servers` is ignored.

A URL pointing at TM's own hostname, or at the configured self-route domain, short-circuits to `{ "ok": true, "latency_ms": 0, "status_code": 200, "self": true }` without a request. A successful fallback adds `"via_target": true`. Targets that fail the SSRF guard return `400`.

A 502, 503 or 504 from the proxy means down, and the fallback is tried before giving up. A redirect to a different host (a forward auth middleware answering before the backend) proves nothing about the backend, so the fallback is checked directly: an answer is up, a refused connection or no route is down, and an address Traefik Manager cannot resolve or reach in time returns `"ok": true` with `"unverified": true` and a `note` saying why.

---

### `POST /api/services`

Create or update a composite service without going through a route.

```json
{
  "name": "api-pool",
  "type": "weighted",
  "children": [
    { "kind": "manual",  "address": "10.0.0.10:80", "scheme": "http", "weight": 9 },
    { "kind": "service", "name": "canary-svc", "weight": 1 }
  ]
}
```

Each `manual` backend becomes its own child service named `<name>-backend-<n>`, so every row can
carry its own weight. A `service` backend is referenced by name and never copied, so changes to it
follow automatically.

`healthCheck` is accepted when `type` is `loadBalancer`: `{ "enabled": true, "path": "/up", "interval": "10s", "timeout": "3s", "unhealthyInterval": "1m", "method": "HEAD", "status": 204, "scheme": "https", "port": 8080, "hostname": "probe.local", "mode": "grpc", "followRedirects": false, "headers": { "X-Probe": "tm" } }`. Every field is optional; with no `path` Traefik probes the server root. `enabled: false` removes the block. Omit the key entirely and an existing health check is left untouched.

`streamBody` is accepted when `type` is `mirroring` (Traefik 3.8+): `true` writes it, `false` removes it, omitted leaves it unchanged.

`type` is `loadBalancer`, `weighted`, `mirroring` or `failover`. For `mirroring` use `percent`
instead of `weight`; the first backend is the one that serves. `failover` takes exactly two
backends and refuses a third with `400`. Pass `originalName` to rename a managed service, which
moves its children with it, along with every router and parent service that referenced the old
name, across all config files. `configFile` picks the file for a new service; an existing service is
always rewritten in the file it already lives in.

Send `originalName` with the same name to edit a service, and empty to create one: a taken name is then refused with `409`. Without the field, a service with that name and type is updated.

A rename keeps every setting of the service. `409` when the name of a new or renamed service is taken in any file, when a config file cannot be parsed, or when a generated child is still used elsewhere.

Pass `agent_id` to author on a remote agent instead of the Host. The service is written to that
agent's config files and its ownership is recorded against that server, so the same name can be
managed independently on the Host and on each agent.

Refuses with `409` if another service has that name, if one
of its generated children is still used elsewhere, or if that child name already belongs to another
service; with `403` when renaming something it does not manage; and with `400` for an invalid name,
type, a name that belongs to a TCP or UDP service, or a `service` backend that would make the
service reference itself, directly or through other services.

---

### `DELETE /api/services/{name}`

Delete a managed composite service and the child services it owns.

Refuses with `409` while a router still points at it or another service still lists it as a
backend. The response carries `inUseBy` (router names) and `parents` (service names). Send
`?force=1` to delete those routers, remove the service from those parents, delete any parent left
with no backends, and then delete the service; a generated child another service still uses is kept.
The response then lists what went under `deleted.routers` and `deleted.services`.

Also `409` while an `errors` or `tap` middleware sends to it, with the middleware names under
`middlewares`. `force` does not override this: change the middleware first.

Without `force`, also `409` while one of its generated children is still used elsewhere. `403` if
Traefik Manager does not manage it, `404` if it does not exist.

Pass `?agent_id=<id>` to delete on a remote agent.

---

### `POST /api/services/{name}/ownership`

Take over or release management of a composite service.

```json
{ "adopt": true }
```

Pass `?agent_id=<id>` to manage a service on a remote agent.

Records a ledger entry only. **No YAML is written**, so adopting a hand-written service leaves the
config file byte for byte unchanged. Once managed, routes pointing at the service can edit their
backends from the route form instead of being read only.

Settings inside the type block that Traefik Manager does not author, such as `sticky` and
`healthCheck` on a weighted service, are preserved on later saves.

Only `weighted`, `mirroring`, `failover` and `highestRandomWeight` services can be managed. Anything
else returns `400`, and an unknown name returns `404`.

```json
{ "ok": true, "owned": true }
```

---

### `GET /api/storage/status`

Whether the directories Traefik Manager writes to are writable. It writes and removes a temporary file
in the configuration, backup and dynamic config directories, so it reports what a real save would do
rather than what the permission bits claim. The result is cached for 30 seconds.

```json
{ "problems": [] }
```

An empty array means everything is writable. Otherwise each entry names the directory and the error:

```json
{ "problems": [
  { "label": "Configuration", "path": "/app/config", "error": "read-only file system" }
] }
```

---

### `GET /api/health`

Liveness probe. The only `/api/` endpoint that needs no authentication, so it can be used as a container healthcheck.

```json
{ "ok": true }
```

---

### `GET /api/traefik/runtime`

How Traefik Manager expects to reach Traefik in order to restart it. The Static Config editor uses it to tailor its "new entrypoints need a port mapping" guidance.

```json
{ "method": "proxy", "runtime": "docker", "container": "traefik", "proxy_too_open": false }
```

`runtime` is `docker`, `native` or `unknown`. With `RESTART_METHOD=poison-pill` it probes the Docker API and reports `native` when the container cannot be seen. `proxy_too_open` is returned for `proxy` and `socket`: `true` when the socket proxy also lists containers.

---

### `POST /api/tools/htpasswd`

Generate an APR1 hash for a basicauth middleware.

```json
{ "username": "admin", "password": "secret" }
```

```json
{ "ok": true, "hash": "admin:$apr1$..." }
```

The password is hashed as UTF-8 and can be up to 1,024 bytes. A username with `:` or a line break returns `400`.

---

### `POST /api/tools/digestauth`

Generate an MD5 hash for a digestauth middleware. `realm` is required as well.

```json
{ "username": "admin", "realm": "traefik", "password": "secret" }
```

```json
{ "ok": true, "hash": "admin:traefik:5f4dcc3b..." }
```

A username or realm with `:` or a line break returns `400`.

---

### `GET /api/geoip/status`

Whether GeoIP is enabled, whether a database is readable, and its vintage.

---

### `POST /api/geoip/lookup`

Resolve a batch of IPs. Set `aggregate` to get per-country counts instead of per-IP detail, which is what the Logs and CrowdSec maps use.

```json
{ "ips": ["1.2.3.4", "5.6.7.8"], "aggregate": false }
```

At most 5,000 addresses count.

Per-IP: `{ "enabled": true, "available": true, "results": { "1.2.3.4": { "country": "...", "country_code": "..." } } }`

Aggregated: `{ "enabled": true, "available": true, "counts": { "US": { "count": 2, "country": "United States" } }, "codes": { "1.2.3.4": "US" } }`

Duplicate and unresolvable addresses are skipped. When GeoIP is off, returns `{ "enabled": false, "available": false, "results": {} }` rather than an error.

---

### `POST /api/geoip/update`

Download the current DB-IP Lite country database. Rate-limited to 6/hour.

```json
{ "success": true, "db_month": "2026-08", "status": { } }
```

Returns `502` if the download fails or is not a complete GeoIP database. The old database then stays in place.

---

### `POST /api/plugins/install`

Install a Traefik plugin by pasting the YAML from its plugin page. `static_yaml` must contain an `experimental.plugins` (or top-level `plugins`) block and is merged into the static config. `settings` and `hash` are taken from the snippet, and a plugin that is already there keeps its `settings` when the snippet has none. `middleware_yaml` optionally creates the middleware that uses it.

| Field | Description |
|---|---|
| `static_yaml` | Required. The `experimental.plugins` snippet |
| `middleware_yaml` | Optional middleware to create alongside it |
| `middleware_file` | Dynamic config file for the middleware (default `plugin-middlewares.yml`) |
| `server` | Agent id, or empty for the Host |

```json
{ "static_yaml": "experimental:\n  plugins:\n    ...", "middleware_yaml": "...", "middleware_file": "dynamic.yml", "server": "" }
```

Returns `{ "ok": true, "plugins": ["name"] }`, plus `middleware_file` when one was written. Both files are written or none.

| Answer | When |
|---|---|
| `400` | Invalid YAML, no plugins block, a middleware snippet with `{{ }}` placeholders, a file that cannot be used, or a middleware without a config directory |
| `404` | Unknown agent, or no static config |
| `409` | Another middleware has the name, or a config file cannot be parsed |

---

## Middleware templates

Templates are reusable middleware snippets shown in the middlewares toolbar. They are stored on the Host and are not per-server.

### `GET /api/mw/templates`

```json
{ "templates": [{ "id": "uuid", "name": "Secure headers", "yaml": "headers:\n  ..." }] }
```

---

### `POST /api/mw/templates`

Create a template. `name` is required and truncated to 100 characters.

```json
{ "name": "Secure headers", "yaml": "headers:\n  sslRedirect: true" }
```

Returns `{ "ok": true, "template": { "id": "uuid", "name": "...", "yaml": "..." } }`.

---

### `PUT /api/mw/templates/{template_id}`

Update a template. `name` and `yaml` are both optional; only what you send is changed. `404` if the id is unknown, `400` if `name` is empty.

---

### `DELETE /api/mw/templates/{template_id}`

Delete a template. Succeeds even if the id does not exist.

Create, update and delete answer `409` when `templates.json` cannot be read. The file is left as it is.

---

## CrowdSec

### `GET /api/crowdsec/decisions`

List active CrowdSec decisions (bans, captchas, bypasses). Expired ones are filtered out. Ranges always have scope `Range`, also when CrowdSec holds them with scope `Ip`. Pass `?full=1` to force a full stream refresh instead of an incremental one. This is the whole list, 56,000 rows on a host with the community blocklist; the UI reads `/api/crowdsec/summary` and `/api/crowdsec/decisions/search` instead.

`503` when no LAPI URL is configured, or when there is no bouncer API key and no client certificate - `/v1/decisions` refuses the machine token. `502` when the LAPI cannot be reached.

**Response**

```json
[
  {
    "id": 1,
    "value": "1.2.3.4",
    "type": "ban",
    "duration": "3h59m",
    "scenario": "crowdsecurity/http-bf",
    "scope": "Ip",
    "origin": "CAPI"
  }
]
```

---

### `GET /api/crowdsec/summary`

Everything the CrowdSec tab draws, in one small response: decision counts, the decisions added by hand, and the retained alerts trimmed to the fields the UI uses. `?version=<v>` returns `{ "version": "<v>", "unchanged": true }` when nothing changed since that version, so a background refresh costs one tiny request. `?full=1` forces a full resync of both caches.

`503` when no LAPI URL is configured. Every other failure is reported inside the block it belongs to with `ok: false` and `error`, so a bouncer key without a machine login still gets decisions and a machine login without a bouncer key still gets alerts.

| Field | Notes |
|-------|-------|
| `version` | Changes when the active decision set or the alert set changes |
| `decisions.ok`, `decisions.error`, `decisions.stale` | `stale` says since when the cache is stale. The `X-CS-Stale` header has the same text in English and ASCII |
| `decisions.total`, `own`, `subscribed`, `wide` | Active decisions, the ones not from CAPI or lists, and the Range or Country scoped ones |
| `decisions.origins`, `decisions.types` | Counts keyed by lowercase origin and type |
| `decisions.rows`, `decisions.rows_more` | Decisions added by hand or from an unknown origin, newest first, at most 500 |
| `alerts.ok`, `alerts.error`, `alerts.status` | `status` is the upstream HTTP code |
| `alerts.limit`, `alerts.capped` | The alert limit and whether the read hit it |
| `alerts.rows` | Alerts trimmed to `id`, `uuid`, `scenario`, `scenario_version`, `events_count`, `capacity`, `leakspeed`, `simulated`, `machine_id`, `message`, `start_at`, `stop_at`, `created_at`, `source`, `meta`, plus `handled` when decisions were read |

```json
{
  "version": "3f9c1d2e8a7b6c5d",
  "decisions": { "ok": true, "error": "", "stale": "", "total": 56358, "own": 4, "subscribed": 56354, "wide": 0,
                 "origins": { "crowdsec": 4, "capi": 56354 }, "types": { "ban": 56358 }, "rows": [], "rows_more": 0 },
  "alerts": { "ok": true, "error": "", "status": 200, "limit": 500, "capped": false,
              "rows": [{ "id": 4, "scenario": "crowdsecurity/http-probing", "source": { "ip": "1.2.3.4" }, "handled": true }] }
}
```

---

### `GET /api/crowdsec/decisions/search`

One page of active decisions, filtered on the server. Same errors as `GET /api/crowdsec/decisions`.

| Query | Notes |
|-------|-------|
| `q` | Substring match over value, scenario, origin, scope and type |
| `origin` | `subscribed` (CAPI and lists), `own` (everything else), `byhand` (cscli and manual), or a literal origin |
| `type`, `ip`, `scenario` | Exact match |
| `page`, `per` | Page from 1, `per` 1-200, default 20 |

Own decisions come first, then newest first. `facet_totals.origin` and `facet_totals.type` count the rows matching only that filter plus `q`, which is what the filter chips show.

```json
{ "rows": [{ "id": 1, "value": "1.2.3.4", "type": "ban", "origin": "cscli" }],
  "total": 123, "page": 1, "pages": 7, "per": 20, "facet_totals": { "origin": 500, "type": 123 } }
```

---

### `GET /api/crowdsec/alerts`

List recent CrowdSec alerts. The default cap is 500, configurable with the `crowdsec_alert_limit` setting or `CROWDSEC_ALERT_LIMIT`; the applied cap is returned in the `X-CS-Alert-Limit` header, and `X-CS-Alert-Capped` is `1` when the result hit it. Served from a cache that is refreshed with the LAPI's `since` filter and fully resynced hourly; `?full=1` forces the full resync.

**Response**

```json
[
  {
    "id": 4,
    "created_at": "2026-05-28T10:00:05Z",
    "start_at": "2026-05-28T10:00:00Z",
    "stop_at": "2026-05-28T10:00:05Z",
    "source": { "ip": "1.2.3.4", "cn": "US", "as_name": "EXAMPLE" },
    "scenario": "crowdsecurity/http-bf",
    "events_count": 11
  }
]
```

---

### `POST /api/crowdsec/decisions`

Add a decision - ban, captcha or bypass an address or range. Written to the LAPI as an alert, using the machine
credentials when configured, otherwise the bouncer API key.

| Field | Type | Notes |
|-------|------|-------|
| `value` | string | **Required.** IP or CIDR range. A range gets scope `Range`, a single address (also `/32` and `/128`) scope `Ip` |
| `type` | string | `ban` (default), `captcha` or `bypass` |
| `duration` | string | Go duration, default `24h` |
| `reason` | string | Defaults to `manual ban from Traefik Manager` |

```json
{ "value": "203.0.113.10", "type": "ban", "duration": "24h", "reason": "brute force" }
```

Returns `{ "ok": true }`. Errors: `400` when `value` is missing or not an IP address or range (names, countries and AS numbers are refused, nothing is sent to CrowdSec) or `type` is not one of the three,
`503` when CrowdSec is not configured, `502` when the LAPI call fails (commonly missing write permission).

### `DELETE /api/crowdsec/decisions/{id}`

Unban / remove a decision by ID.

**Response**

```json
{ "ok": true }
```

Returns `503` with `{"error": "CrowdSec not configured"}` when CrowdSec is not configured, and `500` with `{"error": "Failed to delete decision"}` when the LAPI call fails.

---

## Agents

Manage remote TMA agents registered in TM.

### `GET /api/agents`

List all registered agents. The agent API key, the Traefik API password, the CrowdSec secrets and the git token are redacted to `***`. Credentials in `traefik_api_url`, `crowdsec_lapi_url` and `git_backup_repo` read back as `***@`, also in an address without `http://`; send them back unchanged to keep the stored URL (an edited masked URL gets `400`).

**Response**

```json
{
  "agents": [
    {
      "id": "uuid",
      "name": "Server 2",
      "url": "https://server2.example.com:8090",
      "api_key": "***",
      "created_at": "2026-01-01T00:00:00+00:00",
      "traefik_api_url": "http://traefik:8080",
      "config_path": "/app/config"
    }
  ]
}
```

---

Every request that changes an agent answers `409` and saves nothing while `agents.json` cannot be read or parsed, or while the encryption key cannot be used.

---

### `POST /api/agents`

Register a new agent. `name` and `url` are required, and most other agent fields can be set here. `traefik_api_user`, `traefik_api_password`, `traefik_insecure_skip_verify`, `backup_dir`, `domains`, `visible_tabs`, `git_host_backup`, `git_host_branch`, `tma_port` and `tma_rate_limit` are `PUT`-only; everything not sent takes its default. TM generates the API key and returns it once as `api_key_raw` - store it immediately, it is never returned again.

`install_method` records which path added the agent: `"cli"` for the tm CLI install, `"manual"` for the compose generator. Anything else is stored as `"manual"`.

Needs a [confirmation](#confirmation).

**Request body**

```json
{
  "name": "Server 2",
  "url": "https://server2.example.com:8090",
  "install_method": "cli"
}
```

`400` when `name` or `url` is missing, when the URL has no `http://` or `https://` scheme, or when it has a scheme but no host. The message names which of the three it is.

**Response**

```json
{
  "ok": true,
  "agent": {
    "id": "uuid",
    "name": "Server 2",
    "url": "https://server2.example.com:8090",
    "api_key_raw": "the-plaintext-key-shown-once",
    "api_key": "***"
  }
}
```

---

### `PUT /api/agents/{id}`

Update an agent's config fields (name, URL, paths, restart method, Traefik API basic auth, CrowdSec, git backup, visible tabs, `install_method`). Send only the fields you want to change. Secrets sent as `""` or `"***"` keep their stored value, including `traefik_api_password`. A kept secret follows the same rules as `POST /api/settings` when `traefik_api_url`, `crowdsec_lapi_url` or `git_backup_repo` changes. `name` is trimmed to 100 characters.

Changing `url` (after trimming and dropping trailing slashes) needs `current_api_key`, the agent's current API key, in the same request. It is not stored and is ignored when the URL is unchanged.

`403` with `code` `agent_key_required` (no key sent) or `agent_key_invalid` (wrong key), and nothing is saved. `429` after 10 wrong keys per hour from one address for one agent. `404` for an unknown id. `400` for an empty `name`, for a `url` with no scheme or no host, or if the git branch collides with the Host's or another agent's.

::: warning
`traefik_api_password` is stored unencrypted in `agents.json`. The agent API key, CrowdSec API key, CrowdSec machine password and git token are all encrypted; this one is not.
:::

---

### Post-quantum only for an agent

| `pq_link` in `GET /api/agents` and `PUT /api/agents/{id}` | |
|---|---|
| `require` | The key is only sent over post-quantum encryption. Needs an `https://` address |
| `allow` | Older encryption is accepted too |
| Any other value in `agents.yml` | Counts as `require` |
| Not there | Not decided yet, see [Encryption to the agent](agent.md#encryption-to-the-agent) |

With a new `url` TM looks at the new address first, without the key, and decides again. When there is something to say, the answer has `pq_link` (empty: not decided yet) and `link_note`, the sentence about it. An address that does not answer keeps `require`. Does the new address offer less than `require`, or use HTTP, the answer is `409` with `code` `weaker_link` and the reason, and nothing is changed. Send `pq_link` `allow` with the new `url` to accept it. Calls to an agent that is refused answer `502` with `reason` `not_post_quantum`. Nothing was sent then.

---

### `DELETE /api/agents/{id}`

Remove an agent from TM, along with the Host's per-agent git clone at `{BACKUP_DIR}/git-agent-<id>` and that agent's `disabled_routes` and `managed_middlewares` entries in `manager.json`. Does not stop the agent service on the remote server.

While a change to post-quantum only waits for its answer on this agent: `409` with `code` `pq_waiting` and `seconds`. With `may_force` `true` the agent is out of reach, and the same call with `"force": true` removes it. The change then stays as it is there.

Idempotent: an unknown id returns `200` with `{"ok": true}`, not `404`. Needs a [confirmation](#confirmation), sent as a JSON body.

---

### `GET /api/agents/{id}/health`

Check connectivity to an agent by calling its `/health`.

**Response**

```json
{ "ok": true, "latency_ms": 12, "version": "2.0.0", "status": 200, "link": "pq", "curve": "X25519MLKEM768" }
```

This call never carries the key of the agent and always uses a new connection. For an `https://` address it says what that connection used: `link` is `pq` or `classic`, `curve` the key exchange. When the agent is post-quantum only and its address is `classic`, `ok` is `false` and `reason` is `not_post_quantum`.

If the agent is unreachable, `ok` is `false`, `latency_ms` is `-1` and `error` names the cause, such as `connection refused`, `DNS name agent.example.com does not resolve`, `connection timed out` or `TLS handshake failed (wrong version number)`. A certificate Traefik Manager does not trust returns `TLS verification failed - the agent certificate is not trusted by Traefik Manager` with the verification reason in parentheses, such as `self-signed certificate` or `unable to get local issuer certificate`. An agent URL that answers with a redirect returns `ok: false` with an error asking for the final URL; redirects are not followed.

---

### `POST /api/agents/{id}/rotate-key`

Generate a new API key for an agent. The new key is returned once as `api_key_raw`. Needs a [confirmation](#confirmation).

```json
{ "ok": true, "agent": { "id": "uuid", "api_key": "***", "api_key_raw": "the-new-key" } }
```

The old key stops working immediately, so the agent is unreachable until its `TMA_API_KEY` is updated and it is restarted.

---

### `GET /api/agents/{id}/routes`

Routes and middlewares on that agent, in the same shape as [`GET /api/routes`](#get-api-routes) - built from the agent's config files and enriched from its Traefik API. Route objects are identical to the Host's, so a client can render either without special-casing.

```json
{
  "apps": [ /* Route[] */ ],
  "middlewares": [ /* Middleware[] */ ],
  "configErrors": [ { "file": "Agent Traefik API", "error": "..." } ],
  "services": { "http": [], "tcp": [], "udp": [] }
}
```

If the agent's Traefik API is unreachable, routes from its config files are still returned and the failure appears in `configErrors`. Config files that fail to parse are listed there too, as on [`GET /api/routes`](#get-api-routes).

If the agent itself cannot be reached, returns `502` with an `error` that names the cause, such as `Cannot reach agent (connection refused)` or `Cannot reach agent (DNS name agent.example.com does not resolve)`. A certificate Traefik Manager does not trust returns `TLS verification failed - the agent certificate is not trusted by Traefik Manager` with the verification reason in parentheses. An agent that accepts the connection but does not answer in time returns `504`.

---

### `GET /api/agents/{id}/cert-resolvers`

Cert resolver names to offer in the route form for that server.

```json
{ "resolvers": ["letsencrypt", "cloudflare"] }
```

Collected from the resolvers already used by that server's routers (via its Traefik API), anything in its static config when mounted, and the agent's optional `cert_resolver` field. An agent therefore does not need its static config mounted to offer resolvers.

---

### Agents with one config file

An agent from 1.17.0 on says whether it serves one file or a folder. An older one does not, so one listed file counts as its only file, also in a folder. This holds for routes, middlewares, TLS options and plugin middlewares:

| `configFile` | Agent from 1.17.0 on, one file | Older agent, one listed file |
|---|---|---|
| The listed file, `dynamic.yml` or none | Saved in the listed file | Saved in the listed file |
| Another name | Saved in the listed file | `409`, nothing is changed |

A service always goes into the listed file. A git restore writes only the listed file and names the others in `skipped`. A plugin install without `middleware_file` means `plugin-middlewares.yml`, which counts as another name on an older agent.

---

### `/api/agents/proxy/{id}/{path}`

Proxy a request to the agent's API. TM injects the `X-Api-Key` header, so a browser or the mobile app reaches an agent without ever holding its key.

Accepts `GET`, `POST`, `PUT`, `DELETE` and `PATCH`. Method, query string and body are forwarded; the agent's status code and JSON body come back as-is. An answer that is not JSON, for example the error page of a proxy in front of the agent, comes back as `{ "ok": false, "error": "..." }` with its error status, or `502` when it was not an error.

The agent's `keys` endpoints need a session: a valid TM API key gets `403`. Creating an agent key needs a [confirmation](#confirmation).

A successful `POST` to `static` can also carry `warnings`, as for [`POST /api/static/config`](#post-api-static-config).

A `POST` to `configs` replaces a whole file. On an agent with one config file `name` must be that file, `dynamic.yml` included. Else `409`, `code` `single_config_file`, and nothing is sent.

Of the agent's response headers only `X-CS-Stale`, `X-CS-Alert-Limit` and `X-CS-Alert-Capped` are passed back.

For example, `GET /api/agents/proxy/abc123/traefik/routers` proxies to `GET https://agent-host:8090/api/traefik/routers`.

A successful write to the agent's config, route, middleware, static or backup paths also triggers that agent's git backup push, when configured.

Returns `404` for an unknown agent, `502` if the agent cannot be reached or its TLS certificate is not trusted by TM (the `error` names the cause, as for [`GET /api/agents/{id}/routes`](#get-api-agents-id-routes)), `504` if it times out, and `500` for any other proxy error.

See the [Agent API Reference](api-agent.md) for every endpoint an agent exposes.

---

## OpenAPI spec

The raw OpenAPI 3.1 spec is available from your instance at:

```
https://your-tm-url/openapi.yaml
```
