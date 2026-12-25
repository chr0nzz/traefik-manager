#!/bin/sh
set -e

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VENDOR="$REPO_ROOT/static/vendor"
FETCH="$REPO_ROOT/scripts/fetch-asset.sh"   # verifies every download against vendor-assets.sha256
PROGRAM="$REPO_ROOT/traefik-manager"
cd "$REPO_ROOT"

case "$#:${1:-}" in
  0:) WANTED=yes ;;
  1:--no-program) WANTED= ;;
  *) echo "usage: $0 [--no-program]   --no-program: the page files only, for a program you build yourself" >&2; exit 2 ;;
esac

NEW=
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK" ${NEW:+"$NEW"}' EXIT
trap 'exit 1' HUP INT TERM

refuse() {
  echo "ERROR: $1" >&2
  echo "       The program was not replaced. Do not restart Traefik Manager now: a running one goes on as before." >&2
  echo "       Then run this again: bash $REPO_ROOT/scripts/setup-assets.sh" >&2
  exit 1
}

fetch() {
  curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --tlsv1.2 \
       --retry 3 --retry-delay 2 --max-time 600 --max-filesize 268435456 -o "$2" "$1"
}

if [ -n "$WANTED" ]; then
  VERSION="$(sed -n 's/^const App = "\([^"]*\)"$/\1/p' internal/version/version.go)"
  printf '%s\n' "$VERSION" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?' || refuse "No version in internal/version/version.go."
  case "$(uname -m)" in
    x86_64|amd64)  NAME=traefik-manager-linux-amd64 ;;
    aarch64|arm64) NAME=traefik-manager-linux-arm64 ;;
    armv7*|armv8l) NAME=traefik-manager-linux-armv7 ;;
    *) refuse "There is no program for $(uname -m), only for amd64, arm64 and armv7." ;;
  esac
  if [ -d "$PROGRAM" ] && [ ! -L "$PROGRAM" ]; then
    refuse "$PROGRAM is a folder. Move it away."
  fi
  if [ -n "$(find "$REPO_ROOT" -prune -perm -0002)" ]; then
    echo "WARNING: every user of this machine can change $REPO_ROOT. Run: chmod o-w $REPO_ROOT" >&2
  fi
  BASE="https://github.com/chr0nzz/traefik-manager/releases/download/v$VERSION"
  fetch "$BASE/SHA256SUMS" "$WORK/SHA256SUMS" || refuse "Could not download the checksums of version $VERSION from $BASE."
  EXPECTED="$(awk -v n="$NAME" '$2 == n || $2 == "*" n { print $1 }' "$WORK/SHA256SUMS")"
  printf '%s\n' "$EXPECTED" | grep -Eqx '[0-9a-f]{64}' && [ "${#EXPECTED}" = 64 ] || refuse "Version $VERSION has no checksum for $NAME."
  sum() { sha256sum < "$1" | cut -d' ' -f1; }
  if [ -f "$PROGRAM" ] && [ ! -L "$PROGRAM" ] && [ "$(sum "$PROGRAM")" = "$EXPECTED" ]; then
    chmod 755 "$PROGRAM"
    echo "Traefik Manager $VERSION is there already."
  else
    echo "Downloading Traefik Manager $VERSION ($NAME)..."
    NEW="$(mktemp "$REPO_ROOT/.traefik-manager.XXXXXX")"
    fetch "$BASE/$NAME" "$NEW" || refuse "Could not download $BASE/$NAME."
    [ "$(sum "$NEW")" = "$EXPECTED" ] || refuse "$NAME does not match its checksum, it is not used."
    chmod 755 "$NEW"
    IS="$("$NEW" --version)" || refuse "$NAME does not run on this machine."
    [ "$IS" = "$VERSION" ] || refuse "$NAME says it is version $IS, not $VERSION."
  fi
fi

mkdir -p "$VENDOR/monaco" "$VENDOR/fonts/inter" "$VENDOR/fonts/jetbrains-mono" "$VENDOR/phosphor" "$VENDOR/monaco-themes"

echo "Downloading Phosphor icons..."
"$FETCH" --tar-xz "https://registry.npmjs.org/@phosphor-icons/web/-/web-2.1.1.tgz" "$WORK"
for w in regular bold fill thin light duotone; do
  cat "$WORK/package/src/$w/style.css"
done | sed 's|url("./|url("./phosphor/|g' > "$VENDOR/phosphor.css"
cp "$WORK"/package/src/*/Phosphor*.woff2 "$VENDOR/phosphor/"
cp "$WORK"/package/src/*/Phosphor*.woff "$VENDOR/phosphor/"
rm -rf "$WORK/package"

echo "Downloading QRCode..."
"$FETCH" "https://cdnjs.cloudflare.com/ajax/libs/qrcodejs/1.0.0/qrcode.min.js" "$VENDOR/qrcode.min.js"

echo "Downloading Dagre..."
"$FETCH" "https://cdn.jsdelivr.net/npm/@dagrejs/dagre@3.1.1/dist/dagre.min.js" "$VENDOR/dagre.min.js"

echo "Downloading Monaco Editor..."
"$FETCH" --tar-xz "https://registry.npmjs.org/monaco-editor/-/monaco-editor-0.52.0.tgz" "$WORK"
rm -rf "$VENDOR/monaco/vs"
mv "$WORK/package/min/vs" "$VENDOR/monaco/vs"
rm -rf "$WORK/package"

echo "Downloading the API viewer..."
"$FETCH" --tar-xz "https://registry.npmjs.org/@scalar/api-reference/-/api-reference-1.89.0.tgz" "$WORK"
mkdir -p "$VENDOR/scalar"
cp "$WORK/package/dist/browser/standalone.js" "$WORK/package/LICENSE" "$WORK/package/THIRD_PARTY_NOTICES" "$VENDOR/scalar/"
rm -rf "$WORK/package"

echo "Downloading Monaco themes..."
"$FETCH" "https://cdn.jsdelivr.net/npm/monaco-themes@0.4.4/themes/GitHub%20Light.json" "$VENDOR/monaco-themes/GitHub Light.json"
"$FETCH" "https://cdn.jsdelivr.net/npm/monaco-themes@0.4.4/themes/GitHub%20Dark.json" "$VENDOR/monaco-themes/GitHub Dark.json"

echo "Downloading Inter font..."
"$FETCH" --tar-xz "https://registry.npmjs.org/@fontsource/inter/-/inter-5.1.1.tgz" "$WORK"
cp "$WORK/package/index.css" "$VENDOR/fonts/inter.css"
sed -i \
  -e "s|url('./files/|url('./inter/|g" \
  -e 's|url("./files/|url("./inter/|g' \
  -e "s|url(./files/|url(./inter/|g" \
  "$VENDOR/fonts/inter.css"
cp "$WORK"/package/files/* "$VENDOR/fonts/inter/"
rm -rf "$WORK/package"

echo "Downloading JetBrains Mono font..."
"$FETCH" --tar-xz "https://registry.npmjs.org/@fontsource/jetbrains-mono/-/jetbrains-mono-5.1.0.tgz" "$WORK"
cp "$WORK/package/index.css" "$VENDOR/fonts/jetbrains-mono.css"
sed -i \
  -e "s|url('./files/|url('./jetbrains-mono/|g" \
  -e 's|url("./files/|url("./jetbrains-mono/|g' \
  -e "s|url(./files/|url(./jetbrains-mono/|g" \
  "$VENDOR/fonts/jetbrains-mono.css"
cp "$WORK"/package/files/* "$VENDOR/fonts/jetbrains-mono/"
rm -rf "$WORK/package"

echo "Downloading country flag font..."
"$FETCH" --tar-xz "https://registry.npmjs.org/country-flag-emoji-polyfill/-/country-flag-emoji-polyfill-0.1.10.tgz" "$WORK"
cp "$WORK/package/dist/TwemojiCountryFlags.woff2" "$VENDOR/fonts/"
cp "$WORK/package/LICENSE.md" "$VENDOR/fonts/TwemojiCountryFlags-LICENSE.md"
rm -rf "$WORK/package"

echo "Building Tailwind CSS..."
TW_BIN="$(command -v tailwindcss || true)"
if [ -z "$TW_BIN" ]; then
  ARCH="$(uname -m)"
  case "$ARCH" in
    x86_64)  TW_ARCH="linux-x64" ;;
    aarch64) TW_ARCH="linux-arm64" ;;
    armv7*)  TW_ARCH="linux-armv7" ;;
    *)       echo "Unsupported arch: $ARCH"; exit 1 ;;
  esac
  echo "Downloading tailwindcss ($TW_ARCH)..."
  if [ -w /usr/local/bin ]; then
    TW_BIN=/usr/local/bin/tailwindcss
  else
    TW_BIN="$WORK/tailwindcss"
  fi
  "$FETCH" "https://github.com/tailwindlabs/tailwindcss/releases/download/v3.4.17/tailwindcss-$TW_ARCH" \
    "$TW_BIN"
  chmod +x "$TW_BIN"
fi

"$TW_BIN" -c "$REPO_ROOT/tailwind.config.js" \
  -i "$REPO_ROOT/static/css/tailwind.input.css" \
  -o "$REPO_ROOT/static/css/tailwind.css" --minify

if ! grep -q "\.flex{" "$REPO_ROOT/static/css/tailwind.css"; then
  echo "ERROR: Tailwind build produced no utility classes - check that $REPO_ROOT/internal/pages/templates exists and is readable."
  exit 1
fi

if [ -n "$NEW" ]; then
  mv -fT "$NEW" "$PROGRAM"
  NEW=
fi
if [ -d "$REPO_ROOT/venv/bin" ] && [ ! -e "$REPO_ROOT/venv/bin/flask" ]; then
  ln -sfn ../../traefik-manager "$REPO_ROOT/venv/bin/flask"
fi

echo "Done."
