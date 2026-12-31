# Post-quantum TLS

Traefik 3.4.2+ offers a post-quantum key exchange (`X25519MLKEM768`) by default, with no setting. Traefik Manager shows which settings use them, sets them in one click and measures how much of your traffic uses them.

## Traefik versions

| Traefik | Post-quantum by default | Names accepted in `curvePreferences` | Warning in Traefik's log | `TLSCurve` in the access log |
|---|---|---|---|---|
| 3.4.1 and older | No | None | No | No |
| 3.4.2 to 3.4.x | Yes | None | No | No |
| 3.5.0 to 3.7.6 | Yes | `X25519MLKEM768` | No | No |
| 3.7.7 to 3.7.20, 3.8.0 | Yes | Also `SecP256r1MLKEM768`, `SecP384r1MLKEM1024` | No | No |
| 3.7.21, 3.8.1 | Yes | Also `MLKEM1024` | No | No |
| 3.7.22, 3.8.2 | Yes | All four | Yes | No |
| 3.7.23, 3.8.3 and newer | Yes | All four | Yes | Yes |
| 2.11.26 to 2.11.64 | Yes | None | No | No |
| 2.11.65 | Yes | All four | No | No |
| 2.11.66 and newer 2.11 | Yes | All four | Yes | No |

Classic names such as `X25519` and `CurveP256` work in every version. Traefik writes the warning for every profile that is not post-quantum only, also for its own defaults.

## Names Traefik does not accept

One unknown name in a TLS profile stops every route that uses the profile, for all clients. In `default` it stops all routes with TLS and no profile of their own. In a servers transport it breaks the connection to the backend.

| Traefik version of the server | Saving a name it does not accept |
|---|---|
| Known | Refused, nothing is written. The message lists the names it accepts |
| Not known, for example Traefik is not running or does not answer within 2 seconds | Saved, with a warning |
| Newer than the last release of its line TM knows | Saved, with a warning for names that are not in the table |

This covers TLS profiles, the backend TLS of HTTP and TCP routes, the route YAML editor and the static config, on the Host and on agents. Only names that are added count: a file that already has such a name can be opened, edited and repaired. Restoring a backup is not checked.

## Presets

Every place that sets curve preferences has two buttons:

| Preset | Writes | Effect |
|---|---|---|
| Post-quantum (compatible) | Removes `curvePreferences` | Traefik uses its defaults, which include post-quantum key exchanges. Every client and backend still connects. This is what Traefik recommends |
| Post-quantum only | `minVersion: VersionTLS13` and the hybrids this Traefik accepts: `X25519MLKEM768`, from 3.7.7 also `SecP256r1MLKEM768` and `SecP384r1MLKEM1024`. A maximum below TLS 1.3 is removed | Clears the Traefik post-quantum warning. Clients or backends without TLS 1.3 or a post-quantum key exchange are refused. Asks for confirmation |

| Where | Applies to |
|---|---|
| [TLS Options](tab-tls-options.md) profile form | Clients connecting to routes that use the profile |
| Route form, HTTP **Backend TLS** | The route's own servers transport |
| Route form, TCP **Backend TLS** tab | The route's own TCP servers transport |
| [Static Config](static.md), System | The default HTTP and TCP servers transports |

The presets only fill the form. Nothing is written until you save. A preset the server's Traefik cannot use is greyed out, and the line below says why. When the version is not known, **Post-quantum only** is not offered.

## Badges

| Badge | Meaning |
|---|---|
| Post-quantum only | Only post-quantum key exchanges are listed |
| Post-quantum preferred | Post-quantum and classic key exchanges are listed |
| Classic only | No post-quantum key exchange is listed |
| Traefik default | No `curvePreferences`. Hover it to see whether this Traefik offers post-quantum by default |
| Not accepted | Holds a name this Traefik does not accept. Everything that uses it stops answering |

TLS profile cards and their detail panel show the badge. The preset row in each form shows the badge for the current values.

## Post-quantum share

Traefik 3.7.23 and 3.8.3+ write the key exchange of each TLS request as `TLSCurve` in the JSON access log.

| Where | Shows |
|---|---|
| [Logs](tab-logs.md) | **Post-quantum** card: share of TLS requests with a post-quantum key exchange, the most used key exchange, and the routers that still saw classic ones. Click to filter the log list |
| [Dashboard](overview.md#stat-panel) | **Post-quantum** card under the stat cards. Pick how many log lines it reads with the same four counts as the [Logs](tab-logs.md#line-count-buttons) tab; it starts at the largest and the choice is saved on the server. Shown once the log has `TLSCurve`. Hide it with **Settings - Interface - Dashboard - Show post-quantum card** |
| [Route Map](tab-routemap.md#node-details) | Post-quantum share in each node's live stats |

The share needs `accessLog.format: json` and Traefik 3.7.23 or 3.8.3+. Plain HTTP requests are not counted.

Traefik documentation: [TLS Algorithms](https://doc.traefik.io/traefik/v3.8/security/tls-algorithms/)
