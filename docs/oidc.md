# OIDC / SSO Login

Traefik Manager supports **OpenID Connect (OIDC)**, either alongside the built-in password or as the sole login method. When enabled, a "Sign in with ..." button appears on the login page. Disable built-in authentication to make OIDC mandatory - see [Authentication modes](security.md#authentication-modes).

---

## How it works

1. User clicks "Sign in with [Provider]" on the login page
2. Traefik Manager fetches the provider's discovery document (`/.well-known/openid-configuration`) and redirects to the authorization endpoint
3. User authenticates at the provider
4. Provider redirects back to `/auth/oidc/callback` with an authorization code
5. Traefik Manager exchanges the code for tokens, reads the claims (fetching userinfo when the id_token lacks them), checks access control, and establishes a session

OIDC login creates the same session as password login - the user lands on the dashboard with full access.

---

## Setup

### 1. Register an application with your provider

You need a **client ID** and **client secret**. The redirect URI to register is:

```
https://your-traefik-manager.example.com/auth/oidc/callback
```

If you set [`BASE_PATH`](env-vars.md#base-path), include it:
`https://example.com/traefik-manager/auth/oidc/callback`.

The address never contains a language, also when you sign in from `/de/login`.

### 2. Configure OIDC in Traefik Manager

Go to **Settings → Authentication → OIDC / SSO** and fill in:

| Field | Description |
|-------|-------------|
| Provider URL | Issuer URL of your OIDC provider (without `/.well-known/...`). Must match the `issuer` in its discovery document, apart from a trailing `/` (see Microsoft Entra ID below). Redirects are not followed |
| Allow unencrypted provider addresses | Off by default. Only needed when the Provider URL uses `https` but the provider names `http` addresses. The client secret is then sent unencrypted. Not needed when the Provider URL itself starts with `http://` |
| Client ID | The client ID from your provider |
| Client Secret | The client secret (stored encrypted at rest) |
| Display Name | Label shown on the login button, e.g. `Keycloak` |
| Allowed Emails | Comma-separated list of emails that can log in. Empty = no email restriction |
| Allowed Groups | Comma-separated group names required. Empty = no group restriction |
| Groups Claim Key | Claim name that contains groups (default: `groups`) |
| Allow any authenticated account | Off by default. When **both** allow-lists are empty, logins are denied unless you enable this. Turn it on only if you intend to admit every account your provider authenticates |
| Automatic sign-in | Off by default. The login page silently tries OIDC first and signs you in with zero clicks when your provider already has a session |

Click **Test** next to the Provider URL to verify the discovery document is reachable, then click **Save OIDC Config** and toggle **Enable**.

### Configure with environment variables

Every field above except **Allow unencrypted provider addresses** has a matching variable, so OIDC can be set up without opening Settings:

```yaml
environment:
  - OIDC_ENABLED=true
  - OIDC_PROVIDER_URL=https://id.example.com/application/o/tm/
  - OIDC_CLIENT_ID=traefik-manager
  - OIDC_CLIENT_SECRET=your-client-secret
  - OIDC_DISPLAY_NAME=Authentik
  - OIDC_ALLOWED_GROUPS=admins
```

Each one applies while its key is absent from `manager.json`, and stops applying once you save OIDC settings in the UI. See [Environment Variables](env-vars.md#oidc) for the full list.

---

## Automatic sign-in

With **Automatic sign-in** enabled, opening the login page redirects straight to your provider with `prompt=none` - the OIDC-standard silent flow. If the provider already has a session for you, you land on the dashboard without clicking anything. If it does not (`login_required`), you get the normal login page, and no further silent attempts are made until your next browser session.

Notes:

- **The login page stays reachable.** Open `/login?auto=0` to always get the form, even with a live provider session - useful for signing in with the local password instead.
- **Logging out does not log you back in.** After logout the silent attempt is suppressed, so you see the login page as usual.
- Silent sign-in is a top-level redirect, not a hidden iframe or XHR, so it is unaffected by third-party cookie blocking.

---

## Provider examples

### Google OAuth2

1. Go to [Google Cloud Console](https://console.cloud.google.com/) → APIs & Services → Credentials
2. Create an **OAuth 2.0 Client ID** (Web application)
3. Add `https://your-traefik-manager.example.com/auth/oidc/callback` to Authorized redirect URIs

| Field | Value |
|-------|-------|
| Provider URL | `https://accounts.google.com` |
| Groups Claim Key | *(leave default - Google does not expose groups)* |
| Allowed Emails | Restrict to your domain or specific addresses |

### Microsoft Entra ID

| Field | Value |
|---|---|
| Provider URL | `https://login.microsoftonline.com/<tenant-id>/v2.0` with the directory ID (recommended). Domain tenant URLs such as `https://login.microsoftonline.com/contoso.com` also work. `common` and `organizations` are not supported |

### Keycloak

| Field | Value |
|-------|-------|
| Provider URL | `https://keycloak.example.com/realms/your-realm` |
| Groups Claim Key | `groups` |
| Allowed Groups | Your Keycloak group name, e.g. `traefik-admins` |

In Keycloak: create a client with **Standard Flow** enabled, set the redirect URI, and add the `groups` mapper under Client Scopes so groups appear in the token.

### Authentik

| Field | Value |
|-------|-------|
| Provider URL | `https://authentik.example.com/application/o/your-app/` |
| Groups Claim Key | `groups` |
| Allowed Groups | Your Authentik group name |

In Authentik: create an OAuth2/OpenID Provider and a corresponding Application. Use **Authorization Code** flow. Either client type works - Traefik Manager sends a PKCE challenge, which public clients require.

---

## Access control

Both filters are optional and independent:

- **Allowed Emails** - if set, the user's `email` claim must be in this list, and the provider must confirm it with `email_verified` in the same answer (id_token or userinfo) that holds the address. A provider that leaves the claim out is refused: map the claim, or use Allowed Groups. Useful for allowing specific people from a shared provider (e.g. a Google Workspace domain).
- **Allowed Groups** - if set, at least one of the user's groups must match. Useful for restricting by Keycloak or Authentik role.

If both are set, **both** conditions must pass.

If you leave both empty, access is **denied by default** - a successful login at your provider is not enough on its own. To intentionally allow every account your provider authenticates, enable **Allow any authenticated account**.

---

## Mobile app

OIDC login applies to the **web UI only**. The mobile app authenticates via API key (`X-Api-Key` header) regardless of which login method is configured on the web.

If you use OIDC to log in to the web UI, generate an API key via **Settings → Authentication → API Keys**, then enter that key in the mobile app's Server settings. The process is identical to password-based login.

---

## Rate limiting

`/auth/oidc/login` is rate-limited to **10 requests per minute per IP**, `/auth/oidc/callback` to **30**.

---

## Security notes

- The OIDC client secret is **encrypted at rest** using Fernet symmetric encryption (the same key used for TOTP secrets).
- The authorization request uses **PKCE** (`S256`).
- The `state` parameter is validated on callback to prevent CSRF attacks.
- Creating keys and changing sign-in settings needs a new sign-in at the provider (**Sign in again**). It opens in a small window and the action goes on by itself afterwards. When the browser blocks the window, or in the iOS home screen app, the page itself goes to the provider: start the action again after it, within 5 minutes. Finish the sign-in within 10 minutes. When the provider sends `auth_time`, it must not be older than that request or than 5 minutes. Providers that do not send it are trusted to have asked, and the log says so.
- A `nonce` is sent in the authorization request and checked against the id_token on return.
- The id_token must be signed with an algorithm the provider lists (RS, PS, ES or HS, 256 to 512). RSA keys need at least 1024 bits.
- A provider on `https` that names `http` addresses in its discovery document is refused, because the client secret would travel unencrypted. **Test** and the log name the addresses. Correct the public address in the provider's settings, or its reverse proxy headers. If you cannot, turn on **Allow unencrypted provider addresses**. A provider URL that starts with `http://` still works.
- Provider addresses in link-local, multicast and reserved ranges are refused. Private addresses are allowed.
- Token exchange and userinfo fetch happen server-side - no tokens are exposed to the browser.
