#!/usr/bin/env bash
# Downloads the latest htmx, its preload extension, Alpine.js (CSP build) and hx-optimistic into
# static/js so they are self-hosted (the Content-Security-Policy only allows scripts from 'self').
#
# Needs only git and curl: no Node, no npm. Versions are resolved from each project's git tags, or
# for the preload extension, which has no release tags of its own, from jsDelivr.
#
#   ./download-js.sh                       # latest of everything
#   HTMX_VERSION=2.0.11 ./download-js.sh   # pin a version (also PRELOAD_VERSION, ALPINE_VERSION, HX_OPTIMISTIC_VERSION)
#
# htmx stays on its 2.x line by default: app.js and the layout use the htmx 2 config and event names.
# Set HTMX_MAJOR=4 (and port app.js) to move to the next major.
set -euo pipefail

HTMX_MAJOR="${HTMX_MAJOR:-2}"
ALPINE_MAJOR="${ALPINE_MAJOR:-3}"

ROOT="$(cd "$(dirname "$0")" && pwd)"
OUT_DIR="$ROOT/static/js"
# The reviewed versions and their hashes: "file version sha384" lines. A download that claims to be one of
# these versions and has another hash is refused.
CHECKSUMS="$ROOT/js-checksums.txt"
mkdir -p "$OUT_DIR"

# latest_version <github owner/repo> <major>: the newest stable vMAJOR.x.y tag, without the "v"
latest_version() {
  local version
  version=$(git ls-remote --tags --refs "https://github.com/$1.git" "v$2.*" |
    sed 's#.*refs/tags/v##' |
    grep -E '^[0-9]+\.[0-9]+\.[0-9]+$' |
    sort -V |
    tail -n 1)

  if [ -z "$version" ]; then
    echo "could not find a v$2.x release tag for $1" >&2
    exit 1
  fi
  echo "$version"
}

# latest_jsdelivr_version <package> <major>: the newest MAJOR.x.y release of a package published on
# jsDelivr, for libraries without release tags on GitHub
latest_jsdelivr_version() {
  local version
  version=$(curl -fsSL "https://data.jsdelivr.com/v1/packages/npm/$1/resolved?specifier=$2" |
    sed -n 's/.*"version": *"\([0-9][0-9.]*\)".*/\1/p' |
    head -n 1)

  if [ -z "$version" ]; then
    echo "could not find a $2.x release of $1" >&2
    exit 1
  fi
  echo "$version"
}

# download <url> <file name> <version>: fetch to a temp file first so a failed download, or one with the
# wrong hash, never replaces a script
download() {
  local tmp hash known
  tmp=$(mktemp)
  if ! curl -fsSL "$1" -o "$tmp"; then
    rm -f "$tmp"
    echo "download failed: $1" >&2
    exit 1
  fi
  hash="sha384-$(openssl dgst -sha384 -binary "$tmp" | openssl base64 -A)"
  known=$(awk -v f="$2" -v v="$3" '$1 == f && $2 == v { print $3 }' "$CHECKSUMS" 2>/dev/null || true)
  if [ -n "$known" ] && [ "$known" != "$hash" ]; then
    rm -f "$tmp"
    echo "REFUSED: $2 $3 does not have the hash in js-checksums.txt" >&2
    echo "  expected $known" >&2
    echo "  got      $hash" >&2
    exit 1
  fi
  mv "$tmp" "$OUT_DIR/$2"
  chmod 644 "$OUT_DIR/$2"
  echo "  $2  <-  $1"
  if [ -n "$known" ]; then
    echo "  $hash (as in js-checksums.txt)"
  else
    echo "  $hash"
    echo "  NOT VERIFIED: this version is not in js-checksums.txt. Compare the hash with the upstream release," >&2
    echo "  review the file, then add the line: $2 $3 $hash" >&2
  fi
}

HTMX_VERSION="${HTMX_VERSION:-$(latest_version bigskysoftware/htmx "$HTMX_MAJOR")}"
PRELOAD_VERSION="${PRELOAD_VERSION:-$(latest_jsdelivr_version htmx-ext-preload "$HTMX_MAJOR")}"
ALPINE_VERSION="${ALPINE_VERSION:-$(latest_version alpinejs/alpine "$ALPINE_MAJOR")}"
HX_OPTIMISTIC_VERSION="${HX_OPTIMISTIC_VERSION:-$(latest_version lorenseanstewart/hx-optimistic 1)}"

echo "htmx $HTMX_VERSION"
download "https://raw.githubusercontent.com/bigskysoftware/htmx/v$HTMX_VERSION/dist/htmx.min.js" htmx.min.js "$HTMX_VERSION"

# htmx's extensions live in one repository without per-extension release tags, so the preload
# extension comes from its published files on jsDelivr, pinned to the exact version.
echo "htmx-ext-preload $PRELOAD_VERSION"
download "https://cdn.jsdelivr.net/npm/htmx-ext-preload@$PRELOAD_VERSION/dist/preload.min.js" htmx-ext-preload.min.js "$PRELOAD_VERSION"

# Alpine does not commit or attach its built files on GitHub, so the CSP build comes from the CDN URL
# the Alpine docs point to, pinned to the exact version of the git tag.
echo "alpine (csp build) $ALPINE_VERSION"
download "https://cdn.jsdelivr.net/npm/@alpinejs/csp@$ALPINE_VERSION/dist/cdn.min.js" alpine-csp.min.js "$ALPINE_VERSION"

echo "hx-optimistic $HX_OPTIMISTIC_VERSION"
download "https://raw.githubusercontent.com/lorenseanstewart/hx-optimistic/v$HX_OPTIMISTIC_VERSION/hx-optimistic.min.js" hx-optimistic.min.js "$HX_OPTIMISTIC_VERSION"

echo "done: $OUT_DIR"
