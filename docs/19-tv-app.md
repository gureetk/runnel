# Android TV

The Gradle build in `android/` stands on its own. `:core` has no screens. Its Kotlin common source runs on Android and the JVM so that future clients can share it (D43). `:tv` owns Android resources and the launcher activity. The app requires API 26 and carries the two ARM builds of libmpv (D100). Sign-in, the per-person local copy and sync, the First Sync screen and an offline copy-backed placeholder Home are in place (D104, D105, D106, D107). The real Home, browse grids, detail pages, search, settings and player are not built yet.

## Build and test

Use JDK 21, set `ANDROID_HOME` to an SDK with platform 37.2 and build tools 36.0.0, then run from `android/`:

```
./gradlew :core:jvmTest :tv:lintDebug :tv:testDebugUnitTest :tv:checkDebugApk :tv:compileReleaseKotlin
```

`checkDebugApk` assembles the debug APK, then checks for the engine and JNI bridge under both `arm64-v8a` and `armeabi-v7a`. The build verifies the SHA-256 of the [release AAR](https://github.com/gureetk/plasma-libmpv/releases/tag/v0.42.0-plasma.1) before packaging. When updating it, check the new release digest and change the pin and digest together.

The TV tests use Robolectric on the JVM. They drive focus with key presses and compare the screens against 1920 × 1080 images at xhdpi. Review both palettes when changing the UI. Production keeps each local copy with `androidx.sqlite:sqlite-bundled`, while `:tv` unit tests use `androidx.sqlite:sqlite-framework` under Robolectric (D107). The navigation tests also use a loopback HTTP server, an encrypted file with a temporary key, activity recreation and a fresh view model to simulate losing process memory. These checks cannot establish how the remote, keyboard or native libraries behave on a TV.

The debug APK is `tv/build/outputs/apk/debug/tv-debug.apk`. Android's build tools sign it with the local debug key. CI restores the debug keystore from `ANDROID_DEBUG_KEYSTORE_BASE64` when available and otherwise uses the generated key. Keep keys out of Git. Download and unzip the Android workflow's APK artifact and run `adb install -r tv-debug.apk` with the TV connected. Updating in place requires the same signing key. Uninstalling first removes the app's data. No release key is configured.

To include the live-server sign-in and sync tests against this checkout, start at the repository root with the Go toolchain, a C compiler and `ffmpeg` on `PATH` (required by `SyncIntegrationTest` to generate tiny test videos):

```
go build -tags sqlite_fts5 ./cmd/runnel
cd android
RUNNEL_TEST_BINARY="$PWD/../runnel" ./gradlew :core:jvmTest
```

The Android workflow supplies the binary. Without it the JVM suite skips `RunnelIntegrationTest` and `SyncIntegrationTest`. `RunnelIntegrationTest` starts a separate server on loopback with fresh data, makes the first person through setup and uses another device to approve the TV. Polling the spent code exercises the server's expiry response without waiting ten minutes. `SyncIntegrationTest` exercises first sync in small pages, updates, deletions, a clean restart, a killed server, restoring an older backup and two people on one device.

## Connecting

A bare host uses HTTP on port 8610 unless a port is given. An HTTP or HTTPS URL keeps its proxy path and explicit port, defaulting to 80 or 443 respectively. A bare IPv6 literal is a host. Put it in brackets in a URL or to add a port. An empty host, a scheme alone or an explicit port outside 1 to 65535 fails before a request. Use plain HTTP only on a trusted network (D32). The Android discovery flow listens for the proposed `_runnel._tcp` service and checks its advertised id against the server's. Each resolution gets three seconds, a client limit to try on a TV. The TV cancels outstanding resolutions on timeout or when leaving discovery where [Android supports it](https://developer.android.com/reference/android/net/nsd/NsdManager#stopServiceResolution(android.net.nsd.NsdManager.ResolveListener)) (API 34 or T Extensions 7). On older versions it resolves one at a time and ignores late callbacks. A timed-out lookup can still occupy Android’s resolver. If Android reports it busy, the TV waits 200 ms and queues the candidate again while discovery is active. Each lookup still has a three-second timeout. HTTP probes run independently, each with the client’s 15-second request timeout. A failed lookup or probe skips just that candidate. A matching server that needs an update is listed by name with an update notice, but cannot receive credentials. If the app needs updating, discovery reports the required app version and the client stops sending requests. The server has no responder yet. Discovery on a TV is untested.

The app targets SDK 37. Under [Android 17 local network protections](https://developer.android.com/privacy-and-security/local-network-permission), both browsing with NsdManager and opening a connection to a local address require the runtime permission `ACCESS_LOCAL_NETWORK`. Typing the address does not bypass it. The system picker can grant access to an individual service, but the TV has its own list. It asks for access on Android 17 and later and checks again on return from system settings. After a refusal it explains how to grant access, skips discovery and still accepts an address outside the local network. Android’s network security configuration allows cleartext HTTP.

The core probes `/api/v1/server` without credentials. It checks the product, instance id and API version before sign-in. Revision 38 is the list through `home_pick` in `internal/api/server.go`. A lower revision needs a server update. The probe also reads the minimum TV app version after checking the server identity, since the server exempts this call from its version check. A missing feature or `404 no_route` identifies an unavailable call. A `400 client_too_old` stops the client, including probes, and carries the minimum app version.

Calls suspend and can be cancelled. Each names the same build as the sign-in device. A successful response with unreadable headers or body reports an invalid response. An HTTP error with unreadable details still carries its status. Neither exposes the raw response or exception on screen. The client ignores extra fields, gives unfamiliar kinds and scopes the value `other` and reads unknown errors by status. Only a full token for an admin permits administration. A password refusal differs from a revoked token. A limit carries the server's wait in seconds. A pairing gives the screen the code, lifetime and polling interval in milliseconds. Its secret goes back to the same server in the poll body. A waiting poll gives no sign-in yet. Start a new pairing after either `410 expired` or `404 not_found` on a poll. A password change that signs out other devices can withdraw an approval before the TV collects it. A `404 no_route` still means the server lacks the call.

## Stored sign-ins

`TvAccounts.open` reads the TV's device name and opens the private file off the main thread. The installation gets one random UUID. The name sent with it ends at a whole character within the API's 100 UTF-8 bytes. If the system supplies no name the app sends Android TV.

`SignIns.read` gives the picker the last address, instance id and people, with no tokens. Connect to the saved address before selecting a person. Another instance id replaces the whole set of people, even at the same address. The installation id stays. Password sign-in and accepting an approval both replace just that person’s record. Selecting a person calls `/auth/me` to check their sign-in and refresh their name, admin flag and scope. Library and sign-out requests take a person id explicitly. The file also remembers which person last signed in or was selected, for focus on the next launch. Logout attempts to revoke that token. A 401 during logout counts as already signed out. Even if the response headers or body cannot be decoded, a 401 still confirms revocation and a 5xx still leads to local removal with a warning. Disconnecting drops the address and everyone left in the file, keeping the installation id. A 401 on a signed-in call removes the rejected token and reports that the person needs to sign in again. A late rejection cannot remove a replacement token.

The file holds the address, instance id, device id and all sign-ins together. Each replacement uses AES-GCM with a fresh IV and an Android Keystore key. Only encrypted bytes and the IV reach disk, under `noBackupFilesDir` to exclude backup and device transfer. Device tokens travel only in the Authorization header. The JVM tests use a temporary key. Android Keystore itself, backup and device transfer are untested on a TV.

When the file is missing, too short to contain its IV and tag, fails authentication with the current key or contains unreadable UTF-8 or JSON, the TV replaces it with a new device id and no sign-ins. This also covers a lost or replaced key. Other read or Keystore failures leave the file in place for a retry. Opening reports a storage failure without the original message or cause, which could contain a token. A confirmed reset removes both the file and any pending replacement and deletes the Keystore entry without opening the key. Reopening creates a new key and installation id. Resetting locally cannot revoke tokens on the server.

## Signing in with the remote

On first launch the TV looks for servers and accepts a typed address even if none announces itself. The first usable result gets focus. After five seconds without one, focus goes to Type an address. A late result leaves focus there. After fifteen seconds with no results the TV says so. OK opens the system keyboard on an address, name or password field. The TV checks the address before offering sign-in. A failed check offers another try or another server. A new server needs setup in the web interface first.

The TV starts a pairing. If the server limits starts or the request fails, **Try again** requests a code. **Sign in with a password instead** opens the form without requesting another code. A required app update stops both methods.

Enter the six characters on the server’s `/pair` page or scan the QR code. It carries the address and the code only. The TV uses the lifetime and interval from the server. It stops polling when the screen closes or the activity pauses. Time away still counts. After expiry, OK requests a fresh code. The TV accepts approval only if the poll returns before the deadline while the pairing screen is active. Once accepted, the TV finishes saving the sign-in even if the deadline passes or the activity is recreated. It then briefly shows the person’s name. Expiry or cancellation before acceptance saves nothing. The first button while waiting opens password sign-in instead. A refused login returns focus to the password field. A rate limit asks the person to wait. Connection failure, an invalid response and a server error each have a separate message and a retry action.

The app keeps the current screen, Back destination, confirmation and pending storage operations in memory across activity recreation. A waiting code keeps its original deadline. The password field clears on recreation. A submitted login continues once in memory through the account write and navigation to Home. While it runs, the TV ignores repeat submissions, Back and switching to a code. Neither passwords nor pairing secrets go into saved activity state. After process death the TV reopens the encrypted file and checks the saved server again, as on launch. It never replays a password, a pending confirmation or an old pairing.

With one saved person the TV checks that sign-in and opens Home. With more it asks who is watching, starting on the last person. Home shows only the names returned for that person by `GET /libraries`. OK on the avatar opens the person panel. From there add a person or switch between them, open Server or sign out. The picker also offers Add person. Hold OK on a name there to sign that person out. Confirmation starts on Cancel. Back closes a dialog or panel and restores focus.

If the server does not answer or reports an error, **Manage saved sign-ins** lets you choose one person to sign out. The same confirmation applies as in the picker and person panel. If the TV cannot reach the server or sign-out returns a 5xx error, it removes only that person locally and explains how to remove this TV from their device list on the server. It does not send a token to an address it could not verify. Other people and the server address stay saved.

Server shows the name, address, version and a QR code for the web interface. On opening it, the TV times ten consecutive unauthenticated `GET /server` calls with a monotonic clock. Response time in milliseconds is the mean of the fifth and sixth sorted durations. A failed check leaves it unavailable. This measures the round trip through the client, including reading the answer. Choosing another server asks for confirmation before signing everyone out. The TV tries to revoke each token on the verified server and clears the local records even if the server is offline.

If the TV cannot open saved sign-ins, try again or confirm erasure to start over.

## Local copy and sync

Each person gets their own SQLite database file (`user_<id>.db`) under `noBackupFilesDir/copies`, kept in common Kotlin code through `androidx.sqlite` with `sqlite-bundled` 2.7.1 (D107). Copy files store only library metadata, items, watch state, My list, series track choices and sync position—never tokens or passwords.

`LibrarySync` pulls `/api/v1/changes` through `SignIns` and applies each page inside a single `BEGIN IMMEDIATE` / `COMMIT` transaction, rolling back the whole page on failure so `seq` and `epoch` never run ahead of the rows. Syncs are serialized per person and cancellable between pages and inside requests.

- A `reset` response, or a changed `instance_id`, empties and rebuilds the copy from `since` 0 (bounded against repeated resets).
- A clean server restart changes `epoch` while continuing the same sequence and keeps the copy without resetting.
- Tombstones in `deleted` remove the item and its genres, images, watch state, list entry and series preferences.
- Libraries absent from `library_ids` are dropped with their roots and items.
- Foreign keys are not enforced, so out-of-order `state`, `list` or `prefs` rows arriving before their item survive until the item arrives.
- Unknown JSON fields are ignored and unfamiliar enum values map to `other` (preserving `null` as a reset on `sub_mode`, D61).

Sync runs automatically after sign-in (via First Sync when the person has no completed copy), on app open, and whenever Home opens or resumes. `SignIns` coordinates cleanup with `LibrarySync` so active syncs are cancelled and open handles are closed before copy files are deleted on sign-out, token revocation, a different `instance_id`, disconnecting or erasing local storage.

When a person has no completed copy, **Getting your library** shows progress against the first page's total with nothing focusable on screen. Pressing Back asks for confirmation before stopping, signing out locally and returning to Choose your server. Once a copy is complete, Home reads library names and item/unplayed counts from SQLite even if the server is unreachable on a cold start, showing the server-away banner with **Try again** to reconnect and resume incremental sync.

## Debugging and comparing the screens

Debug builds also show the loaded mpv version on Server. Check the library loads there on a TV. The component gallery stays in debug sources for the rendering and remote tests. Release builds include neither the gallery nor the version probe.

At xhdpi one dp is two pixels. Content starts 48 dp from either side and 27 dp from the top and bottom. Focused buttons and list items use the focus fill and contrasting text and icons without moving. The field gets a 4 dp border, and OK starts editing. The dialog starts on Cancel.

The three Figtree files are static instances at weights 400, 500 and 600 of [Google Fonts' variable TTF](https://github.com/google/fonts/tree/main/ofl/figtree). Its OFL travels with the APK. Times and codes use the font's tabular figures.

For an intentional change run `RECORD_GALLERY=1 ./gradlew :tv:testDebugUnitTest --rerun` and review the changes in `tv/src/testDebug/screenshots/`. A normal run compares the pixels and leaves its own images in `tv/build/screenshots/`. The tests render the composable with sample data and skip the native probe.
