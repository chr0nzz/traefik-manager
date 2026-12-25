# Browser test

Opens every tab, dialog and settings pane of a container in headless Chrome, with sample data and without internet.

```bash
scripts/browser/run.sh                          # builds the image first
scripts/browser/run.sh traefik-manager:local    # an image that is there
```

| Needs | |
|---|---|
| Docker, Go, Node 22 or later | |
| Chrome or Chromium | From `PATH`, or `TM_CHROME` |

| Part | What | Fails on |
|---|---|---|
| `again` | Creates an API key with OIDC and a provider of its own: "Sign in again" in a window, closed, refused, cancelled, finished late and with windows blocked. The provider sends `Cross-Origin-Opener-Policy`, so its window looks closed while it is open. Headless Chrome gives every window the focus, the test says which one has it | A key that is not made, a page that is left or keeps waiting, a save that is refused, a script error |
| `walk` | 12 views: English, German and Persian, dark and light, desktop and phone. About 150 steps each | A page error, a console error, a policy violation, a page without the policy, an answer of 400 or more that is not listed, a request to another host, a dialog nobody opened, a page that scrolls sideways |
| `base` | One view under `BASE_PATH=/tm` | The same |
| `hostile` | Names, addresses, file names, log lines and error texts that try to break out, once with the policy off and once with it on | A script that ran, markup or a handler made from data |

| Variable | |
|---|---|
| `TM_BROWSER_PARTS` | `again walk base hostile` |
| `TM_WALK` | One view, such as `fa-dark-phone` |
| `TM_PARALLEL` | Views at the same time, 3. At most 4 sign-ins a minute, Traefik Manager allows 5 |
| `TM_SHOTS` | Folder for a picture of every step, movements finished, to compare two images |
| `TM_LOGS` | File for the log of the container when something failed |

| File | |
|---|---|
| `chrome.mjs` | Talks to Chrome over the DevTools protocol, with the WebSocket of Node |
| `steps.mjs` | What is opened. A new tab, dialog or pane goes in here |
| `data.mjs` | The sample data, plain or hostile |
| `again.mjs`, `walk.mjs`, `hostile.mjs` | The checks. `EXPECTED` in `walk.mjs` lists the refusals that are right, each with a reason |

No Playwright: the test needs to open pages, run code in them and read events, about 200 lines. That is less than a package that has to be updated and audited, and it uses the Chrome that is installed. Nothing of this is in the image.

The services are the stub of `contract/`: `go run . serve`. The network is internal, so a request to the internet fails here too.
