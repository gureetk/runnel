#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Signs the TV app's release build, and checks what comes out. The release
# workflow runs it (docs/19-tv-app.md, "Releases").
#
#   android/sign-release.sh UNSIGNED.apk SIGNED.apk v0.5.0
#
# The key is a PKCS 12 file with one key in it. It comes from the environment,
# so that it is on no command line: ANDROID_RELEASE_KEYSTORE_BASE64, and
# ANDROID_RELEASE_KEYSTORE_PASSWORD. ANDROID_HOME names the Android SDK, whose
# newest build tools are used. Nothing is left at SIGNED.apk after a failure.
set -euo pipefail

fail() {
  echo "sign-release.sh: $*" >&2
  exit 1
}

[ $# = 3 ] || fail "usage: sign-release.sh UNSIGNED.apk SIGNED.apk VERSION"
unsigned=$1 signed=$2 version=${3#v}
[ -n "${ANDROID_RELEASE_KEYSTORE_BASE64:-}" ] || fail "ANDROID_RELEASE_KEYSTORE_BASE64 is empty"
[ -n "${ANDROID_RELEASE_KEYSTORE_PASSWORD:-}" ] || fail "ANDROID_RELEASE_KEYSTORE_PASSWORD is empty"
[ -f "$unsigned" ] || fail "$unsigned is not there"

tools=$(find "${ANDROID_HOME:?}/build-tools" -mindepth 1 -maxdepth 1 | grep -E '/[0-9.]+$' | sort -V | tail -n 1) || fail "ANDROID_HOME has no build tools"
echo "Build tools: ${tools##*/}"

umask 077
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
printf '%s' "$ANDROID_RELEASE_KEYSTORE_BASE64" | base64 --decode > "$work/key.p12" 2>/dev/null ||
  fail "ANDROID_RELEASE_KEYSTORE_BASE64 is not base64"

"$tools/apksigner" sign --ks "$work/key.p12" --ks-type PKCS12 --ks-pass env:ANDROID_RELEASE_KEYSTORE_PASSWORD \
  --out "$work/signed.apk" "$unsigned" < /dev/null || fail "the key does not open with this password, or cannot sign"

certificate=$("$tools/apksigner" verify --verbose --print-certs "$work/signed.apk") || fail "the signature does not verify"
echo "$certificate"
# Android 8 reads no newer scheme than this one.
grep -q '^Verified using v2 scheme .*: true$' <<< "$certificate" || fail "there is no v2 signature"
case "$certificate" in
  *"CN=Android Debug"*) fail "this is a debug key, which a release must not have" ;;
esac
"$tools/zipalign" -c -P 16 4 "$work/signed.apk" || fail "the signed APK is not aligned"
about=$("$tools/aapt2" dump badging "$work/signed.apk") || fail "the signed APK cannot be read"
head -n 1 <<< "$about"
grep -q "^package: name='ca.gureet.runnel' .*versionName='$version'" <<< "$about" || fail "this is not version $version of the app"
if grep -q '^application-debuggable' <<< "$about"; then fail "this is a debug build"; fi

install -m 644 "$work/signed.apk" "$signed"
