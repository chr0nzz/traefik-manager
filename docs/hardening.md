# Traefik Security Hardening

Traefik Manager can configure several Traefik security controls from the UI. This page explains what they defend against and how to enable them. These harden **Traefik and your backends** - they are separate from [Traefik Manager's own security](security.md).

All of them apply to the Host and to remote agents: the Static Config editor and the middleware wizards work the same for both.

---

## Header alias spoofing

### The problem

Go - and therefore Traefik - treats `X-Auth-User`, `X_Auth_User` and `X.Auth.User` as three **different** headers. A forwardAuth middleware manages the dash form, so an attacker-supplied alias passes through untouched.

It becomes exploitable at the backend: CGI, WSGI (Python), PHP, and some application-server setups uppercase the name and replace every character that is neither a letter nor a digit with an underscore, collapsing all three into the same variable (`HTTP_X_AUTH_USER`). The app then reads the attacker's alias instead of the identity your auth server set - an authentication bypass behind an otherwise correct forwardAuth setup (Authelia, Authentik, Gatekeeper, etc.).

### The fix: `aliasHeadersStrategy`

**Traefik 3.7.12 or newer.** Covers every aliasing name: any header whose name contains a character that is not a letter, a digit or a dash, including `_`, `.`, `!`, `#`, `$`, `%`, `&`, `'`, `*`, `+`, `^`, `` ` ``, `|` and `~`.

| Strategy | Behaviour |
|---|---|
| `keep` | Forward aliasing headers as-is (Traefik default). |
| `delete` | Silently strip them. **Recommended.** |
| `reject` | Reject the request with `400 Bad Request`. |

**In Traefik Manager:** open **Static Config → Entrypoints**, edit the entry point that handles your external HTTPS traffic, and set **Alias Headers** to `Delete` (or `Reject`).

```yaml
entryPoints:
  websecure:   # your external HTTPS entry point, whatever its name
    address: ":443"
    http:
      aliasHeadersStrategy: delete
```

If you use the forwardAuth wizards, enabling this is strongly recommended.

**Traefik 3.7.17 or newer** can set it once for every entry point, including the internal ones, with `global.aliasHeadersStrategy` in the static config file. An entry point's own value overrides it. Set it under **Static Config - System - Alias Headers**. Traefik Manager only shows that field on versions that have the option, because older Traefik refuses to start on an option it does not know; otherwise it leaves the file as it is. When a global value is set, the entry point form offers **Use the global default** and an explicit **Keep** to opt a single entry point out.

### On older Traefik: `underscoreHeadersStrategy`

**Traefik 3.7.6 through 3.7.11 only.** It takes the same three values but covers **underscores alone**, so dot-form aliases like `X.Auth.User` still get through. It is deprecated in favour of `aliasHeadersStrategy`.

> **No 3.6.x release has either option.** Traefik does not ignore an option it does not know - it refuses to start with `field not found, node: underscoreHeadersStrategy`, taking the proxy down until the file is corrected. Traefik Manager only offers the field on versions that actually have it, and writes whichever name your Traefik supports. It asks the server you are editing for its version each time the form opens. If the version cannot be read, the field stays hidden and the entry point keeps whatever is already in the file.

Upgrading to 3.7.13 or newer is the real fix. Before 3.7.13 even `aliasHeadersStrategy` could be bypassed by smuggling the header name as a request trailer (CVE-2026-88004), so the option alone was never enough. Traefik Manager reads either name, so switching over is just re-saving the entry point.

### Related advisories

| Advisory                                                                                                                                                                                                             | Severity            | Fixed in                          |
| ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------| ---------------------| -----------------------------------|
| [GHSA-rf44-j88r-hh8c](https://github.com/traefik/traefik/security/advisories/GHSA-rf44-j88r-hh8c) - ForwardAuth identity spoofing via dot-form header aliases                                                        | Moderate (CVSS 5.3) | **2.11.56 / 3.7.12**              |
| **CVE-2026-39858** - underscore aliases of *forwarded* headers (e.g. `X_Forwarded_Proto`) bypassing ForwardAuth                                                                                                      | High (CVSS 7.8)     | **2.11.43 / 3.6.14 / 3.7.0-rc.2** |
| [CVE-2026-88007](https://github.com/traefik/traefik/security/advisories/GHSA-qqjf-53cj-pwvv) - HTTP/3 backend connection reuse leaks NTLM and Kerberos identity between clients                                      | Critical            | **2.11.57 / 3.7.13**              |
| [CVE-2026-88009](https://github.com/traefik/traefik/security/advisories/GHSA-f52w-8j3h-j724) - rootless request target routes as `/` but is forwarded verbatim, bypassing path rules, forwardAuth and the access log | High                | **2.11.57 / 3.7.13**              |
| [CVE-2026-88008](https://github.com/traefik/traefik/security/advisories/GHSA-w4v4-9rw7-5326) - h2c upgrade headers forwarded to the backend let a client tunnel past every middleware                                | High                | **2.11.57 / 3.7.13**              |
| [CVE-2026-88004](https://github.com/traefik/traefik/security/advisories/GHSA-v67p-phpq-fc8x) - `aliasHeadersStrategy` and forwarded header stripping bypassed via request trailers                                   | High                | **3.7.13**                        |
| [CVE-2026-88010](https://github.com/traefik/traefik/security/advisories/GHSA-8fcf-v89g-xpg6) - BasicAuth request coalescing reintroduces a username enumeration timing oracle                                        | Moderate            | **3.7.13**                        |
| [GHSA-2272-4vv8-65ww](https://github.com/traefik/traefik/security/advisories/GHSA-2272-4vv8-65ww) - negated Host matcher causes a TLS option conflict that disables client certificate authentication on the excluded host | Moderate | **2.11.58 / 3.7.13** |
| [GHSA-qm9f-w54v-q2qh](https://github.com/traefik/traefik/security/advisories/GHSA-qm9f-w54v-q2qh) - preauthenticated Negotiate contaminates the shared backend connection pool | High | **2.11.58 / 3.7.14** |
| [GHSA-cw35-4q88-3rmp](https://github.com/traefik/traefik/security/advisories/GHSA-cw35-4q88-3rmp) - NTLM and Kerberos sticky connections are not keyed by service, so one service TLS client config applies to another | High | **2.11.58 / 3.7.14** |
| [GHSA-53qr-784g-cj35](https://github.com/traefik/traefik/security/advisories/GHSA-53qr-784g-cj35) - FastProxy backend connection pool leaks NTLM and Negotiate identity to unauthenticated clients | High | **3.7.14** |
| [GHSA-mhjw-hmjv-p99x](https://github.com/traefik/traefik/security/advisories/GHSA-mhjw-hmjv-p99x) - unsynchronized write to the sticky round tripper shared by concurrent HTTP/2 streams | Moderate | **2.11.58 / 3.7.14** |
| [GHSA-ww7c-q3mv-xx22](https://github.com/traefik/traefik/security/advisories/GHSA-ww7c-q3mv-xx22) - FastProxy data race after an HTTP/1 upgrade lets an unauthenticated client crash Traefik (only with `experimental.fastProxy`) | High | **3.7.15** |
| [GHSA-hrpp-p4fc-wwf8](https://github.com/traefik/traefik/security/advisories/GHSA-hrpp-p4fc-wwf8) - ForwardAuth shares its auth server connections between clients, leaking NTLM and Negotiate identity | High | **2.11.60 / 3.7.16** |
| [GHSA-xv5x-242w-7hf7](https://github.com/traefik/traefik/security/advisories/GHSA-xv5x-242w-7hf7) - an NTLM or Negotiate `Authorization` header pins a backend transport that is never released, so unauthenticated clients can exhaust memory and connections | High | **2.11.61 / 3.7.17** |
| [GHSA-fh26-gfpp-7xxx](https://github.com/traefik/traefik/security/advisories/GHSA-fh26-gfpp-7xxx) - SNI check skipped for HTTP/2 requests sent as `http` over TLS, so a router requiring a client certificate can be reached without one (only Traefik built with Go 1.27) | High | **2.11.58 / 3.7.14** |
| [GHSA-m3gr-xf9r-m4pm](https://github.com/traefik/traefik/security/advisories/GHSA-m3gr-xf9r-m4pm) - the file provider turns off client certificate authentication when a CA file cannot be read | High | **2.11.65 / 3.7.21 / 3.8.1** |
| [GHSA-mr26-95m4-7g93](https://github.com/traefik/traefik/security/advisories/GHSA-mr26-95m4-7g93) - WASM plugin mounts follow symbolic links and give the plugin access to the host filesystem | High | **3.7.21 / 3.8.1** |
| [GHSA-wggr-xpvg-397w](https://github.com/traefik/traefik/security/advisories/GHSA-wggr-xpvg-397w) - Kubernetes providers: an empty `crossProviderNamespaces` list allows every cross-provider reference | High | **2.11.65 / 3.7.21 / 3.8.1** |
| [GHSA-h422-c34x-hh7w](https://github.com/traefik/traefik/security/advisories/GHSA-h422-c34x-hh7w) - entry point TLS options are shared between routers, so an option with the same name from another provider can replace an mTLS option | High | **2.11.65 / 3.7.21 / 3.8.1** |
| [GHSA-7vpc-68c2-vjw4](https://github.com/traefik/traefik/security/advisories/GHSA-7vpc-68c2-vjw4) - TCP routers that terminate TLS have no handshake timeout, so unauthenticated clients can hold connections open | High | **2.11.67 / 3.7.23 / 3.8.3** |
| [GHSA-jh7r-pf92-7jp8](https://github.com/traefik/traefik/security/advisories/GHSA-jh7r-pf92-7jp8) - the Compress middleware reads `Accept-Encoding` without a limit, so unauthenticated clients can exhaust memory | High | **3.7.23 / 3.8.3** |
| [GHSA-h7j7-gm2j-mq6j](https://github.com/traefik/traefik/security/advisories/GHSA-h7j7-gm2j-mq6j) - Kubernetes Ingress NGINX provider: a forged `X-Original-URL` header bypasses `auth-url` external authentication | High | **3.7.23 / 3.8.3** |

All of these are fixed by upgrading Traefik, not by configuration. Traefik Manager warns you when your running version is affected, and says which release to move to.

---

## Encoded path characters

Ambiguous percent-encoded characters in a request path (e.g. `%2F` for `/`, `%2E` for `.`) can be used to sneak past path-based routing or access controls. Traefik sanitizes paths by default since 3.3.6 (removing `..`, `.`, and duplicate slashes), but rejecting ambiguous encoded characters is opt-in.

**Traefik 3.7+** provides an `encodedCharacters` middleware. Add it from **Add Middleware** - template **Encoded Characters** - and attach it to sensitive routes. Every character is rejected by default; tick one only if a backend genuinely needs it.

---

## ForwardAuth response size limit

A compromised or misbehaving auth server could return a very large response body to the forwardAuth subrequest. **Traefik 3.7+** adds `maxResponseBodySize` to cap it. The forwardAuth wizards (including Authentik, Authelia, and Gatekeeper) fill it as **Max Response Body Size** with `4096`, which suits the tiny responses auth servers return. Raise it if your provider returns a larger body, since Traefik fails the request when the response exceeds the limit.

---

## Traefik security advisories

Traefik Manager checks your running Traefik version against a list of known security advisories and shows a warning when your Traefik is affected - with extra urgency when a forwardAuth middleware is configured, since those are the most exposed. Keep Traefik updated; the update-available badge in the navbar shows when a newer Traefik is out.
