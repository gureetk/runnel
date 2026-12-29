# Android TV

The Gradle build in `android/` stands on its own. `:core` has no screens. Its Kotlin common source runs on Android and the JVM so that future clients can share it (D43). `:tv` owns Android resources and the launcher activity. The app requires API 26 and carries the two ARM builds of libmpv (D100). The sign-in code has no screen yet. There is no player.

## Build and test

Use JDK 21, set `ANDROID_HOME` to an SDK with platform 37.2 and build tools 36.0.0, then run from `android/`:

```
./gradlew :core:jvmTest :tv:lintDebug :tv:testDebugUnitTest :tv:checkDebugApk :tv:compileReleaseKotlin
```

`checkDebugApk` assembles the debug APK, then checks for the engine and JNI bridge under both `arm64-v8a` and `armeabi-v7a`. The build verifies the SHA-256 of the [release AAR](https://github.com/gureetk/plasma-libmpv/releases/tag/v0.42.0-plasma.1) before packaging. When updating it, check the new release digest and change the pin and digest together.

The TV tests use Robolectric on the JVM. They drive focus with key presses and compare the gallery against 1920 × 1080 images at xhdpi. Review both images when changing the UI. These checks cannot establish how the remote, keyboard or native libraries behave on a TV.

The debug APK is `tv/build/outputs/apk/debug/tv-debug.apk`. Android's build tools sign it with the local debug key. CI restores the debug keystore from `ANDROID_DEBUG_KEYSTORE_BASE64` when available and otherwise uses the generated key. Keep keys out of Git. Download and unzip the Android workflow's APK artifact and run `adb install -r tv-debug.apk` with the TV connected. Updating in place requires the same signing key. Uninstalling first removes the app's data. No release key is configured.

To include the sign-in test against this checkout, start at the repository root with the Go toolchain and a C compiler:

```
go build -tags sqlite_fts5 ./cmd/runnel
cd android
RUNNEL_TEST_BINARY="$PWD/../runnel" ./gradlew :core:jvmTest
```

The Android workflow supplies the binary. Without it the JVM suite skips that test. It starts a separate server on loopback with fresh data, makes the first person through setup and uses another device to approve the TV. Polling the spent code exercises the server's expiry response without waiting ten minutes.

## Connecting

The TV accepts a host (port 8610 by default), a host and port, or an HTTP or HTTPS base URL. Use plain HTTP only on a trusted network (D32). The Android discovery flow listens for the proposed `_runnel._tcp` service and checks its advertised id against the server's. A failed lookup or probe skips just that candidate. A matching server that needs an update is listed by name with its revision, but cannot receive credentials. If the app needs updating, discovery reports the required app version and the client stops sending requests. The server has no responder yet. Discovery on a TV is untested. The app declares local network access. Asking for it belongs with the screens.

The core probes `/api/v1/server` without credentials. It checks the product, instance id and API version before sign-in. Revision 38 is the list through `home_pick` in `internal/api/server.go`. A lower revision needs a server update. The probe also reads the minimum TV app version after checking the server identity, since the server exempts this call from its version check. A missing feature or `404 no_route` identifies an unavailable call. A `400 client_too_old` stops the client, including probes, and carries the minimum app version.

Calls suspend and can be cancelled. Each names the same build as the sign-in device. The client ignores extra fields, gives unfamiliar kinds and scopes the value `other` and reads unknown errors by status. Only a full token for an admin permits administration. A password refusal differs from a revoked token. A limit carries the server's wait in seconds. A pairing gives the screen the code, lifetime and polling interval in milliseconds. Its secret goes back to the same server in the poll body. A waiting poll gives no sign-in yet. Start a new pairing after either `410 expired` or `404 not_found` on a poll. A password change that signs out other devices can withdraw an approval before the TV collects it. A `404 no_route` still means the server lacks the call.

## Stored sign-ins

`TvAccounts.open` reads the TV's device name and opens the private file off the main thread. The installation gets one random UUID. The name sent with it ends at a whole character within the API's 100 UTF-8 bytes. If the system supplies no name the app sends Android TV.

`SignIns.read` gives the picker the last address, instance id and people, with no tokens. Connect to the saved address before selecting a person. Another instance id replaces the whole set of people, even at the same address. The installation id stays. Password sign-in and a successful poll both replace just that person's record. Selecting a person calls `/auth/me` to check their sign-in and refresh their name, admin flag and scope. Library and sign-out requests take a person id explicitly. The file also remembers which person last signed in or was selected, for focus on the next launch. Logout revokes that token. Disconnecting drops the address and everyone left in the file, keeping the installation id. A 401 on a signed-in call removes the rejected token and reports that the person needs to sign in again. A late rejection cannot remove a replacement token.

The file holds the address, instance id, device id and all sign-ins together. Each replacement uses AES-GCM with a fresh IV and an Android Keystore key. Only encrypted bytes and the IV reach disk, under `noBackupFilesDir` to exclude backup and device transfer. Device tokens travel only in the Authorization header. The JVM tests use a temporary key. Android Keystore itself, backup and device transfer are untested on a TV.

When the file is missing, too short to contain its IV and tag, fails authentication with the current key or contains unreadable UTF-8 or JSON, the TV replaces it with a new device id and no sign-ins. This also covers a lost or replaced key. Other read or Keystore failures leave the file in place for a retry. Opening reports a storage failure without the original message or cause, which could contain a token. A confirmed reset removes both the file and any pending replacement and deletes the Keystore entry without opening the key. Reopening creates a new key and installation id. Resetting locally cannot revoke tokens on the server.

## Gallery (debug only)

The launcher opens a sample of the sign-in controls. Use the arrows to move, OK to activate a control and Back to dismiss the dialog. Switch between Paper and Lagoon to check the same controls with each palette. The version line reads the loaded engine's own version. On a TV check that it succeeds, that focus stays visible and that text entry works with the system keyboard. Release builds have no gallery.

## Drawing and comparing the gallery

At xhdpi one dp is two pixels. Content starts 48 dp from either side and 27 dp from the top and bottom. Focused buttons and list items use the focus fill and contrasting text and icons without moving. The field gets a 4 dp border, and OK starts editing. The dialog starts on Cancel.

The three Figtree files are static instances at weights 400, 500 and 600 of [Google Fonts' variable TTF](https://github.com/google/fonts/tree/main/ofl/figtree). Its OFL travels with the APK. Times and codes use the font's tabular figures.

For an intentional change run `RECORD_GALLERY=1 ./gradlew :tv:testDebugUnitTest --rerun` and review the changes in `tv/src/testDebug/screenshots/`. A normal run compares the pixels and leaves its own images in `tv/build/screenshots/`. The tests render the composable with sample data and skip the native probe.
