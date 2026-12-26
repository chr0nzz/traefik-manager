<div align="center">

<p align="center">
<a href="https://traefik-manager.xyzlab.dev/ui-examples.html"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/public/images/hero-dark.svg">
  <img src="docs/public/images/hero-light.svg" width="830" alt="Traefik Manager: run Traefik, skip the YAML. A clean, self-hosted web UI for your Traefik reverse proxy." />
</picture></a>
</p>

# Traefik Manager

**A clean, self-hosted web UI for your Traefik reverse proxy.**

Routes, middlewares, Services, Plugins, certificates, crowdsec and logs, without editing YAML by hand.

[![Version](https://img.shields.io/github/v/release/chr0nzz/traefik-manager)](https://github.com/chr0nzz/traefik-manager/releases)
[![Build](https://img.shields.io/github/actions/workflow/status/chr0nzz/traefik-manager/docker.yml?logo=githubactions&logoColor=white&label=build)](https://github.com/chr0nzz/traefik-manager/actions/workflows/docker.yml)
[![Tests](https://img.shields.io/github/actions/workflow/status/chr0nzz/traefik-manager/tests.yml?branch=dev&logo=githubactions&logoColor=white&label=tests)](https://github.com/chr0nzz/traefik-manager/actions/workflows/tests.yml)
[![Docker Image](https://img.shields.io/badge/ghcr.io-chr0nzz%2Ftraefik--manager-blue?logo=docker&logoColor=white)](https://github.com/chr0nzz/traefik-manager/pkgs/container/traefik-manager)
[![License](https://img.shields.io/badge/license-GPL--3.0-blue)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-xyzlab.dev-blue)](https://traefik-manager.xyzlab.dev/)

[![Stars](https://img.shields.io/github/stars/chr0nzz/traefik-manager?logo=github&color=e3b341)](https://github.com/chr0nzz/traefik-manager/stargazers)
[![Issues](https://img.shields.io/github/issues/chr0nzz/traefik-manager?logo=github)](https://github.com/chr0nzz/traefik-manager/issues)
[![Discord](https://img.shields.io/badge/Discord-join-5865F2?logo=discord&logoColor=white)](https://discord.gg/vRQCMrrjtz)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Sponsor-ff5f5f?logo=ko-fi&logoColor=white)](https://ko-fi.com/chr0nzz)
[![Translation status](https://hosted.weblate.org/widget/traefik-manager/svg-badge.svg)](https://hosted.weblate.org/engage/traefik-manager/)

<sub>Built for homelabbers who love Traefik but hate editing YAML at 2am.</sub>

**[Screenshots](https://traefik-manager.xyzlab.dev/ui-examples.html)** · **[Demo](#try-the-demo)** · **[Install](#install)** · **[Apps and tools](#apps-and-tools)** · **[Docs](https://traefik-manager.xyzlab.dev/)**

</div>

---

## Try the demo

A real Traefik with sample routes, certificates, CrowdSec decisions and live logs. Nothing to install.

[![Open in Codespaces](https://img.shields.io/badge/Open_in-Codespaces-181717?style=for-the-badge&logo=github&logoColor=white)](https://codespaces.new/chr0nzz/tm-demo)
[![Launch on Killercoda](https://img.shields.io/badge/Launch_on-Killercoda-0077B5?style=for-the-badge&logo=linux&logoColor=white)](https://killercoda.com/xyzlab-dev/scenario/traefik-manager)
[![Run locally](https://img.shields.io/badge/Run-locally-2496ED?style=for-the-badge&logo=docker&logoColor=white)](https://github.com/chr0nzz/tm-demo)

[![Traefik Manager](https://img.shields.io/badge/dynamic/regex?url=https%3A%2F%2Fraw.githubusercontent.com%2Fchr0nzz%2Ftm-demo%2Fmain%2Fcompose.yaml&search=traefik-manager%3A(%5B0-9.%5D%2B)&replace=v%241&label=Traefik%20Manager&color=blue)](https://github.com/chr0nzz/tm-demo/blob/main/compose.yaml)
[![Traefik](https://img.shields.io/badge/dynamic/regex?url=https%3A%2F%2Fraw.githubusercontent.com%2Fchr0nzz%2Ftm-demo%2Fmain%2Fcompose.yaml&search=traefik%3Av(%5B0-9.%5D%2B)&replace=v%241&label=Traefik&logo=traefikproxy&logoColor=white&color=24A1C1)](https://github.com/chr0nzz/tm-demo/blob/main/compose.yaml)
[![Port](https://img.shields.io/badge/port-5000-555)](https://github.com/chr0nzz/tm-demo#traefik-manager-demo)
[![Password](https://img.shields.io/badge/password-traefik--demo-555)](https://github.com/chr0nzz/tm-demo#traefik-manager-demo)
[![Updated](https://img.shields.io/github/last-commit/chr0nzz/tm-demo?label=updated)](https://github.com/chr0nzz/tm-demo/commits/main)

```bash
git clone https://github.com/chr0nzz/tm-demo && cd tm-demo && docker compose up -d
```

<sub>Killercoda needs a free login and runs 1 hour per session. Codespaces uses your free hours. The mobile app has its own demo: **Try Demo** on the connect screen.</sub>

---

## Install

```bash
curl -fsSL https://get-traefik.xyzlab.dev | bash
```

Installs the `tm` CLI and walks you through Traefik + Traefik Manager, Traefik Manager on its own, or an agent for a remote host.

<table>
<tr>
<td align="center" width="25%" valign="top">
<a href="https://traefik-manager.xyzlab.dev/tm-cli.html"><img src="https://cdn.jsdelivr.net/gh/selfhst/icons@main/png/windows-terminal.png" width="44" height="44" alt=""><br><b>Installer</b></a><br>
<sub>Full stack, TM only or agent, in one command</sub>
</td>
<td align="center" width="25%" valign="top">
<a href="https://traefik-manager.xyzlab.dev/docker.html"><img src="docs/public/images/i-docker.png" width="44" height="44" alt=""><br><b>Docker</b></a><br>
<sub>Compose next to an existing Traefik</sub>
</td>
<td align="center" width="25%" valign="top">
<a href="https://traefik-manager.xyzlab.dev/podman.html"><img src="docs/public/images/i-podman.png" width="44" height="44" alt=""><br><b>Podman</b></a><br>
<sub>Rootless, Quadlet, SELinux</sub>
</td>
<td align="center" width="25%" valign="top">
<a href="https://traefik-manager.xyzlab.dev/linux.html"><img src="docs/public/images/i-linux.png" width="44" height="44" alt=""><br><b>Linux</b></a><br>
<sub>Native Python with systemd</sub>
</td>
</tr>
<tr>
<td align="center" width="25%" valign="top">
<a href="https://traefik-manager.xyzlab.dev/unraid.html"><img src="docs/public/images/i-unraid.png" width="44" height="44" alt=""><br><b>Unraid</b></a><br>
<sub>Community Applications template</sub>
</td>
<td align="center" width="25%" valign="top">
<a href="https://traefik-manager.xyzlab.dev/umbrel.html"><img src="docs/public/images/i-umbrel.png" width="44" height="44" alt=""><br><b>umbrelOS</b></a><br>
<sub>Community app store</sub>
</td>
<td align="center" width="25%" valign="top">
<a href="https://traefik-manager.xyzlab.dev/agent.html"><img src="docs/public/images/icon.png" width="44" height="44" alt=""><br><b>Agent</b></a><br>
<sub>Manage Traefik on remote hosts</sub>
</td>
<td align="center" width="25%" valign="top">
<a href="https://traefik-manager.xyzlab.dev/beta.html"><img src="https://cdn.jsdelivr.net/gh/jdecked/twemoji@16.0.1/assets/72x72/1f9ea.png" width="44" height="44" alt=""><br><b>Beta</b></a><br>
<sub>Try upcoming features early</sub>
</td>
</tr>
</table>

<details>
<summary><b>Docker Compose example</b></summary>

```yaml
services:
  traefik-manager:
    image: ghcr.io/chr0nzz/traefik-manager:latest
    container_name: traefik-manager
    restart: unless-stopped
    ports:
      - "5000:5000"
    environment:
      - COOKIE_SECURE=false
    volumes:
      - /path/to/traefik/dynamic.yml:/app/config/dynamic.yml
      - /path/to/traefik-manager/config:/app/config
      - /path/to/traefik-manager/backups:/app/backups
```

Open **http://your-server:5000** and the setup wizard takes it from there.

</details>

---

## Features

| | |
|---|---|
| **Routes** | HTTP, TCP and UDP with multiple domains and backends, sticky sessions, health checks, TLS profiles and guided presets |
| **Services** | Load balancer, weighted, mirroring and failover services |
| **Middlewares** | 30 wizards, a raw YAML editor and reusable templates |
| **Dashboard and Route Map** | App grid with health, and a live map from the internet to each backend |
| **Certificates** | Everything in `acme.json` with expiry, unused and orphaned certs, safe removal with backup |
| **Monitoring** | Router and service health, provider tabs, CVE advisories for your Traefik version |
| **Logs and CrowdSec** | Access log analytics, attacks, bans and decisions, optional local GeoIP map |
| **Notifications** | Nine destinations with categories, quiet hours and digests |
| **Static config** | Edit `traefik.yml` and restart Traefik from the UI |
| **Plugins** | Install plugins and see which middlewares use them |
| **Backups** | Automatic local backups plus git push with history and restore |
| **Multi-server** | A small Go agent manages Traefik on any remote host |
| **Security** | bcrypt, TOTP, OIDC, per-device API keys, CSRF, rate limiting, secrets encrypted at rest |

Full list in the [documentation](https://traefik-manager.xyzlab.dev/overview.html).

---

## Apps and tools

<table>
<tr>
<td align="center" width="25%" valign="top">
<a href="https://github.com/chr0nzz/tm-cli"><img src="https://cdn.jsdelivr.net/gh/selfhst/icons@main/png/windows-terminal.png" width="44" height="44" alt=""><br><b>tm CLI</b></a><br>
<sub>Install, update and repair the stack</sub><br><br>
<a href="https://github.com/chr0nzz/tm-cli/releases/latest"><img src="https://img.shields.io/github/v/release/chr0nzz/tm-cli?label=tm" alt="tm CLI release"></a><br>
<sub><a href="https://traefik-manager.xyzlab.dev/tm-cli.html">Docs</a> · <a href="https://github.com/chr0nzz/tm-cli">Repo</a></sub>
</td>
<td align="center" width="25%" valign="top">
<a href="https://github.com/chr0nzz/traefik-manager-mobile"><img src="docs/public/images/icon.png" width="44" height="44" alt=""><br><b>Mobile app</b></a><br>
<sub>Native Android and iOS</sub><br><br>
<a href="https://github.com/chr0nzz/traefik-manager-mobile/releases/latest"><img src="https://img.shields.io/github/v/release/chr0nzz/traefik-manager-mobile?label=mobile" alt="Mobile release"></a><br>
<sub><a href="https://traefik-manager.xyzlab.dev/mobile.html">Docs</a> · <a href="https://github.com/chr0nzz/traefik-manager-mobile">Repo</a> · <a href="https://testflight.apple.com/join/zjT2P6JN">TestFlight</a></sub>
</td>
<td align="center" width="25%" valign="top">
<a href="https://github.com/chr0nzz/tm-UmbrelOS"><img src="docs/public/images/i-umbrel.png" width="44" height="44" alt=""><br><b>umbrelOS</b></a><br>
<sub>Community app store with TM and agent</sub><br><br>
<a href="https://github.com/chr0nzz/tm-UmbrelOS"><img src="https://img.shields.io/badge/dynamic/yaml?url=https%3A%2F%2Fraw.githubusercontent.com%2Fchr0nzz%2Ftm-UmbrelOS%2Fmain%2Ftm-traefik-manager%2Fumbrel-app.yml&query=%24.version&label=umbrel&prefix=v&color=blue" alt="umbrelOS app version"></a><br>
<sub><a href="https://traefik-manager.xyzlab.dev/umbrel.html">Docs</a> · <a href="https://github.com/chr0nzz/tm-UmbrelOS">Repo</a></sub>
</td>
<td align="center" width="25%" valign="top">
<a href="https://github.com/chr0nzz/unraid-templates"><img src="docs/public/images/i-unraid.png" width="44" height="44" alt=""><br><b>Unraid</b></a><br>
<sub>Community Applications templates</sub><br><br>
<a href="https://github.com/chr0nzz/unraid-templates"><img src="https://img.shields.io/badge/templates-TM_%2B_agent-F15A2C" alt="Unraid templates"></a><br>
<sub><a href="https://traefik-manager.xyzlab.dev/unraid.html">Docs</a> · <a href="https://github.com/chr0nzz/unraid-templates">Repo</a></sub>
</td>
</tr>
</table>

<p align="center">
<a href="https://play.google.com/store/apps/details?id=dev.chr0nzz.traefikmanager"><img src="static/icons/GetItOnGooglePlay.svg" alt="Get it on Google Play" height="44" /></a>
<a href="https://apps.apple.com/us/app/traefik-manager/id6826725061"><img src="static/icons/DownloadOnTheAppStore.svg" alt="Download on the App Store" height="44" /></a>
<a href="https://apps.obtainium.imranr.dev/redirect?r=obtainium://add/https://github.com/chr0nzz/traefik-manager-mobile"><img src="static/icons/GetItOnObtainium.png" alt="Get it on Obtainium" height="44" /></a>
</p>

---

<details>
<summary><b>Built with</b></summary>

| Layer | Technology |
| --- | --- |
| Backend | Python 3.11 · Flask 3.1 · Gunicorn |
| Agent | Go 1.25 · Alpine |
| Config | ruamel.yaml, preserving comments and Go templates |
| Auth | bcrypt · pyotp · CSRF · Flask-Limiter · Fernet |
| Frontend | Vanilla JS · Tailwind 3.4 · Phosphor Icons · Monaco · Twemoji country flags (CC-BY 4.0) |
| Geolocation | maxminddb · DB-IP Lite, local lookups only |
| Tests | pytest · ruff · `go test`, on every pull request |

All JS and CSS is bundled at build time. Nothing is fetched from a CDN at runtime.

</details>

## Contributing

Pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for reporting bugs, suggesting features, and running the project locally.

### Contributors

<p align="center">
<a href="https://github.com/chr0nzz" title="chr0nzz (@chr0nzz) - creator and maintainer"><img src="https://images.weserv.nl/?url=github.com/chr0nzz.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="chr0nzz"></a>
<a href="https://github.com/fbnlrz" title="Fabi (@fbnlrz) - client-IP feature set, guided route presets, config-safety fixes"><img src="https://images.weserv.nl/?url=github.com/fbnlrz.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="fbnlrz"></a>
<a href="https://github.com/adrianrp1988" title="Adrian Rodriguez (@adrianrp1988) - TCP middlewares on TCP routes"><img src="https://images.weserv.nl/?url=github.com/adrianrp1988.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="adrianrp1988"></a>
<a href="https://github.com/akanealw" title="@akanealw - Authelia forward-auth template fix"><img src="https://images.weserv.nl/?url=github.com/akanealw.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="akanealw"></a>
<a href="https://github.com/maca134" title="@maca134 - horizontally resizable modals"><img src="https://images.weserv.nl/?url=github.com/maca134.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="maca134"></a>
<a href="https://github.com/nofuturekid" title="Thomas Kroll (@nofuturekid) - route health check for Traefik internal routers"><img src="https://images.weserv.nl/?url=github.com/nofuturekid.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="nofuturekid"></a>
<a href="https://github.com/slywalker01" title="@slywalker01 - French translation"><img src="https://images.weserv.nl/?url=github.com/slywalker01.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="slywalker01"></a>
<a href="https://github.com/pouda" title="Romaric Worobel (@pouda) - French translation"><img src="https://images.weserv.nl/?url=github.com/pouda.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="pouda"></a>
<a href="https://github.com/hxgoxo" title="Hugo HB BREY (@hxgoxo) - French translation"><img src="https://images.weserv.nl/?url=github.com/hxgoxo.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="hxgoxo"></a>
<a href="https://github.com/vblogio" title="Cédric Quillévéré (@vblogio) - French translation"><img src="https://images.weserv.nl/?url=github.com/vblogio.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="vblogio"></a>
<a href="https://github.com/Taikylah" title="@Taikylah - French translation"><img src="https://images.weserv.nl/?url=github.com/Taikylah.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="Taikylah"></a>
<a href="https://github.com/TehoorMarjan" title="Tehoor Marjan (@TehoorMarjan) - French translation"><img src="https://images.weserv.nl/?url=github.com/TehoorMarjan.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="TehoorMarjan"></a>
<a href="https://github.com/shrimphorticulturist" title="@shrimphorticulturist - French translation"><img src="https://images.weserv.nl/?url=github.com/shrimphorticulturist.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="shrimphorticulturist"></a>
<a href="https://github.com/stilicho2011" title="@stilicho2011 - Russian translation"><img src="https://images.weserv.nl/?url=github.com/stilicho2011.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="stilicho2011"></a>
<a href="https://github.com/stopspazzing" title="Jeremy Zimmerman (@stopspazzing) - keep http3 settings when saving an entry point"><img src="https://images.weserv.nl/?url=github.com/stopspazzing.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="stopspazzing"></a>
<a href="https://github.com/WhiPaper" title="Heejong Jo (@WhiPaper) - Korean translation"><img src="https://images.weserv.nl/?url=github.com/WhiPaper.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="WhiPaper"></a>
<a href="https://github.com/jayhemnani9910" title="Jay Hemnani (@jayhemnani9910) - keep services that another config file still uses"><img src="https://images.weserv.nl/?url=github.com/jayhemnani9910.png&w=96&h=96&fit=cover&mask=circle" width="48" height="48" alt="jayhemnani9910"></a>
</p>

Thanks as well to everyone who has opened an issue or a discussion - several features started as a question from someone running into something unexpected.

## Supporters

Thank you to everyone who supports Traefik Manager on [Ko-fi](https://ko-fi.com/chr0nzz).

<h3 align="center">rebru - Reto Brühlmann</h3>

<p align="center"><b>akaNealW · Simon</b></p>

<p align="center"><sub>m · SmithTech · Misaka Milobo</sub></p>

## Stats

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/chr0nzz/chr0nzz/main/profile/stars-dark.svg" />
  <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/chr0nzz/chr0nzz/main/profile/stars-light.svg" />
  <img src="https://raw.githubusercontent.com/chr0nzz/chr0nzz/main/profile/stars-dark.svg" alt="star history" />
</picture>

<p align="center">
 <a href="https://www.star-history.com/chr0nzz/traefik-manager">
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/badge?repo=chr0nzz/traefik-manager&type=rank&theme=dark" /><source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/badge?repo=chr0nzz/traefik-manager&type=rank" /><img alt="Star History Rank" src="https://api.star-history.com/badge?repo=chr0nzz/traefik-manager&type=rank" /></picture> <picture><source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/badge?repo=chr0nzz/traefik-manager&type=trending&theme=dark" /><source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/badge?repo=chr0nzz/traefik-manager&type=trending" /><img alt="GitHub Trending Repository of the Day" src="https://api.star-history.com/badge?repo=chr0nzz/traefik-manager&type=trending" /></picture>
 </a>
</p>

</div>


## License

[GPL-3.0](LICENSE)
