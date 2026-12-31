# TLS Options Tab

The **TLS Options** tab manages `tls.options` profiles in your dynamic config. These profiles control TLS version, cipher suites, curve preferences, and client authentication for routers that reference them.

Enable this tab via **Settings - Interface - Tabs - TLS Options**.

## What it shows

A card per named TLS options profile defined across all mounted config files. Each card shows the profile name, a summary line (min version, max version, SNI strict, mTLS), the cipher-suite count, curves, ALPN protocols and client auth type, a [post-quantum badge](post-quantum.md#badges), how many routes reference the profile, and the config file it lives in.

Details, edit and delete live in a hover rail in the card's top right; clicking anywhere else opens the detail panel, which adds the routes using the profile and its raw YAML.

## Creating a profile

Click **Add TLS Profile** and fill in:

| Field | Description |
|---|---|
| Config File | Shown when multiple config files are mounted. Select an existing file or **+ New file…** to name one. |
| Profile Name | The key used in `tls.options` and referenced in router configs (e.g. `modern`, `strict`, `default`). Cannot be changed after creation. |
| Min TLS Version | Default, TLS 1.0, 1.1, 1.2 or 1.3. Recommended: TLS 1.2. |
| Max TLS Version | Default, or an upper bound. |
| SNI Strict | Reject connections with no or mismatched SNI. Requires non-wildcard certificates. |
| Cipher Suites | One cipher per line. Leave empty to use Traefik defaults. Only applies to TLS 1.0-1.2 (TLS 1.3 ciphers are not configurable). |
| Curve Preferences | Key exchange names, one per line (e.g. `X25519MLKEM768`, `X25519`, `CurveP256`). Leave empty for Traefik defaults. The [post-quantum presets](post-quantum.md#presets) fill it in one click. |
| ALPN Protocols | One per line. Leave empty for Traefik's default `h2, http/1.1, acme-tls/1`; if you set them, keep `acme-tls/1` when using ACME TLS challenges. |
| Client Auth Type | Enables mTLS. Options: `NoClientCert`, `RequestClientCert`, `RequireAnyClientCert`, `VerifyClientCertIfGiven`, `RequireAndVerifyClientCert`. |
| CA Files | Paths to CA certificate files inside the container, one per line. Shown once a client auth type is selected. |

TLS versions, cipher suites, curves and the client auth type are checked on save. An unknown name, a curve the server's Traefik version [does not accept](post-quantum.md#names-traefik-does-not-accept), or a minimum above the maximum, is refused.

Editing a profile changes only what you change in the form. Settings the form does not show, such as `disableSessionTickets`, stay in the file. A `clientAuth` block with `caFiles` and no type shows no client auth type and stays as it is; choose `NoClientCert` to remove it.

## Example - hardened modern profile

```yaml
tls:
  options:
    modern:
      minVersion: VersionTLS12
      sniStrict: true
      cipherSuites:
        - TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384
        - TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384
        - TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305
        - TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305
      curvePreferences:
        - X25519MLKEM768
        - X25519
        - CurveP256
```

## Renaming and deleting

Renaming a profile moves every router using it to the new name. Deleting one a router still uses is refused, and the message names the routers. Disabled routes count too. A name another profile has is refused. So is a profile an entry point of the static config uses.

The profile `default` covers every route with TLS and no profile of its own. Before it is deleted or renamed, TM names those routes and asks. If `default` asks for client certificates, they stop asking for one.

## Ready for post-quantum only?

Below the profiles, one block per server checks who would be locked out if it accepted only post-quantum encryption. See [Post-quantum TLS](post-quantum.md#ready-for-post-quantum-only). After the check you can [switch the server](post-quantum.md#switch-to-post-quantum-only) and back.

## Assigning a profile to a router

In the **Add / Edit Route** form, open the **Certificate** tab and select a profile from the **TLS Options Profile** dropdown. It is hidden while **Cert Resolver** is **No TLS**. TM writes `tls.options: <name>` to the router config.

The list is read again each time the form opens, so a profile added to a config file by hand is there too.

Traefik documentation: [TLS Options](https://doc.traefik.io/traefik/reference/routing-configuration/http/tls/tls-options/)
