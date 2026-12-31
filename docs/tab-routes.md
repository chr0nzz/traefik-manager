# Routes Tab

The **Routes** tab is the main management interface. It lists every route defined in your dynamic config files and lets you create, edit, and delete them.

## What it shows

- Route name, rule, target host:port, protocol
- TLS / cert resolver status
- Entry points and attached middlewares
- A status dot: red or yellow when Traefik reports a router error or warning, otherwise the result of the background reachability check (green up, yellow degraded or unconfirmed, red down, grey not checked yet). Hover for the reason and when it was checked
- Hosts and targets, each with a copy button
- A detail panel with the traffic flow, router, TLS, middleware and service data, and [which key exchange clients used](post-quantum.md#what-the-traffic-used)

## Empty state

With no routes yet the tab shows an **Add Route** prompt instead of a blank grid. When a search or filter matches nothing, it shows "No routes match your filters".

## Filtering

| Filter | Values |
|---|---|
| Search | Route name |
| Domain | Every domain found in your route rules |
| Status | All / Active / Inactive |
| Protocol | All / HTTP / TCP / UDP |

The heartbeat button pings every enabled HTTP route that has a concrete host right now and sets each card's status dot from the answer. A route with more than one backend server has each server checked, so one dead member reads as degraded rather than online. The next background check replaces it. The schedule is set under Settings - Notifications - Route checks.

## Views

Toggle between **grid** (default) and **list** view with the button in the filter bar. List view is a compact table: Status, Protocol, Name, Service, Domain / Rule, Target, Entry Points, Middlewares, Actions.

In grid view the name sits on the top line with small glyphs for anything worth flagging - a padlock for TLS, an open amber padlock without it, a cube for provider-managed routes, a pause for disabled ones, and a warning shield for `insecureSkipVerify`. Below it are the route's hosts and its backend target, each with a copy button; a route matching several hosts shows the first two and a `+N` you can hover for the rest, and a load-balanced route marks its target with the extra backend count. Entry points, middlewares, and the service name run along the footer. **More**, **Edit**, and an enable/disable toggle appear as a rail in the top right on hover, and clicking anywhere else on the card opens the detail panel.

The config file chip appears in the footer only when your routes span more than one file.

## Detail panel

Routes with the same name, in several files or as HTTP, TCP and UDP, are separate everywhere: details, dashboard, route map and bulk actions. A link that knows only the name, for example from a service or a CrowdSec alert, opens the route when one fits. When several fit, it opens this list filtered by the name.

**Use a service** lists services from every provider, not just your own config files, the same way
the middleware picker already does. Your own services come first under `This config`; the rest are
grouped by provider and marked read only, since Traefik Manager cannot edit them. Picking one writes
the qualified name, for example `whoami@docker`, and the route stops resolving if that provider ever
stops publishing it.

`noop@internal` is in that list for HTTP routes. Use it for a router whose whole job is a middleware,
such as a redirect: Traefik answers these itself, so there is no backend to check and the route is
not health checked. Traefik has no noop service for TCP or UDP.

### Wrong backend port on a Docker service

Without a port label, Traefik sends traffic to the lowest port the container exposes (Owncast: `1935` instead of `8080`). Picking a service from another provider shows the address Traefik uses.

| Fix | How |
|---|---|
| **Use another port** | Next to the address. Switches to **Build backends** with the scheme, IP and port filled in. Type the right port and save. The route gets its own `<name>-service`. HTTP, TCP and UDP |
| Container name | Replace the IP with the container name when Traefik shares a Docker network with it. The IP changes when the container is recreated |
| Port label | Set `traefik.http.services.<name>.loadbalancer.server.port=8080` on the container and keep **Use a service** |

Route, service and middleware names accept anything Traefik does, except `@ / , : { }` and names over 100 characters. Spaces and brackets are fine.

Click a card, or **More - View Details**. The panel shows a traffic flow diagram (entry points, router, service), then Router Details, TLS, Middlewares and Service sections, filled from the Traefik API where it is reachable. Middleware chips open the middleware they name.

| Section | Traefik 3.8 rows, shown when set |
|---|---|
| Router Details | Router timeouts |
| Service | Backend timeouts, backend server name (SNI), backend certificate names |

When Traefik is not serving the route, a banner says why: the API is unreachable, Traefik has loaded nothing at all from the file provider (usually the two containers do not share the config path, or `providers.file` is not watching it), or Traefik is serving other file routes but not this one.

If the routes cannot be loaded for the selected server at all, the Routes and Middlewares grids are emptied and a banner names that server and the error, so nothing left on screen belongs to the server you switched away from.

**More** also offers **Open** (for a simple `Host()` route), **Clone**, **Raw YAML**, and **Delete**.

## App icons

Enable **Settings - Interface - Routes - Show app icons** to put an app icon next to each route name, in grid and list view. It is **off by default** and stored server-side in `manager.json` under `ui_prefs`, so it applies to every browser and session, on the Host and on agents.

Icons use the same source and per-route overrides as the [Dashboard](tab-dashboard.md#icon): the slug is auto-detected from the route or service name and Traefik Manager fetches it once from the selfh.st icon set and serves it itself, and any custom icon you set on a Dashboard card (a slug or a Custom URL) is used here too. An icon that cannot be resolved falls back to a two-letter monogram in grid view, and to nothing in list view.

## Creating a route

Click **Add Route** in the top bar. Fields marked with a protocol apply to that protocol only.

| Field | Description |
|---|---|
| Protocol | HTTP, TCP, or UDP |
| Route / Service Name | Unique identifier, used as the router and service key in the config file. Saving a new or renamed route under a name another route of the same protocol already uses, in any config file of that server, is refused |
| Rule Mode | *(HTTP)* **Simple** (default) builds a `Host()` rule from the Subdomain + Domain chips. **Advanced rule** takes any valid Traefik rule (`PathPrefix`, `HostRegexp`, compound rules with `&&` / `\|\|`). A route opens in Simple only when the simple form can write its rule back exactly; any other rule opens in Advanced. The two are kept apart: the Advanced field always holds the route's rule as it is, and only the mode selected when you save is written, so switching to Simple and back never changes the rule. Simple mode warns when the rule does not fit it, since saving there replaces it. The rule field grows to show a long rule in full and can be resized; Enter still saves the route. |
| Subdomain + Domain(s) | *(HTTP, Simple mode)* The chip list combines the Domains from Settings - Connection with domains auto-detected from your existing routes, and a **+** chip takes any other domain on the spot. Clicking a domain switches the route to it; Ctrl or Shift click selects more than one, and clicking a selected chip deselects it. A route needs at least one domain when you save, unless the Subdomain is a full hostname. Each chip has an **x**: on a Settings domain it removes that domain from Settings - Connection - Domains and saves it, on a **+** domain it just drops the chip. A domain that only comes from an existing route shows a lock instead, with a tooltip naming the route that keeps it. Several domains generate a multi-host rule: ``Host(`sub.d1.com`) \|\| Host(`sub.d2.com`)``. A Subdomain containing a dot is used as the full hostname. The domain list is a form convenience - it never affects your Traefik configuration. |
| Rule (SNI) | *(TCP)* A raw SNI rule, e.g. ``HostSNI(`db.example.com`)``. Use ``HostSNI(`*`)`` to match all TLS, or leave it empty for passthrough. |
| Backend | **Build backends** (default) - backend rows for a service this route owns. **Use a service** - point the router straight at a service already defined in your config, with no service of its own; see [Shared services](#shared-services) |
| Backends | *(HTTP)* One row per backend: its kind (**IP : Port** or **Service**), its scheme, the address or service, and a weight once there is more than one row |
| Target IP / Host + Port | *(TCP, UDP)* Backend server to forward to |
| Entry Points | Chips fetched from the Traefik API - click to toggle. `websecure` (or `https`) is pre-selected for HTTP. UDP is single-select. Falls back to a text input if the API returns no entry points. |
| Middlewares | Chips from the Traefik API and your config files - click to toggle. HTTP routes offer HTTP middlewares; TCP routes offer TCP middlewares (`ipAllowList`, `inFlightConn`). Falls back to a text input only when neither source yields any. |
| Scheme | `HTTP`, `HTTPS` or `h2c` - the scheme Traefik uses to reach your backend. Use `HTTPS` when the backend serves TLS itself, and `h2c` for cleartext HTTP/2, which Traefik 3.7.13 and later reach only through this scheme. On HTTP routes it sits on each backend row; on TCP and UDP it is a single field. |
| Pass Host Header | *(HTTP)* Enabled by default. Disable if the backend needs to see its own hostname instead of the original `Host` header; writes `passHostHeader: false` on the service. |
| TLS Mode | *(TCP)* **No TLS**, **TLS** (reveals Cert Resolver), or **Passthrough**, which writes `tls.passthrough: true` |
| Cert Resolver | *(HTTP, TCP)* **No TLS** (default, HTTP) omits the `tls` key; a **named resolver** issues a certificate via ACME; **None (external / custom cert)** writes `tls: {}` for certificates managed in `tls.yml` or elsewhere. Named resolvers come from the Cert Resolver field in Settings plus your static config's `certificatesResolvers`, so a custom resolver needs no re-typing. A remote agent contributes its own resolvers. |
| Request wildcard certificate | Appears once TLS is on. Adds a `tls.domains` block, prefilled with `main: yourdomain.com` and `sans: *.yourdomain.com` from the selected domain. While both still hold those prefilled values, switching the domain refills them from the new one; once you edit either field, your values are kept. Both are editable, so a route can pre-issue any certificate: put one domain per line under Extra domains. The form edits the first `tls.domains` entry and keeps the others. A wildcard needs a DNS challenge resolver (Cloudflare, Route 53, etc.). |
| TLS Options Profile | Appears once TLS is on. Assigns a named `tls.options` profile from the [TLS Options tab](tab-tls-options.md) to this router. Leave blank for Traefik's defaults. |
| Skip TLS Verification | *(HTTP)* Adds `insecureSkipVerify: true` on a `<service>-transport` serversTransport, for backends with self-signed certificates (Proxmox, Kasm). Flags the card with a warning shield. |
| Backend server name (SNI) | *(HTTP)* Adds `serverName` on the same `<service>-transport`. Traefik sends it as SNI and checks the backend certificate against it, for backends that pick their certificate by name or serve one issued for a different name than the target address. Leave it empty to remove the key. |
| Router timeouts | *(HTTP, Traefik 3.8+)* Replaces the entry point's `respondingTimeouts` for this route. The read timeout must not be longer than the write timeout. Leave the write timeout empty or `0` on routes that stream responses. |
| Backend timeouts | *(HTTP, Traefik 3.8+)* `readTimeout` and `writeTimeout` under `forwardingTimeouts` on the `<service>-transport`: the connection to the backend closes when nothing is read or written for that long. |
| Backend certificate names | *(HTTP, Traefik 3.8+)* One per line, written as `peerCertSANs` on the same transport. A value with a colon is matched as a URI, anything else as a DNS name. |
| Backend TLS versions | *(HTTP, Traefik 3.7+)* `minVersion` and `maxVersion` on the same transport. Before Traefik 3.7.22, and on 3.8.0 and 3.8.1, set a maximum too. |
| Backend cipher suites | *(HTTP, Traefik 3.7+)* One per line, written as `cipherSuites` on the same transport. Only applies to TLS 1.0-1.2. |
| Backend curve preferences | *(HTTP, Traefik 3.7.22+ or 3.8.2+)* One per line, written as `curvePreferences` on the same transport, e.g. `X25519MLKEM768`. A minimum of TLS 1.3 or only post-quantum curves refuses backends that do not support them. The [post-quantum presets](post-quantum.md#presets) fill it in one click. |
| Security headers preset | *(HTTP)* Generates a tool-managed `<route>-headers` middleware and attaches it. See [Security headers preset](#security-headers-preset). |
| Optimize for streaming | *(HTTP)* Sets long `forwardingTimeouts` and forces `passHostHeader`, for media servers. See [Streaming preset](#streaming-preset). |
| Config File | Shown when multiple config files are mounted (`CONFIG_DIR` / `CONFIG_PATHS`). Pick an existing file, or **+ New file…** to name one - it is created in `CONFIG_DIR`, with `.yml` added if you omit it. |

UDP routers have no rule: they route by entry point only.

::: warning A route with TLS does not answer plain http
A router with a `tls` block only matches HTTPS connections. Plain http on an entry point such as `web` gets `404 page not found`, even when that entry point is listed on the route. For an http-only route, for example behind another reverse proxy, set Cert Resolver to **No TLS**. The form warns when TLS is on and a plain http entry point (port 80, or named `web` or `http`, with no TLS or redirect of its own) is selected.
:::

### Option tabs

On HTTP routes, the fields after Pass Host Header sit in tabs. TCP routes have their own tabs after the TLS mode. UDP routes have no tabs.

| Tab | Fields |
|---|---|
| Backend TLS | Skip TLS Verification, Backend server name (SNI), Backend certificate names, Backend TLS versions, cipher suites, curve preferences |
| Timeouts | Router timeouts, Backend timeouts, Optimize for streaming |
| Headers | Security headers preset |
| Certificate | Request wildcard certificate, Cert Resolver, TLS Options Profile |

| TCP tab | Fields |
|---|---|
| Backend TLS | Connect to the backend with TLS, Backend server name (SNI), Skip TLS Verification, Backend certificate names, Backend TLS versions, cipher suites, curve preferences. Hidden in **Passthrough** mode |
| Timeouts | Dial timeout, keep-alive interval, termination delay (negative for no deadline) |
| PROXY protocol | Off, version 1 or version 2. The backend must expect it |

The TCP tabs write a `<name>-transport` serversTransport under `tcp` and link the service to it. Clearing every field removes it. A transport you made yourself under that name is linked but never changed. Client certificates, CA files and SPIFFE set on the transport outside Traefik Manager are kept, and the Backend TLS tab says so. Deleting or renaming the route removes its transport when no other service uses it.

| Behaviour | |
|---|---|
| Dot | Shown on a tab when a field in it has a value |
| New route | All tabs closed |
| Edit or clone | Opens the first tab with a value |
| Click the open tab | Closes it |
| Disabled tab | Every field in it needs a newer Traefik; the tab shows the version |
| Hidden tab | Nothing in it applies, for example Backend TLS when the route uses a service |
| Saving | Fields in closed tabs are saved too |

## Editing a route

Click the pencil icon on any route card, or open the detail panel and click **Edit**.

Saving rewrites only the parts the form owns: the rule, entry points, service reference, middlewares and TLS on the router, and the backends, `passHostHeader` and the insecure-TLS transport on the service. Sticky sessions, health checks and router `priority` are written when the form manages them - see [Multiple backends and load balancing](#multiple-backends-and-load-balancing). Anything else you wrote by hand is preserved, including your own `serversTransport`, and an existing route keeps the service name it already points at rather than being renamed to `<name>-service`.

::: warning Advanced service types
If a router points at a `weighted`, `mirroring`, `failover` or `highestRandomWeight` service that Traefik Manager does not manage, that service is left untouched, so editing the target field in the route form has no effect on it. Edit it on the [Services tab](tab-services.md), which can also take over managing it. A composite Traefik Manager wrote itself is editable straight from this form. A service referenced by a composite, whether or not a router also points at it, is never removed when a route is deleted or disabled.
:::

## Raw YAML editor

**More > Raw YAML** opens the route as YAML: its router, its service, and the `serversTransports`, middlewares and TLS options it references. Names complete as you type - services after `service:`, middlewares under a `middlewares:` list, entry points, cert resolvers and transports - and only names that exist in this install are ever offered. There is no Traefik schema behind it, so nothing invents a field.

Definitions the route references may live in another file. Those are shown too, with a line above the editor naming each one and its file.

Saving follows the file each section came from:

- A definition in the route's **own file** is saved with the route, no questions asked.
- A definition in **another file** that you did not change is left alone and never copied into the route's file.
- A definition in **another file** that you did change prompts first, naming the file and every route that uses it. Confirm and it is written back to the file that owns it; cancel and only the route is saved.

The save is also refused when the YAML points at something that does not exist. A router naming a middleware, service or TLS option, a service naming a `serversTransport`, a `chain` listing a middleware, or an `errors` middleware naming a service, that is defined in no config file stops the save and says which name is wrong - a typo like `https-redirects@file` for `https-redirect@file` never reaches disk. Names carrying another provider, such as `crowdsec@docker`, are left to Traefik, and `options: default` needs no definition. Only what the save writes is checked, so a chain that is already broken in another file and that you did not touch never blocks an unrelated edit.

Renaming is handled in two ways, depending on what you changed:

- Change a definition's **key alone**, leaving the router still pointing at the old name, and the save is refused - it would orphan the definition. Rename it on the [Middlewares tab](tab-middlewares.md).
- Change the **key and the reference together**, and if the body is unchanged the editor asks first, because this does not rename anything: it creates a copy under the new name in this route's file and leaves the original where it is, still used by whatever else uses it. The prompt says so and counts those routes. Change the body as well and it is treated as a new definition, with no prompt.

**Saving at all** is refused when one of the files involved is read-only, or changed on disk after you opened the editor. Nothing is written in either case, not even the route.

A definition shown from another file that itself points at something missing - a `chain` listing a middleware that is gone - is flagged in red above the editor when you open it. It does not block the save, since you did not cause it and the save does not write that file.

**Deleting** a block that belongs to another file only removes it from this view. A route's editor never deletes a definition other routes may depend on.

Every file that changes is backed up first, and dependencies are written before the route, so a router is never pointing at a definition that does not exist yet. Comments, anchors and the rest of the file stay as they are. When a save would break or lose something, it is refused with the file, the line and the reason. TLS options are shown as a reference only - they are managed on the [TLS Options tab](tab-tls-options.md).

Remote agents behave the same way. An agent older than v1.15.0 does not collect referenced definitions at all, so its route YAML holds just the router and service, as it did before.

The Traefik 3.8+ fields appear when the server runs Traefik 3.8 or newer, or when the route already uses them. Older versions reject a config file that contains them.

## Security headers preset

The **Security headers preset** toggle in the HTTP route form generates a middleware that sets a `Permissions-Policy` and the common security headers, so you don't have to hand-write one. It works on the Host and on remote agents alike - on an agent the middleware is written to that agent's config. When enabled on save it:

- creates a middleware named `<route>-headers` under `http.middlewares` and attaches it to the router, and
- records ownership in `manager.json` under [`managed_middlewares`](./manager-yml#managed-middlewares) so the tool knows it created it.

The generated middleware is a **normal, visible, editable file middleware** - it appears in the [Middlewares tab](./tab-middlewares) like any other and you can hand-tune it there.

**Toggles:**

- **Permissions-Policy** - each browser feature (`geolocation`, `camera`, `microphone`, `fullscreen`, `autoplay`, `payment`, `usb`, `display-capture`, `accelerometer`, `gyroscope`, `magnetometer`) can be set to **self** (only your site), **all** (any site), or **block**. The default allows `self` for the first five and blocks the rest, written via `customResponseHeaders` so it stays version-independent.
- **HSTS** - `stsSeconds: 31536000` + `stsIncludeSubdomains` (force HTTPS for a year).
- **Content-Type nosniff**, **Frame deny** (anti-clickjacking), and a **Referrer-Policy** selector, defaulting to `strict-origin-when-cross-origin`.

**Round-trip and safety:**

- Re-opening the route reads the middleware back into the toggles. If you have hand-edited `<route>-headers` beyond what the toggles can represent, the form shows it as **custom** and leaves your content untouched - change any toggle to regenerate it, or turn the preset off to remove it.
- Turning the preset off removes the `<route>-headers` middleware, detaches it from the router, and clears the ledger entry - but only if the tool created it.
- If a middleware named `<route>-headers` already exists and was **not** created by the preset, the save is refused with a clear message so a hand-authored middleware is never overwritten. Rename or remove it first.
- Renaming a route moves its `<route>-headers` middleware to match the new name.

The preset is driven entirely by the route form. Clients that do not send its fields - the mobile app, your own API calls - leave the middleware exactly as it is.

## Streaming preset

The **Optimize for streaming** toggle tunes an HTTP route for media servers (Jellyfin, Emby, Plex), where long transcodes otherwise time out and seeking breaks. Available on the Host and on remote agents. On save it:

- sets `forwardingTimeouts` on the service's `<service>-transport` serversTransport (`responseHeaderTimeout: 0s` - unlimited, so long transcodes aren't cut off - plus a `dialTimeout` and `idleConnTimeout`), and
- forces `passHostHeader` on.

```yaml
serversTransports:
  jellyfin-transport:
    forwardingTimeouts:
      dialTimeout: "30s"
      responseHeaderTimeout: "0s"
      idleConnTimeout: "90s"
```

It shares the same `<service>-transport` as [Skip TLS Verification](#creating-a-route), so the two compose: turning one off leaves the other's key in place, and the transport is removed only when both are off. Turning streaming off removes just those three timeouts. Other timeouts such as `readTimeout`, and any values that differ from the preset, are kept, and the toggle only shows on when all three match.

Streaming works best **without response buffering** - if a `buffering` or `compress` middleware is attached to the route, the form warns you to remove it. Entry-point `respondingTimeouts` are global and static, so they are not changed here; adjust them in the [Static Config editor](./static) if long transcodes still cut off.

Like the headers preset, streaming is written only from the route form; other clients leave the transport untouched.

## Multiple backends and load balancing

An HTTP, TCP, or UDP route can point at more than one backend. Click **Add backend** under the target fields to add another server; Traefik load-balances across them (`loadBalancer.servers`). Route cards show a **+N** badge when a route has more than one backend.

For HTTP routes, each backend row is either an **IP : Port** or an existing **Service**. With only
IP:Port rows the route keeps a plain `loadBalancer`, byte for byte as before. The moment any row
references a service, and there is more than one row, a weight field appears on every row and a
**Combine backends as** selector picks how they combine - Weighted, Mirroring or Failover. Each IP:Port row then becomes its own
child service named `<route>-backend-<n>`, so a 90/10 split between two raw addresses works, and a
referenced service is stored by name, never copied. Removing the service rows again reverts the
route to a plain `loadBalancer` and removes the generated children.

For HTTP routes, the **Load balancing** section adds:

| Option | Writes | Notes |
|---|---|---|
| Sticky sessions | `loadBalancer.sticky.cookie` | Pins a client to one backend via a cookie. Cookie name, `secure` and `httpOnly` are optional. |
| Health check | `loadBalancer.healthCheck` | Path is required; interval and timeout take a number plus `ms`, `s`, `m` or `h`. A bare number is read as seconds. |
| Router priority | `router.priority` | Higher wins when several routers match the same request. Negative values are allowed, which is how you make a wildcard catchall lose against every explicit route. `0` means unset and is not written. Also available for TCP routes. |

These round-trip on edit, so reopening a route shows the backends and settings it already has.

Every route needs at least one backend host. A save that does not supply one is rejected rather than written, so a route can never end up pointing at an empty address.

::: tip Older clients are safe
The mobile app and older cached pages post only a single target. Saving from one of those updates the first backend only - additional backends, sticky sessions, health checks, and priority are preserved rather than wiped.
:::

## Shared services

Several routers can point at the same service - a native Traefik pattern, useful when one backend needs different middlewares per hostname (an internal name with no auth, an external one behind Authelia) or when an edge Traefik fans several domains into the same downstream instance (#125).

Switch the **Backend** toggle to **Use a service** and pick any service from your config files. The route then writes only a router with `service: <name>`; that route never creates, modifies, or deletes the service block. The picker lists file-provider services for the active server across all config files.

Behavior worth knowing:

- Deleting or disabling a route never removes a service another router still references.
- Deleting the route that originally created a shared service keeps the service as long as another router points at it.
- Editing a route that references a shared service keeps the reference; backends, sticky sessions and health checks are managed where the service is defined - through the route that owns it, or in YAML.
- Older clients editing a referenced route cannot convert it into an owned service - the reference is preserved server-side.
- Hand-written cross-provider references such as `service: whoami@docker` are preserved on edit. **Use another port** is the only way the form turns one into an owned service.

## Deleting a route

Open **More - Delete** on the route card and type the route's name to confirm. Deleting several routes at once asks for how many instead. The route's service entry is removed with it, unless another router still references it. The `<service>-transport` `serversTransport` that traefik-manager generated for that service goes too, unless another service or a disabled route still points at it.

## Entrypoint middlewares

When a static config is readable (`STATIC_CONFIG_PATH`, or the path set under **Settings - System Monitoring - File Paths**), traefik-manager reads `entryPoints[name].http.middlewares` and lists those middlewares on the cards of every route bound to that entry point, marked `ep` with an "Applied via entrypoint" tooltip. They are read-only here and managed in the static config.

## Bulk actions

Click the **selection icon** in the filter bar to enter bulk mode. Each route card shows a checkbox - tick the ones you want to act on. A sticky action bar appears at the bottom with:

- **Enable** - enables all selected routes
- **Disable** - disables all selected routes
- **Delete** - deletes all selected routes, confirmed by typing `DELETE`

Click the X in the action bar or the selection button again to exit bulk mode.

## Enabling and disabling routes

Each route card has a toggle in its hover rail. Clicking it:

- **Disable** - removes the router and service from the config file (Traefik immediately stops routing traffic) and saves the full config in `manager.json`. The card is greyed out.
- **Enable** - restores the router and service to the config file. Traefik picks it up instantly.

A shared service is left in place when a route that references it is disabled. A backup is created before each toggle. Disabled routes persist across restarts.

## Backups

A backup is created automatically before every create, edit, delete, or toggle operation. Access backups via **Settings - Backups**.

## How it works

Routes are stored in Traefik dynamic config files (the file provider config). traefik-manager reads and writes these files directly and keeps comments and formatting. The tab shows the combined list from all config files plus live status from the Traefik API.
