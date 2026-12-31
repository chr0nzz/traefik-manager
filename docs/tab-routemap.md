# Route Map Tab

The **Route Map** tab shows how a request travels through Traefik: from the internet, through an entry point, a router and its middlewares, to a service. With the access log connected it shows live traffic on top: every request is a dot moving along its path, and requests that CrowdSec or another middleware stops are shown where they stop.

## Enabling the tab

Enable this tab via **Settings - Interface - Tabs - Route Map**. The preference is saved to `manager.json` and persists across restarts.

---

## The map

Node positions are computed by the [dagre](https://github.com/dagrejs/dagre) graph layout engine, which ranks the graph left to right into five lanes:

| Lane | Nodes |
|---|---|
| Client | One **Internet** node for every client |
| Entry points | Name, protocol and port, for example `HTTPS :443` |
| Routers | Name, protocol and a health dot |
| Middlewares | Purple border, with a usage count such as `3×` when several routers use one |
| Services | Name and a health dot once backend health has been read |

Health dots: green loaded, yellow loaded but not enabled, red errored. Disabled routes are not mapped.

**Hover** a node to highlight its paths. **Click** a client, entry point, router, middleware or service node to open its details in a panel that slides in from the side, like route and service details but half as wide, so the map stays in view. The map re-lays itself out when the panel opens or closes, and scrolls sideways when it is wider than the space left. Clicking a provider group opens a popup with its routes.

On a phone the map pans by dragging and zooms by pinching, with zoom in, zoom out and fit-to-screen buttons in the bottom right corner.

---

## Live traffic

The header of the map shows the live counters and the **Live** button:

| Counter | Meaning |
|---|---|
| req/s | Requests per second over the last 30 seconds |
| errors | 5xx answers in the last 5 minutes |
| blocked | Requests from addresses CrowdSec bans, in the last 5 minutes |

| Dot | Meaning |
|---|---|
| Blue | A request that reached its service |
| Red | Blocked by CrowdSec. It stops at the CrowdSec middleware and shows `403 banned` |
| Orange | Stopped by another middleware before the backend, for example a failed forward auth (401 or 403) |
| Red ring | The service answered with a 5xx. The service node flashes |
| Grey | No router matched. It stops at the entry point |

Edges get thicker with the traffic they carried in the last minute.

| Rule | How it is decided |
|---|---|
| Blocked | Status 403 or 429 from an address with an active CrowdSec ban or captcha decision |
| Stopped | Status 401, 403, 407 or 429 that never reached the backend |
| Error | Status 500 or higher |

A CrowdSec middleware is any middleware with `crowdsec` in its name.

**Live** pauses and resumes live traffic. The choice is remembered in the browser. Live traffic pauses while the tab or the window is hidden. With **reduce motion** turned on in the operating system, the map shows counters and edge thickness without moving dots.

When there are more requests than can be drawn, the map draws a sample and always keeps blocked requests and errors.

---

## Node details

| Node | Shows |
|---|---|
| Internet | All requests in the last 5 minutes, top clients, recently blocked addresses |
| Entry point | Address, number of routers, requests through it, top clients |
| Router | Domain, entry points, middlewares, service, backend, TLS, requests, errors, p50 and p95 latency, recent requests, and the post-quantum share of the access log (Traefik 3.7.23 or 3.8.3+). **Open route** replaces the panel with the route details |
| Middleware | Routers using it, requests, recently blocked addresses for CrowdSec with **Unban**, **Open CrowdSec**, **Show its routes** |
| Service | Backend, routers using it, requests, errors, latency, recent requests |

**Unban** deletes the CrowdSec decision after a confirmation, like on the CrowdSec tab. Press **Esc** or the close button to close the panel.

---

## Route grouping

Routes from a non-file provider are collapsed into a single group node per provider once that provider has 6 or more routes, keeping a large Docker or Kubernetes estate readable. Live traffic for those routes flows through the group node.

---

## Filtering

| Filter | Description |
|--------|-------------|
| Search | Matches the route name |
| Protocol | Show only HTTP, TCP, or UDP routes |
| Provider | Filter by Traefik provider. The list of providers appears only when routes come from more than one |
| Entry Point | Filter to routes that use a specific entry point |

The **clear filters** button resets all four, and **refresh** re-reads the map.

---

## Data source

| Data | Endpoint |
|---|---|
| Routes | `/api/routes/all`, or `/api/agents/<id>/routes` for an agent |
| Entry points | `/api/traefik/entrypoints` |
| Router state | `/api/traefik/routers` |
| Live traffic | `/api/traefik/logs`, the same access log as the [Logs tab](tab-logs.md), read every 3 seconds |
| CrowdSec bans | `/api/crowdsec/decisions/search`, looked up only for addresses that got a 403 or 429, cached for 2 minutes |

With an agent selected, the logs and CrowdSec data come from the agent. Live traffic needs the access log in JSON or common log format with router names; without it the map works as before and shows a hint. CrowdSec is optional: without it, stopped requests are shown in orange.

Map data is shared with the Dashboard tab and cached for 30 seconds. If the Traefik API cannot be reached, the tab reports the error and retries on the next open.
