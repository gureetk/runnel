#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Installs Runnel as a systemd service, updates it, or removes it: run
# "bash install.sh --help". What it checks, what it writes and what it never
# touches are in docs/02-architecture.md, section 11.1.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: bash install.sh [--tag TAG | --source [REF]] [--fresh] [--ffprobe PATH] [--yes]
       bash install.sh --remove [--yes]

  (no flags)       install the newest release, or update to it
  --tag TAG        install that release, such as v0.4.0, or update to it
  --source [REF]   build REF from the repository instead (main by default)
  --fresh          move the data directory aside first, then install
  --remove         stop Runnel and remove what this script installed;
                   the data directory is kept
  --ffprobe PATH   the ffprobe to use, with the ffmpeg beside it
  --yes            answer yes to the questions of --fresh and --remove

Run it as root, or as someone who may use sudo.
EOF
}

repo=gureetk/runnel
# Only the script's tests set RUNNEL_INSTALL_ROOT: every path below is then
# made under that folder.
root=${RUNNEL_INSTALL_ROOT:-}
releases=${RUNNEL_RELEASES:-https://api.github.com/repos/$repo/releases}
downloads=${RUNNEL_DOWNLOADS:-https://github.com/$repo/releases/download}
bin=$root/usr/local/bin/runnel
unit=$root/etc/systemd/system/runnel.service
dropins=$root/etc/systemd/system/runnel.service.d
data=$root/var/lib/runnel
service=runnel.service

say() { printf '%s\n' "$*"; }
fail() {
  printf 'install.sh: %s\n' "$*" >&2
  exit 1
}
if [ "$(id -u)" -eq 0 ]; then
  as_root() { "$@"; }
else
  as_root() { sudo "$@"; }
fi

mode=release tag="" ref=main fresh="" ffprobe="" yes=""
while [ $# -gt 0 ]; do
  case $1 in
    --tag)
      [ $# -ge 2 ] || fail "--tag needs a tag, such as v0.4.0"
      tag=$2
      shift 2
      ;;
    --source)
      mode=source
      shift
      if [ $# -gt 0 ] && [ "${1#-}" = "$1" ]; then
        ref=$1
        shift
      fi
      ;;
    --fresh) fresh=1 && shift ;;
    --remove) mode=remove && shift ;;
    --ffprobe)
      [ $# -ge 2 ] || fail "--ffprobe needs a path"
      ffprobe=$2
      shift 2
      ;;
    --yes) yes=1 && shift ;;
    -h | --help) usage && exit 0 ;;
    *) fail "$1 is not something this script takes: see --help" ;;
  esac
done
[ "$mode" != source ] || [ -z "$tag" ] || fail "--tag and --source do not go together"

# confirm asks before a step that running the script again does not undo.
confirm() {
  [ -z "$yes" ] || return 0
  [ -t 0 ] || fail "$1 Run it again with --yes to go on without being asked."
  say "$1"
  local answer
  read -rp "Type yes to go on: " answer
  [ "$answer" = yes ] || fail "nothing was changed"
}

[ "$(uname -s)" = Linux ] || fail "Runnel runs on Linux"
[ -d "$root/run/systemd/system" ] || fail "systemd is not running here, and this script installs Runnel as a systemd service"

if [ "$mode" = remove ]; then
  confirm "This stops Runnel and removes $bin, $unit, the two drop-ins this script wrote and the user runnel. The data directory $data is kept."
  as_root systemctl disable --now "$service" >/dev/null 2>&1 || true
  as_root rm -f "$bin" "$unit" "$dropins/install-ffmpeg.conf" "$dropins/install-groups.conf"
  if [ -d "$dropins" ]; then as_root rmdir "$dropins" 2>/dev/null || true; fi
  as_root systemctl daemon-reload
  if id runnel >/dev/null 2>&1; then as_root userdel runnel; fi
  say "Runnel is removed. Its data is still in $data; to delete that too: sudo rm -rf $data"
  exit 0
fi

# newest prints the newest release's tag: drafts left out, pre-releases
# counted, in the order of Semantic Versioning's precedence, as the server's
# update check orders them (docs/02-architecture.md, section 12.1). Each
# release in the list has one tag_name and one draft, so the nth of each go
# together. A tag becomes a key that sorts as its precedence does: the three
# numbers padded, then 1 for a release or 0 for a pre-release, whose
# identifiers follow, each after \002, a number padded behind 0 and a word
# behind 1; \001 ends the key, so fewer identifiers come first.
newest() {
  local list
  list=$(curl -fsSL -H 'Accept: application/vnd.github+json' "$releases?per_page=100") || return 1
  printf '%s' "$list" |
    { grep -o '"tag_name": *"[^"]*"\|"draft": *[a-z]*' || true; } |
    LC_ALL=C awk '
      function pad(s) { return substr("00000000000000000000", length(s) + 1) s }
      function key(t,   v, i, pre, core, a, n, p, ids, k) {
        if (t !~ /^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$/) return ""
        v = substr(t, 2); sub(/\+.*/, "", v)
        i = index(v, "-"); pre = ""; core = v
        if (i) { pre = substr(v, i + 1); core = substr(v, 1, i - 1) }
        split(core, a, ".")
        k = pad(a[1]) "." pad(a[2]) "." pad(a[3]) "."
        if (pre == "") return k "1\001"
        k = k "0"
        n = split(pre, ids, ".")
        for (p = 1; p <= n; p++) k = k "\002" (ids[p] ~ /^[0-9]+$/ ? "0" pad(ids[p]) : "1" ids[p])
        return k "\001"
      }
      /^"tag_name"/ { sub(/^"tag_name": *"/, ""); sub(/"$/, ""); tags[++nt] = $0; next }
      /^"draft"/ { drafts[++nd] = ($0 ~ /false$/) }
      END {
        if (nt != nd) exit 1
        for (r = 1; r <= nt; r++) if (drafts[r] && (k = key(tags[r])) != "") print k "\t" tags[r]
      }
    ' | LC_ALL=C sort | tail -n 1 | cut -f 2
}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

if [ "$mode" = release ]; then
  [ "$(uname -m)" = x86_64 ] || fail "releases are built for x86_64 only; on $(uname -m), build from source with --source"
  for t in curl sha256sum; do command -v "$t" >/dev/null || fail "$t is needed"; done
  if [ -z "$tag" ]; then
    tag=$(newest) || fail "could not read the list of releases from $releases"
    [ -n "$tag" ] || fail "found no release of Runnel; build from source with --source"
  fi
  say "Downloading Runnel $tag."
  for f in runnel-linux-amd64 runnel.service SHA256SUMS; do
    curl -fsSL -o "$work/$f" "$downloads/$tag/$f" || fail "could not download $f of $tag: is $tag a release?"
  done
  sums='^[0-9a-f]{64} [ *](runnel-linux-amd64|runnel\.service)$'
  (
    cd "$work"
    [ "$(grep -cE "$sums" SHA256SUMS)" = 2 ] && grep -E "$sums" SHA256SUMS | sha256sum --check --quiet >/dev/null 2>&1
  ) || fail "the files of $tag do not match its SHA256SUMS: nothing was changed"
  mv "$work/runnel-linux-amd64" "$work/runnel"
  chmod 755 "$work/runnel"
else
  for t in git go; do command -v "$t" >/dev/null || fail "$t is needed to build from source"; done
  command -v cc >/dev/null || fail "a C compiler, cc, is needed to build from source"
  src=${XDG_CACHE_HOME:-$HOME/.cache}/runnel-src
  if [ -d "$src/.git" ]; then
    git -C "$src" fetch -q --tags origin || fail "could not fetch from GitHub into $src"
  else
    mkdir -p "$(dirname "$src")"
    git clone -q "https://github.com/$repo.git" "$src" || fail "could not clone from GitHub into $src"
  fi
  git -C "$src" -c advice.detachedHead=false checkout -q "origin/$ref" 2>/dev/null ||
    git -C "$src" -c advice.detachedHead=false checkout -q "$ref" 2>/dev/null ||
    fail "found no branch, tag or commit $ref"
  need=$(sed -n 's/^go //p' "$src/go.mod")
  have=$(go env GOVERSION)
  have=${have#go}
  [ "$(printf '%s\n%s\n' "$need" "$have" | sort -V | head -n 1)" = "$need" ] ||
    fail "Go $need or newer is needed to build $ref; this is Go $have"
  tag=$(git -C "$src" describe --tags --always)
  if [ ! -f "$src/web/package.json" ]; then
    say "$ref has no web interface to build."
  elif command -v node >/dev/null && command -v npm >/dev/null; then
    need=$(tr -d ' \n' <"$src/web/.node-version")
    have=$(node --version)
    have=${have#v}
    [ "$(printf '%s\n%s\n' "$need" "$have" | sort -V | head -n 1)" = "$need" ] ||
      fail "Node $need or newer is needed to build the web interface; this is Node $have"
    say "Building the web interface."
    (cd "$src/web" && npm ci --ignore-scripts --no-audit --no-fund && npm run build) >"$work/web.log" 2>&1 || {
      tail -n 30 "$work/web.log" >&2
      fail "the web interface did not build, and the lines above say why"
    }
  else
    rm -rf "$src/internal/web/dist"
    say "Warning: Node and npm are not here, so this build has no web interface; its address says how to add it. Install Node $(tr -d ' \n' <"$src/web/.node-version") or newer to have it."
  fi
  say "Building Runnel $tag."
  (cd "$src" && CGO_ENABLED=1 go build -tags sqlite_fts5 -trimpath -ldflags "-s -w -X main.version=$tag" -o "$work/runnel" ./cmd/runnel) >"$work/go.log" 2>&1 || {
    tail -n 30 "$work/go.log" >&2
    fail "Runnel did not build, and the lines above say why"
  }
  cp "$src/deploy/runnel.service" "$work/runnel.service"
fi

new=$("$work/runnel" version 2>/dev/null | head -n 1) || fail "the new binary does not run on this machine: nothing was changed"
[ "$new" = "$tag" ] || fail "the new binary says it is ${new:-nothing}, not $tag: nothing was changed"
old=""
if [ -x "$bin" ]; then old=$("$bin" version 2>/dev/null | head -n 1 || true); fi

# Where the server listens: RUNNEL_LISTEN from a drop-in, else :8610, which
# is reached on 127.0.0.1 from this machine.
listen=$({ cat "$unit" "$dropins"/*.conf 2>/dev/null || true; } | sed -n 's/^Environment=.*RUNNEL_LISTEN=\([^" ]*\).*/\1/p' | tail -n 1)
listen=${listen:-:8610}
host=${listen%:*}
port=${listen##*:}
case $host in "" | 0.0.0.0 | "[::]") host=127.0.0.1 ;; esac
active=""
if as_root systemctl is-active --quiet "$service" 2>/dev/null; then active=1; fi
if [ -z "$active" ] && (exec 3<>"/dev/tcp/${host//[\[\]]/}/$port") 2>/dev/null; then
  fail "another program listens on port $port: nothing was changed"
fi

# The ffprobe: the one given, else the one this script set before, else the
# one on PATH. The ffmpeg: the one beside it, else the one on PATH.
if [ -z "$ffprobe" ] && [ -f "$dropins/install-ffmpeg.conf" ]; then
  ffprobe=$(sed -n 's/^Environment="\{0,1\}RUNNEL_FFPROBE=\([^"]*\)"\{0,1\}$/\1/p' "$dropins/install-ffmpeg.conf")
  ffprobe=${ffprobe//"%%"/%}
  [ -x "$ffprobe" ] || ffprobe=""
fi
[ -n "$ffprobe" ] || ffprobe=$(command -v ffprobe || true)
[ -z "$ffprobe" ] || [ -x "$ffprobe" ] || fail "$ffprobe is not a program that can be run: nothing was changed"
case $ffprobe in *[\"\\]*) fail "the path $ffprobe has a quote or a backslash, which this script does not put in a unit: nothing was changed" ;; esac
ffmpeg=""
if [ -n "$ffprobe" ] && [ -x "$(dirname "$ffprobe")/ffmpeg" ]; then
  ffmpeg=$(dirname "$ffprobe")/ffmpeg
else
  ffmpeg=$(command -v ffmpeg || true)
fi

# Everything is checked. From here on, the script writes.
first=""
if ! as_root test -d "$data"; then first=1; fi
if [ -n "$fresh" ] && [ -z "$first" ]; then
  aside=$data.old-$(date +%Y%m%d-%H%M%S)
  confirm "This moves the data directory $data aside to $aside: Runnel starts again with no people, libraries or played marks."
  if [ -n "$active" ]; then
    as_root systemctl stop "$service"
    active=""
  fi
  as_root mv "$data" "$aside"
  say "Moved the data directory aside to $aside."
  first=1
fi

say "Installing Runnel $new."
if ! id runnel >/dev/null 2>&1; then
  as_root useradd --system --home-dir /var/lib/runnel --shell /usr/sbin/nologin runnel
fi
as_root mkdir -p "$(dirname "$bin")" "$dropins"
as_root install -m 755 "$work/runnel" "$bin.new"
as_root mv -f "$bin.new" "$bin"
as_root install -m 644 "$work/runnel.service" "$unit"
if [ -n "$ffprobe" ]; then
  {
    printf '# Written by install.sh, which replaces it: the ffprobe and ffmpeg it found.\n[Service]\n'
    # In a unit, % starts a specifier, and %% is a % (systemd.unit(5)).
    printf 'Environment="RUNNEL_FFPROBE=%s"\n' "${ffprobe//"%"/%%}"
    if [ -n "$ffmpeg" ]; then printf 'Environment="RUNNEL_FFMPEG=%s"\n' "${ffmpeg//"%"/%%}"; fi
  } | as_root tee "$dropins/install-ffmpeg.conf" >/dev/null
  [ -n "$ffmpeg" ] || say "Warning: found no ffmpeg, so nothing can be re-encoded. Install ffmpeg, or run this again with --ffprobe PATH."
else
  as_root rm -f "$dropins/install-ffmpeg.conf"
  say "Warning: found no ffprobe, so no file can be probed. Install ffmpeg, or run this again with --ffprobe PATH."
fi
if getent group render >/dev/null && getent group video >/dev/null; then
  as_root rm -f "$dropins/install-groups.conf"
else
  printf '# Written by install.sh, which replaces it: the unit asks for the render and\n# video groups, for the GPU, and one of them is missing here.\n[Service]\nSupplementaryGroups=\n' |
    as_root tee "$dropins/install-groups.conf" >/dev/null
fi
as_root systemctl daemon-reload
if [ -z "$old" ]; then
  as_root systemctl enable --now "$service" >/dev/null 2>&1 || true
elif [ -n "$active" ]; then
  as_root systemctl restart "$service" || true
else
  as_root systemctl start "$service" || true
fi

running=""
for _ in $(seq 150); do
  running=$(curl -fsS --noproxy '*' "http://$host:$port/api/v1/server" 2>/dev/null | sed -n 's/.*"version": *"\([^"]*\)".*/\1/p') || true
  [ "$running" != "$new" ] || break
  sleep 0.2
done
if [ "$running" != "$new" ]; then
  as_root systemctl status "$service" --no-pager -n 20 || true
  fail "Runnel $new did not start, and the lines above say why. The old binary is not put back, since the new one may have changed the database; a copy of it from before is in $data/backup when a migration rebuilt tables."
fi

if [ -n "$old" ] && [ "$old" != "$new" ]; then
  say "Runnel is updated from $old to $new, and running."
else
  say "Runnel $new is running."
fi
say "Its log: sudo journalctl -u runnel"
if [ -n "$first" ]; then
  code=$(as_root runuser -u runnel -- env RUNNEL_DATA="$data" RUNNEL_LISTEN="$listen" "$bin" setup-code 2>/dev/null || true)
  say ""
  say "To set it up, open http://$(hostname 2>/dev/null || echo localhost):$port/ in a browser."
  if [ -n "$code" ]; then
    say "It asks for this setup code: $code"
  else
    say "It asks for the setup code, which this prints: sudo -u runnel runnel setup-code"
  fi
  say "The user runnel must be able to read the media. To check a folder: sudo -u runnel ls /path/to/media"
fi
