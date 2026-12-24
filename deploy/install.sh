#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Installs Runnel as a systemd service, updates it, or removes it: run
# "bash install.sh --help". What it checks, what it writes and what it never
# touches are in docs/02-architecture.md, section 11.1.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: bash install.sh [--tag TAG | --pre | --source [REF]] [--fresh] [--ffprobe PATH] [--yes]
       bash install.sh --remove [--yes]

  (no flags)       install the newest full release, or update to it; a
                   pre-release only while no full release is published
  --pre            take the newest release, a pre-release when it is newer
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
# made under that folder. RUNNEL_RELEASES, RUNNEL_DOWNLOADS and RUNNEL_SOURCE
# name other addresses for the list of releases, their files and the
# repository, for the tests and for a mirror.
root=${RUNNEL_INSTALL_ROOT:-}
releases=${RUNNEL_RELEASES:-https://api.github.com/repos/$repo/releases}
downloads=${RUNNEL_DOWNLOADS:-https://github.com/$repo/releases/download}
repository=${RUNNEL_SOURCE:-https://github.com/$repo.git}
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

mode=release tag="" pre="" ref=main fresh="" ffprobe="" yes=""
while [ $# -gt 0 ]; do
  case $1 in
    --tag)
      [ $# -ge 2 ] || fail "--tag needs a tag, such as v0.4.0"
      tag=$2
      shift 2
      ;;
    --pre) pre=1 && shift ;;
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
[ -z "$pre" ] || [ -z "$tag" ] || fail "--pre and --tag do not go together"
[ "$mode" != source ] || [ -z "$pre" ] || fail "--pre and --source do not go together"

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
  if id runnel >/dev/null 2>&1; then
    as_root userdel runnel || say "Warning: the user runnel could not be removed, as when a program of its still runs; sudo userdel runnel removes it."
  fi
  say "Runnel is removed. Its data is still in $data; to delete that too: sudo rm -rf $data"
  exit 0
fi

# Semantic Versioning's precedence, as the server's update check orders
# releases (docs/02-architecture.md, section 12.1), as awk functions.
# key(tag) is "" for a tag that is not a release's: it is vMAJOR.MINOR.PATCH,
# with a pre-release after - and build metadata after +. Otherwise it is a
# key that sorts as precedence does: the three numbers padded, then 1 for a
# release or 0 for a pre-release, whose identifiers follow, each after \002,
# a number padded behind 0 and a word behind 1; \001 ends the key, so fewer
# identifiers come first. A tag with a - before any + is a pre-release's:
# build metadata may hold a hyphen, and does not make one.
semver='
  function pad(s) { return substr("00000000000000000000", length(s) + 1) s }
  function key(t,   v, i, pre, core, a, n, p, ids, k) {
    if (t !~ /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$/) return ""
    v = substr(t, 2); sub(/\+.*/, "", v)
    i = index(v, "-"); pre = ""; core = v
    if (i) { pre = substr(v, i + 1); core = substr(v, 1, i - 1) }
    split(core, a, ".")
    k = pad(a[1]) "." pad(a[2]) "." pad(a[3]) "."
    if (pre == "") return k "1\001"
    k = k "0"
    n = split(pre, ids, ".")
    for (p = 1; p <= n; p++) {
      if (ids[p] !~ /^[0-9]+$/) { k = k "\002" "1" ids[p]; continue }
      # A number has no leading zero, and may be longer than any integer:
      # its length first, so that the longer one is the larger.
      if (ids[p] ~ /^0./) return ""
      k = k "\002" "0" sprintf("%09d", length(ids[p])) ids[p]
    }
    return k "\001"
  }
  function ispre(t) { sub(/\+.*/, "", t); return t ~ /-/ }
'

# newest prints the tag of the newest release: drafts left out, in the order
# of Semantic Versioning's precedence. The newest full release is the one
# taken, and the newest pre-release only while no full release is published,
# or when $1 is not empty (--pre). A pre-release is a tag with a - part, or
# a release GitHub marks as one, as the update check counts it. Each release
# in the list has one tag_name, one draft and one prerelease, so the nth of
# each go together; a list that names no prerelease at all is read by its
# tags alone.
# The list comes 100 releases at a time, the latest made first. More pages
# are read only while no full release has been seen, up to 10. It returns 2
# where GitHub refuses the request for now.
newest() {
  local sorted="" pick="" page=1 code
  : >"$work/releases"
  while :; do
    code=$(curl -sSL -H 'Accept: application/vnd.github+json' -o "$work/page" -w '%{http_code}' "$releases?per_page=100&page=$page") || return 1
    case $code in
      200) ;;
      403 | 429) return 2 ;;
      *) return 1 ;;
    esac
    { grep -o '"tag_name": *"[^"]*"\|"draft": *[a-z]*\|"prerelease": *[a-z]*' "$work/page" || true; } >"$work/fields"
    cat "$work/fields" >>"$work/releases"
    sorted=$(ordered <"$work/releases") || return 1
    [ "$(grep -c '^"tag_name"' "$work/fields")" -ge 100 ] && [ "$page" -lt 10 ] || break
    # --pre takes the newest of all, which the first page holds; without it, a
    # full release that has been seen is enough.
    [ -z "$1" ] || break
    ! grep -q $'\t0$' <<<"$sorted" || break
    page=$((page + 1))
  done
  if [ -z "$1" ]; then
    pick=$(printf '%s\n' "$sorted" | awk -F '\t' '$3 == "0" { t = $2 } END { print t }')
  fi
  [ -n "$pick" ] || pick=$(printf '%s\n' "$sorted" | tail -n 1 | cut -f 2)
  printf '%s\n' "$pick"
}

# ordered reads the fields of the releases listed and prints, for each that
# counts, its key, its tag and whether it is a pre-release, lowest first.
ordered() {
  LC_ALL=C awk "$semver"'
      /^"tag_name"/ { sub(/^"tag_name": *"/, ""); sub(/"$/, ""); tags[++nt] = $0; next }
      /^"draft"/ { drafts[++nd] = ($0 ~ /false$/); next }
      /^"prerelease"/ { marked[++np] = ($0 ~ /true$/) }
      END {
        if (nt != nd || (np != 0 && np != nt)) exit 1
        for (r = 1; r <= nt; r++) if (drafts[r] && (k = key(tags[r])) != "") print k "\t" tags[r] "\t" ((marked[r] || ispre(tags[r])) ? 1 : 0)
      }
    ' | LC_ALL=C sort
}

# before says whether version $1 comes before version $2 in that order. A
# version that is not a release's tag, such as "dev", comes before none.
before() {
  local a b
  a=$(LC_ALL=C awk "$semver"'BEGIN { printf "%s", key(ARGV[1]) }' "$1")
  b=$(LC_ALL=C awk "$semver"'BEGIN { printf "%s", key(ARGV[1]) }' "$2")
  [ -n "$a" ] && [ -n "$b" ] && [ "$a" != "$b" ] &&
    [ "$(printf '%s\n%s\n' "$a" "$b" | LC_ALL=C sort | head -n 1)" = "$a" ]
}

# Both ways need curl, to ask the new server whether it started, and a release
# to download: it is checked before anything is built or written.
command -v curl >/dev/null || fail "curl is needed: this script uses it to ask the new server whether it started, and to download a release"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

old=""
if [ -x "$bin" ]; then old=$("$bin" version 2>/dev/null | head -n 1 || true); fi

if [ "$mode" = release ]; then
  [ "$(uname -m)" = x86_64 ] || fail "releases are built for x86_64 only; on $(uname -m), build from source with --source"
  command -v sha256sum >/dev/null || fail "sha256sum is needed"
  if [ -z "$tag" ]; then
    tag=$(newest "$pre") || {
      [ $? -ne 2 ] || fail "$releases refused the request for now: GitHub allows only so many an hour without a key. Try again later, or name the release with --tag, such as --tag v0.4.0, which needs no list."
      fail "could not read the list of releases from $releases"
    }
    [ -n "$tag" ] || fail "found no release of Runnel; build from source with --source"
    # An older server cannot open a database a newer one has migrated, so a
    # run that names no release does not go back to an older one. --tag does.
    if [ -n "$old" ] && before "$tag" "$old"; then
      if [ -n "$pre" ]; then
        fail "Runnel $old is installed, which is newer than $tag, the newest release. Nothing was changed. To go back to $tag, run this with --tag $tag."
      fi
      fail "Runnel $old is installed, which is newer than $tag, the newest full release. Nothing was changed. To follow pre-releases, run this with --pre; to go back to $tag, run it with --tag $tag."
    fi
  fi
  say "Downloading Runnel $tag."
  for f in runnel-linux-amd64 runnel.service SHA256SUMS; do
    curl -fsSL -o "$work/$f" "$downloads/$tag/$f" || fail "could not download $f of $tag: is $tag a release?"
  done
  # Each of the two files has one line of its own: two lines for one of them
  # would leave the other unchecked.
  sum='^[0-9a-f]{64} [ *]'
  (
    cd "$work"
    for f in 'runnel-linux-amd64' 'runnel\.service'; do [ "$(grep -cE "$sum$f\$" SHA256SUMS)" = 1 ] || exit 1; done
    grep -E "$sum(runnel-linux-amd64|runnel\.service)\$" SHA256SUMS | sha256sum --check --quiet >/dev/null 2>&1
  ) || fail "the files of $tag do not match its SHA256SUMS: nothing was changed"
  mv "$work/runnel-linux-amd64" "$work/runnel"
  chmod 755 "$work/runnel"
else
  for t in git go; do command -v "$t" >/dev/null || fail "$t is needed to build from source"; done
  command -v cc >/dev/null || fail "a C compiler, cc, is needed to build from source"
  src=${XDG_CACHE_HOME:-$HOME/.cache}/runnel-src
  if [ -d "$src/.git" ]; then
    git -C "$src" fetch -q --tags origin || fail "could not fetch from $repository into $src"
  else
    mkdir -p "$(dirname "$src")"
    git clone -q "$repository" "$src" || fail "could not clone from $repository into $src"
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
  # What an earlier build left in internal/web/dist does not go into this one.
  # The folder keeps its README.md, which the repository holds and the server's
  # embed needs: without a file there, the server does not build.
  if [ -d "$src/internal/web/dist" ]; then
    find "$src/internal/web/dist" -mindepth 1 -maxdepth 1 ! -name README.md -exec rm -rf {} +
  fi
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

# Where the server listens: RUNNEL_LISTEN from a drop-in, else :8610, which
# is reached on 127.0.0.1 from this machine.
listen=$({ cat "$unit" "$dropins"/*.conf 2>/dev/null || true; } | sed -n "s/^Environment=.*RUNNEL_LISTEN=\([^\"' ]*\).*/\1/p" | tail -n 1)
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
ffmpeg=""
if [ -n "$ffprobe" ] && [ -x "$(dirname "$ffprobe")/ffmpeg" ]; then
  ffmpeg=$(dirname "$ffprobe")/ffmpeg
else
  ffmpeg=$(command -v ffmpeg || true)
fi
# Both go into a unit between quotes, one to a line.
for path in "$ffprobe" "$ffmpeg"; do
  case $path in *[\"\\$'\n']*) fail "the path $path has a quote, a backslash or a line end, which this script does not put in a unit: nothing was changed" ;; esac
done

# Everything is checked. From here on, the script writes.
first=""
if ! as_root test -d "$data"; then first=1; fi
if [ -n "$fresh" ] && [ -z "$first" ]; then
  aside=$data.old-$(date +%Y%m%d-%H%M%S)
  # Both are seen before the service is stopped: a mount cannot be renamed,
  # and a move onto a folder that is there would put the data inside it.
  ! mountpoint -q "$data" 2>/dev/null || fail "$data is a mount of its own, which this script cannot move aside: nothing was changed"
  ! as_root test -e "$aside" || fail "$aside is there already: nothing was changed"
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
# The unit asks for the render and video groups, for the GPU. A group the
# machine lacks stops the service from starting, so the drop-in names the
# ones that are there: an empty assignment, which clears the unit's list
# (systemd.exec(5)), and then those.
groups=""
for g in render video; do
  if getent group "$g" >/dev/null; then groups=${groups:+$groups }$g; fi
done
if [ "$groups" = "render video" ]; then
  as_root rm -f "$dropins/install-groups.conf"
else
  {
    printf '# Written by install.sh, which replaces it: the unit asks for the render and\n# video groups, for the GPU, and this machine has %s.\n[Service]\nSupplementaryGroups=\n' "${groups:+only }${groups:-neither}"
    if [ -n "$groups" ]; then printf 'SupplementaryGroups=%s\n' "$groups"; fi
  } | as_root tee "$dropins/install-groups.conf" >/dev/null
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
  fail "Runnel $new did not start, and the lines above say why. The old binary is not put back, since the new one may have changed the database; a copy of the database from before is in $data/backup."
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
