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
| Post-quantum only | `minVersion: VersionTLS13` and every post-quantum name this Traefik accepts: `X25519MLKEM768`, from 3.7.7 also `SecP256r1MLKEM768` and `SecP384r1MLKEM1024`, from 3.7.21 and 3.8.1 also `MLKEM1024`. A maximum below TLS 1.3 is removed | Clears the Traefik post-quantum warning. Clients or backends without TLS 1.3 or a post-quantum key exchange are refused. Asks for confirmation |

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

## What the traffic used

The badges above say what a profile **allows**. These say what clients **really used**, counted from the access log. They always start with **Seen in traffic** and name the number of requests and the period. Below 20 requests they add **few requests so far**.

| Badge | Meaning |
|---|---|
| Seen in traffic: post-quantum | Every TLS request with a logged key exchange was post-quantum |
| Seen in traffic: 75% post-quantum | Some were |
| Seen in traffic: no post-quantum | None was |
| Seen in traffic: unknown | Nothing can be said. The reason is next to it, never shown as "no post-quantum" |

| Where | |
|---|---|
| Route details, **Key exchange** | The numbers of this route, by its name and provider |
| Dashboard, **Entry Points** | All routes on that entry point together |

| No badge | Why |
|---|---|
| TCP routes | They are not in the access log |
| TLS passthrough | The app behind Traefik decides |
| UDP, plain HTTP | No TLS |
| Switched-off routes | Traefik does not serve them |

Two routes with the same name and provider, for example in two config files, show **unknown**: the log cannot tell them apart. When routes on one host use different TLS profiles, the badge names the conflict: Traefik then uses the `default` profile for all of them.

## Post-quantum share

Traefik 3.7.23 and 3.8.3+ write the key exchange of each TLS request as `TLSCurve` in the JSON access log.

| Where | Shows |
|---|---|
| [Logs](tab-logs.md) | **Post-quantum** card: share of TLS requests with a post-quantum key exchange, the most used key exchange, and the routers that still saw classic ones. Counts the whole log. While a filter is set it counts the selected lines instead. The list below holds only the loaded lines, so a click can find fewer than the number says, or none |
| [Dashboard](overview.md#stat-panel) | **Post-quantum** card under the stat cards. **All** counts the whole log and is where it starts. The four [line counts](tab-logs.md#line-count-buttons) count only the last lines. The choice is saved on the server. Shown once the log has `TLSCurve`. Hide it with **Settings - Interface - Dashboard - Show post-quantum card** |
| [Route Map](tab-routemap.md#node-details) | Post-quantum share of the selected node, below its live stats |

The share needs `accessLog.format: json` and Traefik 3.7.23 or 3.8.3+. Plain HTTP requests are not counted.

### How it counts

The server counts, not the browser, and keeps no copy: no addresses, paths or headers leave the count, and nothing is written to disk.

| | |
|---|---|
| Period | The current log file. The card says since when. Rotated files are not counted, so the count starts again after a rotation or a restart of Traefik Manager |
| Large logs | The first count reads up to 1 GiB or 3 seconds from the end and says when older lines were left out. After that only new lines are read |
| Host and agents | Each server counts its own log. Agents before 2.0.0-beta.4 cannot: the last lines are counted and the card says **last N log lines** |
| Not in the log | TCP routes and TLS passthrough. Clients that were refused in the handshake |
| Same host, two profiles | Traefik logs such a route as `websecure-conflicted-<name>`. It counts for the real route, marked **conflict** |
| Names TM does not know | Count as neither post-quantum nor classic and are shown as **not recognized** |

| When there is no share | Do this |
|---|---|
| The log is not JSON | Set `accessLog.format: json` in [Static Config](static.md) |
| Traefik does not log the key exchange | Update to 3.7.23, 3.8.3 or newer |
| The lines carry no `TLSCurve` | Keep `TLSCurve` in `accessLog.fields`. Right after an update of Traefik, wait for new requests |
| The log cannot be found or read | Check the path in **Settings - File Paths** and the permissions |
| No request, or no TLS request | Nothing to do. It is never shown as 0% or 100% |

## Switch to post-quantum only

At the end of the check, per server. Nothing is switched by an install or an update, and never for several servers at once.

| Step | |
|---|---|
| **1. Keep Traefik Manager reachable** | TM's own route gets the TLS profile `tm-compatible`, a copy of today's `default`. Nothing becomes strict |
| Test | Right after step 1, TM asks its own address over a new connection, like an older device would. If that fails or gives no result, the page names the reason and offers **Take step 1 back** and **Test again**. It cannot be tested when Traefik asks for a client certificate |
| **2. Switch** | Writes `minVersion` and `curvePreferences` of `tls.options.default`. Everything else in it stays: client certificates, cipher suites, `sniStrict`, ALPN, comments |
| Afterwards | TM asks Traefik for errors. On the Host it also tries one connection without post-quantum encryption |
| **Allow all devices again** | Takes back exactly step 2, also after a restart, from another browser and after other edits. If somebody changed the lines, TM shows them and asks |
| **Remove the profile again** | Optional clean-up of step 1 |

One more tick is needed when the check does not say **Ready**, and when the way to TM is not kept open or could not be tested.

### Pages that lose contact

Traefik remembers for each open connection which TLS profile it began with, and answers `421` when the route has another one by then. That happens in step 1 and in the clean-up, never at switching on or back.

| | |
|---|---|
| Who | Browsers that have TM open through this Traefik. Other sites are not affected |
| How long | Until the old connection ends: 3 minutes without a request, or `idleTimeout` of the entry point |
| What TM does | One refused request is sent again after 3 seconds. If that fails too, every open page stops asking and comes back by itself |
| A reload or a new tab until then | A white page with `Misdirected Request` |
| Faster | Close the browser completely and open it again. A reload makes it take longer |
| Wildcard certificate | The browser can use one connection for TM and other sites. Close the tabs of the other sites behind this Traefik too, or they keep the old connection busy |
| Agents behind the same Traefik | TM drops the refused connection and asks once more on a new one |

### Shared connections afterwards

With a wildcard certificate, browsers also share new connections between TM and other sites. After step 1 the two have different profiles, so Traefik answers `421` when a request comes over the connection of the other. The browser then opens a connection of its own and sends the request again.

| Measured with Traefik 3.8.3, before and after the switch | Result |
|---|---|
| Chrome 159, HTTP/2 and HTTP/3 | Recovers every time, pages never see the `421`. Over HTTP/3 it can send requests to the other sites twice while TM is open: the refused one never reaches the site |
| Firefox 162, HTTP/2 | Recovers every time |
| Firefox 157 and 162, HTTP/3 | On its own, Firefox sometimes shows the white page `Misdirected Request` when you open TM while other sites of this Traefik are open: 34 of 126 page loads. A reload helps. In Firefox, TM's service worker therefore asks once more: 0 of 231 page loads |
| Firefox, the very first visit | The service worker is not there yet, so the white page can still appear once |
| Firefox, after going back to an older TM | Firefox keeps the service worker. No harm was seen |
| Chrome 119, which cannot do post-quantum encryption | Reaches TM. Does not reach the other sites after the switch, also not over the connection of TM |
| Separate certificates | Nothing is shared |

Both orders, new and kept connections, parallel requests, `POST` and WebSocket, HTTP/3 through `Alt-Svc` and through DNS records.

### The way to Traefik Manager

| TM finds its routes by | |
|---|---|
| The address you use now | The name in your browser |
| Self route | The domain in **Settings** |
| Asking | On the Host, TM sends a random value to services that could be TM, and only this TM knows the answer. That takes 3 seconds at most. Addresses that did not answer are named |
| Agents | The `https://` address of the agent |

Each entry point is judged on its own, the worst one decides. TM says **open** only when it is certain. In every other case it names the reason and asks for the confirmation.

| The route | What happens |
|---|---|
| From a config file, uses `default` | Step 1 gives it the profile. Every route on the same host gets it too, or Traefik would use `default` for all of them |
| Has a TLS profile of its own that is not strict | Stays open |
| Docker label or another provider | Cannot be kept open by TM. Add a profile `tm-compatible`, then the label TM shows |
| Another route on that host has another profile | Cannot be kept open: Traefik uses `default` for both |
| No fixed host in the rule (`PathPrefix`, `ClientIP`, `HostRegexp`, a wildcard) | Cannot be kept open |
| Another route without a fixed host could answer for TM's host on that entry point, whatever its priority | Cannot be kept open |
| A rule TM cannot read fully | Cannot be kept open |
| No route found | You use an address this Traefik does not serve, for example port 5000. That way stays |

| Also check | |
|---|---|
| Sign-in through another app (Authentik, Authelia, another forward auth) | That app is not kept open. TM warns only about the provider in **Settings** |
| This browser | TM reads from the access log whether it can do post-quantum encryption. It needs the JSON format and no proxy in front |

After step 1, or after step 2 with a way that was open already, TM guards it. It looks at the files as they would be after the save, together with the routes of other providers such as Docker labels, and acts only when this save would close the way:

| Later change through TM | |
|---|---|
| A route without a TLS profile on TM's host | Gets the profile of TM's route, and the answer says so |
| A route with another profile on TM's host, also through a second host both share | Refused |
| A new route without a fixed host that could answer for TM's host | Refused |
| TM's route moves to a host with another profile | Refused |
| TM's route moves to a new host, or gets a new name | The guard follows it, also to its next address |
| A route for only a part of TM's host, for example ``PathPrefix(`/x`)``, moves to another host | No longer guarded. With `BASE_PATH`, or on an agent, it could be TM and stays guarded |
| Changing, renaming or deleting `tm-compatible` | Refused. If you no longer need it: **Allow all devices again**, then **Remove the profile again** |
| Saving a route without naming a profile | It keeps `tm-compatible`, also with a new host or entry point. This does not need step 1 |
| Traefik's routes or the files of the agent could not be read | Saved, with a warning that the way was not checked fully |
| A write an agent already took | Only the file of this request is put back, and only when nobody changed it since. If that fails, the answer says so |
| Restoring a backup | Restored, with a warning |

Changes outside TM are not guarded: files edited by hand, Docker labels.

### Back in without the page

1. On the server, open the file and folder TM named.
2. In `tls.options.default`, remove `minVersion` and `curvePreferences`.
3. Save. Traefik reads it without a restart, unless `providers.file.watch` is `false`.

Other ways: a browser from the list in the check, or TM's own port without Traefik. Afterwards TM offers to remove its note about the switch.

### Not offered

| Reason | |
|---|---|
| Version not known, or it accepts no post-quantum names | See the table at the top |
| `default` is in two files, or a file cannot be read or written | Fix it first |
| No file provider | Traefik does not read TM's files |
| Traefik also reads Redis, Consul, etcd, ZooKeeper, HTTP or Kubernetes CRDs, and TM's files have no `default`, or Traefik reports two | A second `default` there makes Traefik drop both, and every route stops |
| Template or YAML anchor in the profile | TM shows the lines to copy. Add them to the `default` Traefik already uses, never make a second one |

The record of the switch is in `manager.yml` under `managed_middlewares`. Older versions of TM keep it and do not use it.

## Ready for post-quantum only?

Post-quantum only means: Traefik refuses every client that cannot do it. The visitor sees a connection error, not a page. The check at the end of the [TLS Options](tab-tls-options.md) tab tells you beforehand who that would be. It reads only and changes nothing.

There is one block per server, for the Host and for every agent. Press **Check**, or follow the link on the **Post-quantum** card of the Dashboard or the Logs tab.

| Result | Meaning |
|---|---|
| Ready | Encrypted requests to your routes on at least 7 different days, at least 200 in all, the newest at most two days old, every one post-quantum, and at least 20 on every encrypted route |
| Nothing speaks against it, except | The same, but some routes had fewer than 20 requests. They are named. Open them once with every device you use there. When it is more than half of the encrypted routes, the result is **Cannot tell** |
| Not ready | Something is known to break: requests without post-quantum encryption, two TLS profiles on one host, a post-quantum method this Traefik would refuse, or a Traefik that is too old. The routes are named |
| Cannot tell | Nothing bad was found, but not enough is known. The reasons are listed |

**Ready is no guarantee.** Clients that were refused are not in the access log. Neither is a device that connects once a month, or one you buy next week. TVs, old phones and monitoring services are the usual surprises.

| Part | Shows |
|---|---|
| Traefik | The version and what it can do |
| Routes with clients that would be locked out | How many requests, and when the last one came |
| Hosts with two TLS profiles | Traefik then uses `default` for all of them, so a strict profile has no effect |
| TLS profiles and their routes | Routes of every provider, also Docker labels |
| Routes the check cannot see | Routes with almost no requests, TCP routes, routes left out of the access log, TLS passthrough |
| Connections to your backends | The servers transports. The check is about visitors, these stay as they are |
| Which apps and devices can do it | A list with the date of the last look |

| How it judges | |
|---|---|
| Days | Only days with at least 2 encrypted requests in the last 60 days count, in UTC. Wrong dates and dates in the future add nothing |
| Older lines without a key exchange | From before `accessLog.format: json` or before an update of Traefik. They are not judged, the result says since when it judges |
| Such lines later on, broken lines, lines that do not say whether the request was encrypted | **Cannot tell**, with their number |
| TLS 1.2 with an RSA key exchange | Counts as without post-quantum encryption, although Traefik writes no `TLSCurve` |
| Requests that matched no route (404 or 421) | Shown on their own, mostly bots. They do not decide |
| Requests to routes with a TLS profile of their own | Do not decide, the switch does not change them |
| Rotated logs | Only the current file is read. When it is rotated before 7 days are reached, the result says so. Rotate less often, for example every 14 days |
| Large logs | When older parts were not read, the result says so and is only about the part since the date shown |

| Good to know | |
|---|---|
| Static config not known to TM | The result says so. A filter there can keep requests out of the log |
| The log is not JSON, or Traefik does not write `TLSCurve` | Always **Cannot tell**, see [How it counts](#how-it-counts) |
| `accessLog.filters` in the static config | **Cannot tell**, requests are missing from the log. Filters set on Traefik's command line are not seen by TM |
| Agents before 2.0.0-beta.4 | Never **Ready**, they send only their last lines |
| An agent that does not answer | Only its own block says so |

Traefik documentation: [TLS Algorithms](https://doc.traefik.io/traefik/v3.8/security/tls-algorithms/)
