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

This covers TLS profiles, the backend TLS of HTTP and TCP routes, the route YAML editor and the static config, on the Host and on agents. Only names that are added count: a file that already has such a name can be opened, edited and repaired. Restoring a backup only warns.

Curve preferences in a servers transport need Traefik 2.11.66, 3.7.22 or 3.8.2 and newer. Older versions do not read a file that has them, so saving is refused there.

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

The server counts, not the browser, and keeps no copy: no addresses, paths or headers leave the count. Only [small numbers per day](#what-is-counted) are saved.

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

## Post-quantum only

Post-quantum only means: Traefik refuses every device that cannot do post-quantum encryption. The visitor sees a connection error, not a page. The card at the top of [TLS Options](tab-tls-options.md) switches it on for one server and lets you choose single sites that also accept older devices.

Nothing is switched by an install or an update.

| The card says | Meaning | Buttons |
|---|---|---|
| Off | All sites also accept older devices | **Set up** |
| Off, not finished | The sites that accept older devices are ready, nothing is post-quantum only yet | **Go on**, **Leave it off** |
| On, waits for your answer | The 60 seconds are running | **Answer** |
| On | How many sites are post-quantum only, how many also accept older devices | **Change**, **Turn off** |

### 1. Choose which sites must accept older devices

The window lists the sites that were used by a device without post-quantum encryption in the last 14 days, the sites that accept older devices already, and your sign-in page. A switch that is on lets older devices reach that site, off makes it post-quantum only. **Accept older devices on another site** adds one that is not in the list.

Only the very first time TM proposes which sites accept older devices. From then on, every switch shows what is really in place, or what you chose before you turned it off. A device that was seen since then is a hint in the row, the switch does not move by itself.

| Row | |
|---|---|
| Traefik Manager | Accepts older devices, so you can always get back in. You can switch it off, see [Traefik Manager itself](#traefik-manager-itself) |
| Your sign-in page | Found through the OIDC setting and the `forwardAuth` middlewares of your routes, also when one names the container and the other its address. "May be" means TM could not compare the two. Older devices need it on every site that asks for a sign-in |
| A site without a switch | It cannot be changed by TM. The row says why, and for a Docker route which label to set. The TLS profile in that label has to exist first, or Traefik stops the route |
| Sites on the same host | One row. Traefik allows one TLS profile per host |

A device that was not used in these days is not in the list. TVs, old phones and monitoring services are the usual surprises.

#### What is counted

| | |
|---|---|
| Source | The JSON access log of Traefik 3.7.23, 3.8.3 or newer. The first count also reads rotated files next to it, also `.gz` |
| Kept | Requests per route and day, and the kind of device, for 14 days, in `pq_counts.json` next to `manager.yml`. The Host keeps the counts of its agents |
| Never kept | Addresses, user agents, paths |
| Left out | Requests that were not encrypted, and requests from the internet that look like scanners: no route, a known scanner or collector, or answered with a 4xx status other than 401, 405 and 429. **Details** says how many and on which routes |
| Never left out | Everything from your network that reached a route, whatever the answer. Also monitors such as UptimeRobot, your own scripts, and apps whose sign-in expired |
| Search engines | Do not decide. **Details** names the routes they would no longer reach |
| On your network | The address is private. That is also true for a VPN such as Tailscale from abroad. Behind a tunnel or some Docker setups every visitor looks like that, so the list can show too many sites. Devices from outside are listed only after at least 20 answered requests on one day. The front page, sign-in pages, redirects, scripts and styles do not count, so scanners stay out |
| No log that can be read | The list starts empty and says why. Add the sites by hand |
| Agents before 2.0.0-beta.4 | Cannot count days. Update the agent or add the sites by hand |

Traefik leaves the name of the device out of its log. To see "Android TV" instead of "Unknown device", keep this one header in the static config:

```yaml
accessLog:
  format: json
  fields:
    headers:
      names:
        User-Agent: keep
```

Do not use `defaultMode: keep` for this: it writes cookies and passwords into the log.

### 2. Look at the change

The next step names the sites that will accept older devices and those that become post-quantum only, and shows every line that is written. When nothing changes, it says so and nothing is saved.

| Written | |
|---|---|
| Sites that accept older devices | Get the TLS profile `compatible`, see [One profile for older devices](#one-profile-for-older-devices). A site that already has such a profile of its own keeps it |
| All others | `minVersion` and `curvePreferences` in `tls.options.default`. Everything else in it stays: client certificates, cipher suites, `sniStrict`, ALPN, comments |

### 3. Switch on

| TM does | |
|---|---|
| Prepares the sites that accept older devices | Nothing is post-quantum only yet |
| Waits until your page is back in contact | See [Pages that lose contact](#pages-that-lose-contact). If it stays lost, nothing becomes post-quantum only |
| Tests the sites that accept older devices | Over a new connection, like an older device. A site that fails is named before anything is post-quantum only: **Back** or **Go on anyway**. A site that only asks for a sign-in has passed |
| Switches the other sites | Now the 60 seconds start |

Then open a few of your sites, also on your phone or TV. An app on a device that is too old often reports [a wrong certificate](#an-app-says-the-certificate-is-wrong) instead of the real cause.

| | |
|---|---|
| **Keep it** | It stays on. When TM itself is post-quantum only, only a browser that shows post-quantum encryption over a new connection can confirm |
| **Go back** | The same devices can connect as before. Sites that accepted older devices keep their profile, so your open pages keep working |
| **I need more time** | 5 minutes, once |
| No answer, closed browser, lost connection | TM goes back by itself. It takes up to 15 seconds longer on an agent |
| TM restarts meanwhile | It goes back as soon as it runs again |
| The agent does not answer | TM tries again until it does. The card says so. An agent cannot be removed while it waits, except when it is out of reach and you confirm the warning |
| Somebody changed the files meanwhile | TM takes back only what it wrote and is still there. The card says so |

::: warning TM stopped for good
If TM is stopped within the 60 seconds and never started again, nothing goes back. The same is true for an agent that never comes back. Take it back [by hand](#back-in-without-the-page).
:::

### One profile for older devices

TM uses one TLS profile for everything that accepts older devices: `compatible`.

| | |
|---|---|
| You have a profile `compatible` | TM uses it when older devices get in with it, it differs from your `default`, as it was before, in nothing but the lowest TLS version, and it does not accept older TLS versions than `default` did. TM never changes or deletes it |
| It asks for a client certificate, refuses older devices, has other settings, or Traefik may not read its file | TM leaves it alone, makes `tm-compatible` and says why in step 2 |
| You have none | TM makes `compatible`, a copy of your `default` as it was before |
| You have a `tm-compatible` of your own, with a client certificate or other settings | It is yours: TM does not move its routes and does not delete it |
| You have `tm-compatible` from an earlier version | An update changes nothing. The next time you save in **Change**, its routes move to `compatible`. Step 2 names them, and the 60 seconds run as always. After **Keep it**, TM removes `tm-compatible` when it made it and nothing uses it |
| A Docker label or an entry point names `tm-compatible` | TM keeps using that one, or a host could end up with two profiles |

**Details - Clean up** takes `compatible` only from routes TM gave it to, and removes the profile only when TM made it and nothing uses it.

### Traefik Manager itself

TM accepts older devices unless you switch it off in step 1. One switch covers all its addresses. Afterwards older devices cannot open TM any more, and the way back without it is [the file on the server](#back-in-without-the-page).

| | |
|---|---|
| Needed | You opened TM through this Traefik, and the access log shows which encryption a browser uses. Otherwise the row says why it is not offered |
| Before | Your browser has to show post-quantum encryption. If it cannot, nothing becomes post-quantum only |
| The order | TM's route first moves to the profile `default` while that accepts older devices. Only then `default` becomes post-quantum only, and the 60 seconds start with it |
| It was on already | `default` accepts older devices for that time, so all sites do, until your page is back in contact. If you do not go on, TM goes back by itself after about 13 minutes |
| Confirming | Only from a browser that shows post-quantum encryption |
| No answer | TM accepts older devices again, the other sites are as before |
| Later changes | TM's own way in is not guarded while it is post-quantum only |

### Change and turn off

**Change** opens the same window. Taking a site out gives it back its old profile, putting it back in lets older devices reach it again. The 60 seconds run again.

**Turn off** lets older devices reach all sites again. TM remembers which sites you chose. Their profile stays, it does no harm. **Details - Clean up** removes it.

A site that had a TLS profile of your own before gets it back when you turn off, whatever its name, also after you renamed the site. Is that profile gone, or does it accept more than before, TM names the site: it uses `default` then. Is the route disabled, TM names it too and gives the profile back when you enable it. A route that is missing is named, and gets its profile with **Clean up** if it is there again by then.

### An app says the certificate is wrong

"Couldn't verify the server's certificate", "connection failed", "SSL error" or "server unreachable" in an app, while the same site opens in your browser: most likely the certificate is fine and the device is too old. Traefik refuses it before any page is sent, and many apps call that a certificate problem. TM cannot show it, because a refused device is never in the access log.

Press **Change** and let that site accept older devices, or give its route the TLS profile `compatible`. Then try the app again.

| Example | |
|---|---|
| Bitwarden on Android 15 | "We couldn't verify the server's certificate", while the certificate of Vaultwarden was valid |
| Browsers and apps on one device | Firefox and Chrome bring their own encryption, other apps use the one of the system. So the browser can work while an app is refused |
| Android | Seen with post-quantum encryption: Android 17. Seen without: Android 15 |

A route that you give such a TLS profile by hand while post-quantum only is on counts as one that accepts older devices, and its switch is on.

### Pages that lose contact

Traefik remembers for each open connection which TLS profile it began with, and answers `421` when the route has another one by then. That happens on sites whose profile changes, never on the others.

| | |
|---|---|
| Who | Browsers that have TM or a site whose profile changed loaded |
| How long | Until the old connection ends: 3 minutes without a request, or `idleTimeout` of the entry point |
| What TM does | One refused request is sent again after 3 seconds. If that fails too, every open page of TM stops asking and comes back by itself |
| A reload or a new tab until then | A white page with `Misdirected Request` |
| Faster | Close the browser completely and open it again. A reload makes it take longer |
| Wildcard certificate | The browser can use one connection for TM and other sites. Close the tabs of the other sites behind this Traefik too, or they keep the old connection busy |

### Shared connections afterwards

With a wildcard certificate, browsers also share new connections between sites. When the two have different profiles, Traefik answers `421`, and the browser sends the request again over a connection of its own.

| Measured with Traefik 3.8.3 | Result |
|---|---|
| Chrome 159, HTTP/2 and HTTP/3 | Recovers every time, pages never see the `421` |
| Firefox 162, HTTP/2 | Recovers every time |
| Firefox 157 and 162, HTTP/3 | On its own, Firefox sometimes shows the white page `Misdirected Request` when you open TM while other sites of this Traefik are open: 34 of 126 page loads. A reload helps. TM's service worker asks once more: 0 of 231 page loads. It is not there yet on the very first visit |
| Chrome 119, which cannot do post-quantum encryption | Reaches TM. Does not reach post-quantum only sites, also not over the connection of TM |
| Separate certificates | Nothing is shared |

### Later changes

TM guards its own way in. It looks at the files as they would be after a save, together with the routes of other providers:

| Later change through TM | |
|---|---|
| A route without a TLS profile on TM's host | Gets the profile of TM's route, and the answer says so |
| A route with another profile on TM's host, or one without a fixed host that could answer for it | Refused |
| TM's route moves to a new host or gets a new name | The guard follows it. Refused when that host has another profile |
| Renaming, deleting or making strict the TLS profile TM or your chosen sites use | Refused. For the sites: press **Change** first. For TM: first **Turn off**, then **Details - Clean up** |
| Saving a route without naming a profile | It keeps `compatible` or `tm-compatible` |
| Restoring a backup | Restored, with a warning |

Files edited by hand and Docker labels are not guarded.

### Not offered

| Reason | |
|---|---|
| The version is not known, or it accepts no post-quantum names | See the table at the top |
| Older devices cannot reach TM, and the log does not show what your browser can do | Give TM's route the profile with the label TM shows, or set the access log to JSON |
| `default` is in two files, or a file cannot be read or written | Fix it first |
| No file that Traefik provably reads | TM never puts the profile into a new file: if Traefik did not read it, every site that accepts older devices would stop |
| No file provider | Traefik does not read TM's files |
| Traefik also reads Redis, Consul, etcd, ZooKeeper, HTTP or Kubernetes CRDs, and TM's files have no `default` | A second `default` there makes Traefik drop both, and every route stops |
| Template or YAML anchor in the profile | TM cannot change it safely |

A route cannot accept older devices on its own when it has no fixed host (`PathPrefix`, `ClientIP`, `HostRegexp`, a wildcard), when another route on the host has another profile, or when a route without a fixed host could answer first because its priority is higher or the same.

### Back in without the page

1. On the server, open the file with `tls.options.default`. Step 2 of the window names it.
2. Remove `minVersion` and `curvePreferences` from `default`.
3. Save. Traefik reads it without a restart, unless `providers.file.watch` is `false`.

Other ways: a browser that can do post-quantum encryption, or TM's own port without Traefik. The card then says that it was changed.

The record is in `manager.yml` under `managed_middlewares`. Older versions of TM keep it and do not use it.

### Details

**Details** on the card, also linked from the **Post-quantum** card of the Dashboard and the Logs tab, says how sure the numbers are. It changes nothing.

| Result | Meaning |
|---|---|
| Ready | Encrypted requests on at least 7 different days, at least 200 in all, the newest at most two days old, every one post-quantum, and at least 20 on every encrypted route |
| Nothing speaks against it, except | The same, but some routes had fewer than 20 requests. They are named |
| Not ready | Something is known to break: requests without post-quantum encryption, two TLS profiles on one host, or a Traefik that is too old. The routes are named |
| Cannot tell | Nothing bad was found, but not enough is known. The reasons are listed |

**Ready is no guarantee.** Devices that were refused are not in the access log. Neither is a device that connects once a month.

The same rules for bots apply to the current log and to the saved days, see [What is counted](#what-is-counted). It judges the days Traefik Manager has saved, 14 at most, together with the current log file, in UTC days. So it does not matter how often the log is rotated, and there is nothing to set up. The saved days hold no entry point and no name of the key exchange: these two come from the current log only. An agent before 2.0.0-beta.4 saves no days, there only its current log counts. Requests to routes with a TLS profile of their own do not decide. Below the result it lists the version, routes with older devices, hosts with two profiles, all TLS profiles, routes it cannot see, the connections to your backends, and which apps and devices can do post-quantum encryption.

Traefik documentation: [TLS Algorithms](https://doc.traefik.io/traefik/v3.8/security/tls-algorithms/)
