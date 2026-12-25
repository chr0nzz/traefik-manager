#!/bin/sh
set -e

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CSS="$REPO_ROOT/static/css/tailwind.css"
LIVE="$REPO_ROOT/static/vendor"
OLD="$REPO_ROOT/static/.vendor.old"
OLD_CSS="$REPO_ROOT/static/css/.tailwind.old"
FETCH="$REPO_ROOT/scripts/fetch-asset.sh"   # verifies every download against vendor-assets.sha256
PROGRAM="$REPO_ROOT/traefik-manager"
TAILWIND=4.3.5
cd "$REPO_ROOT"

case "$#:${1:-}" in
  0:) WANTED=yes OPTION= ;;
  1:--no-program) WANTED= OPTION=" --no-program" ;;
  *) echo "usage: $0 [--no-program]   --no-program: the page files only, for a program you build yourself" >&2; exit 2 ;;
esac

NEW=
NEW_CSS=
TW_OWN=
VENDOR=
WORK="$(mktemp -d)"

back() {
  if [ -e "$OLD" ]; then
    if [ -e "$OLD_CSS" ]; then mv -fT "$OLD_CSS" "$CSS"; fi
    rm -rf "$LIVE"
    mv -T "$OLD" "$LIVE"
  fi
  rm -f "$OLD_CSS"
}

trap 'back; rm -rf "$WORK" ${NEW:+"$NEW"} ${NEW_CSS:+"$NEW_CSS"} ${TW_OWN:+"$TW_OWN"} ${VENDOR:+"$VENDOR"}' EXIT
trap 'exit 1' HUP INT TERM

refuse() {
  echo "ERROR: $1" >&2
  echo "       The program was not replaced. Do not restart Traefik Manager now: a running one goes on as before." >&2
  echo "       Then run this again: bash $REPO_ROOT/scripts/setup-assets.sh$OPTION" >&2
  exit 1
}

fetch() {
  curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --tlsv1.2 \
       --retry 3 --retry-delay 2 --max-time 600 --max-filesize 268435456 -o "$2" "$1"
}

sum() { sha256sum < "$1" | cut -d' ' -f1; }

expected() {
  FOUND="$(awk -v n="$1" '$2 == n || $2 == "*" n { print $1 }' "$WORK/SHA256SUMS")"
  printf '%s\n' "$FOUND" | grep -Eqx '[0-9a-f]{64}' && [ "${#FOUND}" = 64 ] || refuse "Version $VERSION has no checksum for $1."
}

if [ -d "$CSS" ] && [ ! -L "$CSS" ]; then
  refuse "$CSS is a folder. Move it away."
fi
back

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
  expected "$NAME"
  EXPECTED="$FOUND"
  expected tailwind.css
  EXPECTED_CSS="$FOUND"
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
  if [ ! -f "$CSS" ] || [ -L "$CSS" ] || [ "$(sum "$CSS")" != "$EXPECTED_CSS" ]; then
    echo "Downloading the stylesheet of version $VERSION..."
    mkdir -p "$REPO_ROOT/static/css"
    NEW_CSS="$(mktemp "$REPO_ROOT/static/css/.tailwind.XXXXXX")"
    fetch "$BASE/tailwind.css" "$NEW_CSS" || refuse "Could not download $BASE/tailwind.css."
    [ "$(sum "$NEW_CSS")" = "$EXPECTED_CSS" ] || refuse "tailwind.css does not match its checksum, it is not used."
  fi
else
  TW_BIN="$(command -v tailwindcss || true)"
  if [ -n "$TW_BIN" ] && ! "$TW_BIN" --help 2>/dev/null | grep -qF "tailwindcss v$TAILWIND"; then
    TW_BIN=
  fi
  if [ -z "$TW_BIN" ]; then
    case "$(uname -m)" in
      x86_64|amd64)  TW_ARCH=linux-x64 ;;
      aarch64|arm64) TW_ARCH=linux-arm64 ;;
      *) refuse "Tailwind CSS $TAILWIND has no program for $(uname -m), only for amd64 and arm64. Build the page files on such a machine, or run this without --no-program." ;;
    esac
    for libc in /lib/ld-musl-*; do
      if [ -e "$libc" ]; then TW_ARCH="$TW_ARCH-musl"; break; fi
    done
  fi
  echo "Building Tailwind CSS..."
  if [ -z "$TW_BIN" ]; then
    echo "Downloading tailwindcss $TAILWIND ($TW_ARCH)..."
    TW_OWN="$(mktemp "$REPO_ROOT/.tailwindcss.XXXXXX")"
    "$FETCH" "https://github.com/tailwindlabs/tailwindcss/releases/download/v$TAILWIND/tailwindcss-$TW_ARCH" "$TW_OWN"
    chmod 700 "$TW_OWN"
    TW_BIN="$TW_OWN"
  fi

  mkdir -p "$REPO_ROOT/static/css"
  NEW_CSS="$(mktemp "$REPO_ROOT/static/css/.tailwind.XXXXXX")"
  if ! "$TW_BIN" -i "$REPO_ROOT/static/css/tailwind.input.css" -o "$NEW_CSS" --minify; then
    refuse "Tailwind does not run on this machine. On Alpine it needs: apk add libstdc++"
  fi

  if ! grep -q "\.flex{" "$NEW_CSS"; then
    refuse "Tailwind found no classes. Check that $REPO_ROOT/internal/pages/templates is there and can be read."
  fi
fi

VENDOR="$(mktemp -d "$REPO_ROOT/static/.vendor.XXXXXX")"
mkdir -p "$VENDOR/monaco" "$VENDOR/fonts/inter" "$VENDOR/fonts/jetbrains-mono" "$VENDOR/phosphor" "$VENDOR/monaco-themes"

echo "Downloading Phosphor icons..."
"$FETCH" --tar-xz "https://registry.npmjs.org/@phosphor-icons/web/-/web-2.1.2.tgz" "$WORK"
for w in regular bold fill thin light duotone; do
  cat "$WORK/package/src/$w/style.css"
done | sed 's|url("./|url("./phosphor/|g' > "$VENDOR/phosphor.css"
cp "$WORK"/package/src/*/Phosphor*.woff2 "$VENDOR/phosphor/"
cp "$WORK"/package/src/*/Phosphor*.woff "$WORK/package/LICENSE" "$VENDOR/phosphor/"
rm -rf "$WORK/package"

echo "Downloading QRCode..."
"$FETCH" "https://cdnjs.cloudflare.com/ajax/libs/qrcodejs/1.0.0/qrcode.min.js" "$VENDOR/qrcode.min.js"

echo "Downloading Dagre..."
"$FETCH" --tar-xz "https://registry.npmjs.org/@dagrejs/dagre/-/dagre-3.1.5.tgz" "$WORK"
cp "$WORK/package/dist/dagre.min.js" "$VENDOR/"
cp "$WORK/package/LICENSE" "$VENDOR/dagre-LICENSE"
rm -rf "$WORK/package"

echo "Downloading Monaco Editor..."
"$FETCH" --tar-xz "https://registry.npmjs.org/monaco-editor/-/monaco-editor-0.58.0.tgz" "$WORK"
mv "$WORK/package/min/vs" "$VENDOR/monaco/vs"
cp "$WORK/package/LICENSE" "$WORK/package/ThirdPartyNotices.txt" "$VENDOR/monaco/"
rm -rf "$WORK/package"

echo "Downloading the API viewer..."
"$FETCH" --tar-xz "https://registry.npmjs.org/@scalar/api-reference/-/api-reference-1.89.0.tgz" "$WORK"
mkdir -p "$VENDOR/scalar"
cp "$WORK/package/dist/browser/standalone.js" "$WORK/package/LICENSE" "$WORK/package/THIRD_PARTY_NOTICES" "$VENDOR/scalar/"
rm -rf "$WORK/package"

echo "Downloading Monaco themes..."
"$FETCH" --tar-xz "https://registry.npmjs.org/monaco-themes/-/monaco-themes-0.4.8.tgz" "$WORK"
cp "$WORK/package/themes/GitHub Light.json" "$WORK/package/themes/GitHub Dark.json" "$WORK/package/LICENSE" "$VENDOR/monaco-themes/"
rm -rf "$WORK/package"

echo "Downloading Inter font..."
"$FETCH" --tar-xz "https://registry.npmjs.org/@fontsource/inter/-/inter-6.0.0.tgz" "$WORK"
cp "$WORK/package/index.css" "$VENDOR/fonts/inter.css"
sed -i \
  -e "s|url('./files/|url('./inter/|g" \
  -e 's|url("./files/|url("./inter/|g' \
  -e "s|url(./files/|url(./inter/|g" \
  "$VENDOR/fonts/inter.css"
cp "$WORK"/package/files/* "$WORK/package/LICENSE" "$VENDOR/fonts/inter/"
rm -rf "$WORK/package"

echo "Downloading JetBrains Mono font..."
"$FETCH" --tar-xz "https://registry.npmjs.org/@fontsource/jetbrains-mono/-/jetbrains-mono-6.0.0.tgz" "$WORK"
cp "$WORK/package/index.css" "$VENDOR/fonts/jetbrains-mono.css"
sed -i \
  -e "s|url('./files/|url('./jetbrains-mono/|g" \
  -e 's|url("./files/|url("./jetbrains-mono/|g' \
  -e "s|url(./files/|url(./jetbrains-mono/|g" \
  "$VENDOR/fonts/jetbrains-mono.css"
cp "$WORK"/package/files/* "$WORK/package/LICENSE" "$VENDOR/fonts/jetbrains-mono/"
rm -rf "$WORK/package"

echo "Downloading country flag font..."
"$FETCH" --tar-xz "https://registry.npmjs.org/country-flag-emoji-polyfill/-/country-flag-emoji-polyfill-0.1.10.tgz" "$WORK"
cp "$WORK/package/dist/TwemojiCountryFlags.woff2" "$VENDOR/fonts/"
cp "$WORK/package/LICENSE.md" "$VENDOR/fonts/TwemojiCountryFlags-LICENSE.md"
rm -rf "$WORK/package"

if [ -n "$NEW_CSS" ]; then
  chmod 644 "$NEW_CSS"
fi
chmod 755 "$VENDOR"

if [ -f "$CSS" ]; then
  cp -p "$CSS" "$OLD_CSS"
fi
if [ -e "$LIVE" ] || [ -L "$LIVE" ]; then
  mv -T "$LIVE" "$OLD"
fi
mv -T "$VENDOR" "$LIVE"
VENDOR=
if [ -n "$NEW_CSS" ]; then
  mv -fT "$NEW_CSS" "$CSS"
  NEW_CSS=
fi
if [ -n "$NEW" ]; then
  mv -fT "$NEW" "$PROGRAM"
  NEW=
fi
if [ -e "$OLD" ]; then
  VENDOR="$OLD.done"
  mv -T "$OLD" "$VENDOR"
fi
if [ -d "$REPO_ROOT/venv/bin" ] && [ ! -e "$REPO_ROOT/venv/bin/flask" ]; then
  ln -sfn ../../traefik-manager "$REPO_ROOT/venv/bin/flask"
fi

echo "Done."
