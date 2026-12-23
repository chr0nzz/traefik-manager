# Post-quantum TLS

Traefik 3.8.1+ offers post-quantum key exchanges (ML-KEM hybrids such as `X25519MLKEM768`) by default. Traefik Manager shows which settings use them, sets them in one click and measures how much of your traffic uses them.

## Presets

Every place that sets curve preferences has two buttons:

| Preset | Writes | Effect |
|---|---|---|
| Post-quantum (compatible) | Removes `curvePreferences` | Traefik uses its defaults, which include post-quantum key exchanges. Every client and backend still connects. This is what Traefik recommends |
| Post-quantum only | `minVersion: VersionTLS13` and `curvePreferences: [X25519MLKEM768, SecP256r1MLKEM768, SecP384r1MLKEM1024]`. A maximum below TLS 1.3 is removed | Clears the Traefik post-quantum warning. Clients or backends without TLS 1.3 and a post-quantum key exchange are refused. Asks for confirmation |

| Where | Applies to |
|---|---|
| [TLS Options](tab-tls-options.md) profile form | Clients connecting to routes that use the profile. Shown on Traefik 3.8.1+ |
| Route form, HTTP **Backend TLS** | The route's own servers transport |
| Route form, TCP **Backend TLS** tab | The route's own TCP servers transport |
| [Static Config](static.md), System | The default HTTP and TCP servers transports |

The presets only fill the form. Nothing is written until you save.

## Badges

| Badge | Meaning |
|---|---|
| Post-quantum only | Only post-quantum key exchanges are listed |
| Post-quantum preferred | Post-quantum and classic key exchanges are listed |
| Classic only | No post-quantum key exchange is listed. Traefik 3.8.1+ logs a warning |
| Traefik default | No `curvePreferences`. Traefik 3.8.1+ includes post-quantum key exchanges in its defaults |

TLS profile cards and their detail panel show the badge. The preset row in each form shows the badge for the current values.

## Post-quantum share

Traefik 3.8.3+ writes the key exchange of each TLS request as `TLSCurve` in the JSON access log.

| Where | Shows |
|---|---|
| [Logs](tab-logs.md) | **Post-quantum** card: share of TLS requests with a post-quantum key exchange, the most used key exchange, and the routers that still saw classic ones. Click to filter the log list |
| [Dashboard](overview.md#stat-panel) | **Post-quantum** card under the stat cards. Pick how many log lines it reads with the same four counts as the [Logs](tab-logs.md#line-count-buttons) tab; it starts at the largest and the choice is saved on the server. Shown once the log has `TLSCurve`. Hide it with **Settings - Interface - Dashboard - Show post-quantum card** |
| [Route Map](tab-routemap.md#node-details) | Post-quantum share in each node's live stats |

The share needs `accessLog.format: json` and Traefik 3.8.3+. Plain HTTP requests are not counted.

Traefik documentation: [TLS Algorithms](https://doc.traefik.io/traefik/v3.8/security/tls-algorithms/)
