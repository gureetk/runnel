# Android TV

The Gradle build in `android/` stands on its own. `:core` has no screens. Its Kotlin common source runs on Android and the JVM so that future clients can share it (D43). `:tv` owns Android resources and the launcher activity. The app requires API 26 and carries the two ARM builds of libmpv (D100). Sign-in, the per-person local copy and sync, the First Sync screen and copy-backed Home with random picks and local shelves, library grids, film and series pages with their file facts and cast, people, collections, card menus, search, genres, My list, Settings, letting a device sign in, and a player, which has the server convert what the TV cannot decode, are in place (D104 to D109, D111). Continue watching is also on the TV's own home screen.

## Build and test

Use JDK 21, set `ANDROID_HOME` to an SDK with platform 37.2 and build tools 36.0.0, then run from `android/`:

```
./gradlew :core:jvmTest :tv:lintDebug :tv:testDebugUnitTest :tv:checkDebugApk :tv:checkReleaseApk
```

`checkDebugApk` and `checkReleaseApk` assemble an APK, then check in it that the engine's libraries and the bundled SQLite library (`libsqliteJni.so`) are there for both `arm64-v8a` and `armeabi-v7a`, and that the classes those call by name still have their names. The build verifies the SHA-256 of the [release AAR](https://github.com/gureetk/plasma-libmpv/releases/tag/v0.42.0-plasma.1) before packaging. When updating it, check the new release digest and change the pin and digest together.

The TV tests use Robolectric on the JVM. They drive focus with key presses and compare the screens against 1920 × 1080 images at xhdpi. Review both palettes when changing the UI. Production keeps each local copy with `androidx.sqlite:sqlite-bundled`, while `:tv` unit tests use `androidx.sqlite:sqlite-framework` under Robolectric (D107). The navigation tests also use a loopback HTTP server, an encrypted file with a temporary key, activity recreation and a fresh view model to simulate losing process memory. These checks cannot establish how the remote, keyboard or native libraries behave on a TV.

The debug APK is `tv/build/outputs/apk/debug/tv-debug.apk`. Android's build tools sign it with the local debug key. CI restores the debug keystore from `ANDROID_DEBUG_KEYSTORE_BASE64` when available and otherwise uses the generated key. Keep keys out of Git. Download and unzip the Android workflow's APK artifact and run `adb install -r tv-debug.apk` with the TV connected. Updating in place requires the same signing key. Uninstalling first removes the app's data.

The release APK is `tv/build/outputs/apk/release/tv-release-unsigned.apk`, with the code and the resources that nothing uses left out. The rules for that come with the libraries, libmpv's among them, and the app adds none. It is not signed, so no TV installs it as it is: the release workflow signs it ([Releases](#releases)). It has never been started: a fault that only shrinking makes shows on a TV alone.

To include the live-server sign-in and sync tests against this checkout, start at the repository root with the Go toolchain, a C compiler and `ffmpeg` on `PATH` (required by `SyncIntegrationTest` to generate tiny test videos):

```
go build -tags sqlite_fts5 ./cmd/runnel
cd android
RUNNEL_TEST_BINARY="$PWD/../runnel" ./gradlew :core:jvmTest
```

The Android workflow supplies the binary. Without it the JVM suite skips `RunnelIntegrationTest` and `SyncIntegrationTest`. `RunnelIntegrationTest` starts a separate server on loopback with fresh data, makes the first person through setup and uses another device to approve the TV. Polling the spent code exercises the server's expiry response without waiting ten minutes. `SyncIntegrationTest` exercises first sync in small pages, updates, deletions, a clean restart, a killed server, restoring an older backup, two people on one device and changing an existing person's library access.

## Releases

Pushing a tag such as `v0.5.0-rc.2` or `v0.5.0` releases the app together with the server (D125; `02-architecture.md`, section 12). From a checkout of the commit to release:

```
git tag v0.5.0-rc.2
git push origin v0.5.0-rc.2
```

Push the tag with git. A release made on GitHub's own page has the tag's name already, and the workflow then cannot make its own.

`.github/workflows/release.yml` builds the release APK, signs it, and attaches it to the release as `runnel-tv.apk`. Its version is the tag's. The number that Android orders versions by comes from the tag too: `v0.5.0-rc.2` is 50002 and `v0.5.0` is 50099, so a release follows its candidates. A tag of any other form, such as `v0.5.0-beta.1`, fails the run before anything is published. The minor and the patch number have at most two digits, and candidates go up to `-rc.98`. The app's tests are not run again there: look that the Android workflow has passed on the commit.

`android/sign-release.sh` signs, in a job of its own, and then checks the signature, the alignment, the app's id and its version, and that it is neither a debug build nor signed with a debug key. It prints the certificate's SHA-256, which is public and is the same for every release. A pull request that changes the workflow signs with a key made for that run, and keeps no signed app.

Install it with `adb install -r runnel-tv.apk`. A debug build has another key, so it has to be uninstalled first, and what it kept goes with it. Google is bringing in a check that an app's developer is registered, on certified devices, and in all countries from 2027. Apps installed with `adb` are exempt [checked: Android Developers' questions and answers on developer verification, 1 January 2027]. What a TV does with an APK opened on the TV itself is untested.

### The key

The key is made once and kept for as long as the app exists. Android takes an update only when it is signed with the key of the app that is installed.

1. Make it, with a JDK's `keytool`, on a computer of your own and outside any checkout. It asks for a password; take a long one from a password manager.

   ```
   keytool -genkeypair -keystore runnel-release.p12 -storetype PKCS12 -alias runnel -keyalg RSA -keysize 4096 -validity 10000 -dname "CN=Runnel"
   ```

2. Keep `runnel-release.p12` and its password in two places that do not fail together, outside the repository. GitHub does not show a secret again, so it is no backup.
3. On GitHub, in the repository's **Settings**, **Environments**, make an environment named `release`, or open it if a tag's run has made it already, without any rule. Under **Deployment branches and tags** choose **Selected branches and tags**, and add one rule: ref type **Tag**, pattern `v*`. That rule is what keeps the key from a pull request, so set it before the secrets. Set **Required reviewers** to yourself as well. The rule looks only at a tag's name, so without this, anyone or anything that can push to the repository could tag a changed workflow and read the key. With it, each release waits until you approve it on its run's page.
4. In that environment, not under the repository's own secrets, add two environment secrets. `ANDROID_RELEASE_KEYSTORE_PASSWORD` is the password. `ANDROID_RELEASE_KEYSTORE_BASE64` is the whole text that this prints:

   ```
   base64 < runnel-release.p12
   ```

Without the two secrets a release holds the server alone, and the run carries a warning. With one of them, or a password that does not open the key, the run fails and nothing is published.

**If the key is lost**, no installed app can be updated. A new key works, but each TV has to uninstall the app and install the new one: its sign-ins and its copy of the library go with the old one. What was watched is on the server and stays. **If it is stolen**, someone else can make an app that a TV takes as an update, so treat it as lost and say so in the release's notes.

## Connecting

A bare host uses HTTP on port 8610 unless a port is given. An HTTP or HTTPS URL keeps its proxy path and explicit port, defaulting to 80 or 443 respectively. A bare IPv6 literal is a host. Put it in brackets in a URL or to add a port. An empty host, a scheme alone or an explicit port outside 1 to 65535 fails before a request. Use plain HTTP only on a trusted network (D32). The Android discovery flow listens for the proposed `_runnel._tcp` service and checks its advertised id against the server's. Each resolution gets three seconds, a client limit to try on a TV. The TV cancels outstanding resolutions on timeout or when leaving discovery where [Android supports it](https://developer.android.com/reference/android/net/nsd/NsdManager#stopServiceResolution(android.net.nsd.NsdManager.ResolveListener)) (API 34 or T Extensions 7). On older versions it resolves one at a time and ignores late callbacks. A timed-out lookup can still occupy Android’s resolver. If Android reports it busy, the TV waits 200 ms and queues the candidate again while discovery is active. Each lookup still has a three-second timeout. HTTP probes run independently, each with the client’s 15-second request timeout. A failed lookup or probe skips just that candidate. A matching server that needs an update is listed by name with an update notice, but cannot receive credentials. If the app needs updating, discovery reports the required app version and the client stops sending requests. Before T extensions 7 the TV holds a Wi-Fi multicast lock while it looks, as Android's documentation of NsdManager asks. From then on the system does this for the app in front. The first server found takes the focus, unless a key was pressed or five seconds have gone by. The server's side is in `04-api.md`, section 3.6. Discovery on a TV is untested.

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

On a cold start with one saved person who already has a completed local copy, the TV opens cached Home promptly and verifies the server, token and changes in the background. With more than one saved person, it opens the cached **Who’s watching?** picker promptly on the last person while verifying the server in the background. Home reads the person's library names, counts and cards from their local SQLite copy. Its tabs retain focus when the activity is recreated and recover when a tab, banner or card disappears. OK on the avatar opens the person panel. From there add a person or switch between them, open Settings, let another device sign in or sign out. The picker also offers **Add person**. Starting **Add person** from an offline Home or picker verifies `/api/v1/server` first before opening pairing or password sign-in; if the server does not answer, it offers **Try again** and returns safely to the previous screen on Back without sending credentials. Hold OK on a name in the picker to sign that person out. Confirmation starts on Cancel. The question ignores the repeats and the release of the OK that opened it, so it stays until OK is pressed afresh. Back closes a dialog or panel and restores focus.

If the server does not answer or reports an error, **Manage saved sign-ins** lets you choose one person to sign out. The same confirmation applies as in the picker and person panel. If the TV cannot reach the server or sign-out returns a 5xx error, it removes only that person locally and explains how to remove this TV from their device list on the server. It does not send a token to an address it could not verify. Other people and the server address stay saved.

Server in Settings shows the name, address, version and a QR code for the web interface. When it is opened, the TV times ten consecutive unauthenticated `GET /server` calls with a monotonic clock. Response time in milliseconds is the mean of the fifth and sixth sorted durations. A failed check leaves its line empty. This measures the round trip through the client, including reading the answer. Choosing another server asks for confirmation before signing everyone out. The TV tries to revoke each token on the verified server and clears the local records even if the server is offline.

If the TV cannot open saved sign-ins, try again or confirm erasure to start over.

## Local copy and sync

Each person gets their own SQLite database file (`user_<id>.db`) under `noBackupFilesDir/copies`, kept in common Kotlin code through `androidx.sqlite` with `sqlite-bundled` 2.7.1 (D107). Copy files store only library metadata, items, watch state, My list, series track choices, sync position, the details and people that were fetched, and the version chosen on this TV—never tokens or passwords. All database opens, queries, writes, closes, deletions and directory scans run off the main thread on an I/O dispatcher.

`LibrarySync` pulls `/api/v1/changes` through `SignIns`, validates mandatory wire fields before opening a write transaction, and applies each valid page inside a single `BEGIN IMMEDIATE` / `COMMIT` transaction, rolling back the whole page on failure so `seq` and `epoch` never run ahead of the rows. Syncs are serialized per person and cancellable between pages and inside requests.

- Every page's `instance_id` is checked against the verified session and the copy's recorded owner. If they disagree, sync stops without applying the page or reusing stale credentials, invalidates the old copy, rechecks `/api/v1/server` without credentials and follows the verified instance-change and sign-in flow so a new copy starts from zero only under the new server's authenticated identity.
- A `reset` response empties and rebuilds the copy from `since` 0 (bounded against repeated resets), immediately clearing previously displayed libraries on Home and handing off to First Sync so withdrawn libraries cannot linger on screen. If resetting the database fails, the person's copy is marked for deletion in persisted sign-in state and cannot be displayed again across activity recreation or process restart until the old copy is removed and rebuilt, while preserving saved sign-ins and other people's copies.
- A clean server restart changes `epoch` while continuing the same sequence and keeps the copy without resetting.
- Initial-copy readiness (`completed`) is tracked separately from whether an incremental sync has caught up (`caught_up`), so interrupting incremental sync between pages keeps a completed copy usable offline and resumes from the committed cursor.
- Mandatory page fields (including explicit `library_ids`, `reset`, and explicit `null` removal markers versus omitted fields), row sequence windows (allowing contextual parent rows ahead of `upto` up to `latest`), monotonic per-row sequences, and reset payloads/cursors (preserving minimal and restored-server resets while rejecting contradictory non-empty change arrays) are validated before committing; malformed pages are rejected without touching existing rows or advancing the cursor. Unknown JSON fields are ignored and unfamiliar enum values map to `other` (preserving `null` as a reset on `sub_mode`, D61).
- Tombstones in `deleted` remove the item and its genres, images, watch state, list entry, series preferences, kept details and chosen version.
- The authoritative `library_ids` set is tracked transactionally so unchanged pages skip whole-copy cleanup scans, while removed libraries are dropped through indexed `library_id` deletes and committed removals reach Home immediately even if a later page fails.
- Foreign keys are not enforced, so out-of-order `state`, `list` or `prefs` rows arriving before their item survive across pages. When a sync reaches the final caught-up page, any remaining unmatched personal rows (for example after whole-library deletion, which writes no per-item tombstones) are reconciled inside the same transaction.
- The series' track choices in the copy are read by nothing yet: the player takes every level from the detail, which it asks the server for at each start. So the copy does not keep `season_prefs` and `library_prefs`, which it ignores as unknown fields. A screen that comes to need them has the copy built again once (`04-api.md`, section 5).

Sync runs automatically after sign-in (via First Sync when the person has no completed copy), on app open, whenever the app returns to the front, when it is left from the player, and when a library, a film or series page or the Home tab is opened, Back to Home included (`04-api.md`, section 5). Opening one of these starts a sync only if none is running and the last successful one finished more than 60 seconds ago, so an app left in front catches up when it is next used. There is no periodic sync. Each sync begins by verifying `/api/v1/server` identity before it sends a token, so a replacement server at the same address triggers the instance-change flow instead of same-server revocation, and discards stale results if the active person, server or destination changes. `SignIns` coordinates cancellation, handle closure and deletion of copy files (including `.db-wal`, `.db-shm` and `.db-journal`) with `LibrarySync` on sign-out, token revocation, a different `instance_id`, disconnecting or erasing local storage; unresolved copy deletions are persisted in sign-in state so they survive reauthentication and process restart, and startup reconciles both abandoned and pending-deletion copies without touching unaffected accounts.

When a person has no completed copy, **Getting your library** shows item progress (`X of Y items`, since the server's `total` counts every type of item including series, seasons and collections) against the first page's total with nothing focusable on screen. Pressing Back asks for confirmation before stopping that person's sync, signing out and removing only their incomplete copy, and keeping every other saved person and their copy intact. If other saved people remain, the TV returns to the remaining person's Home or the picker; if they were the only saved person, it returns to Choose your server. Once a copy is complete, Home opens promptly from SQLite even on an offline cold start or temporary server outage (5xx or timeout), showing the server-away banner with **Try again** while still handling revoked tokens, incompatible versions and server instance changes distinctly.

Copy-storage failures (a damaged SQLite file, a full disk or an unavailable copy database) are handled separately from encrypted sign-in storage: failed handles are closed, raw SQLite errors never reach the UI, encrypted credentials and other people's copies stay intact and recoverable checkpoints are not automatically erased. A transient full-disk or I/O failure during incremental refresh keeps a readable copy browsable with a banner offering **Try again** and an explicitly confirmed **Rebuild library copy**; a damaged or unreadable copy opens a recovery screen with **Try again**, an explicitly confirmed **Rebuild library copy** (removing only that person's copy) and **Switch person** when other saved people exist—never offering to erase saved sign-ins and never entering an automatic retry or rebuild loop.

## Home

The top row has Search, Home, a tab per visible library by name (one Libraries tab opening a scrollable list when there are more than six), My list, and the person's avatar. Choosing a library opens its grid. The existing person panel opens from the avatar and Back restores it.

Home shows a horizontal row of up to eight large 520 × 180 dp picks from `GET /home/pick`, in the server's order (D108). It asks for consecutive skips, stops at the count or eight, and does not advance or shuffle on its own. The ordered ids of a complete successful answer are stored with the person's copy, not the response cards. Only ids still present in the copy are drawn; deletion, loss of library access and copy reset remove them. The web's single banner is unchanged. The four smaller rows, in order, are Continue watching, Next up, Recently added and My list. Empty rows are omitted, each holds at most 20 cards, and SQL selects and orders just those rows in `:core`. Pictures come from the card's image keys through `GET /api/v1/img/{key}/{w}` (D109), using the nearest stored width at or above the display width, or the widest available. The fixed colour-filled rectangles are present first. Images decode to the display bounds; one shared loader keeps a bounded disk cache (64 MiB) and memory cache (10% of the app's available memory as a sizing policy), and sends no token. The cache is shared by everyone on the TV. Both parts are cleared whenever a person's copy is deleted: on sign-out, a revoked token, a replaced server, leaving the server and **Rebuild library copy**, and on erase. The pictures of those who stay load again from the server. A failure to clear them does not stop a sign-out. A `reset` from the server empties the copy in place and keeps the images (`10-clients.md`, section 3). The cache budget and rendering performance are not measured on hardware.

Continue watching shows the series or film title, episode number or kind, time left and progress. Next up shows the episode number and title without progress. OK on a card of these two rows plays at once, and leaving the player shows the title's page. A card that is not available opens that page, which says why. In both rows an episode stays in place with an unavailable mark if the episode itself is unavailable or its series' folder is away.

Recently added folds episodes into their series with the new count, honours `new_on_home`, and uses the TV's local midnight 30 days back: the server uses its own local midnight and does not expose its time zone, so at the cutoff these can differ when the clocks or time zones differ. My list uses the saved list time and title/id tie-breakers. When its row is full it ends with **See all**, which opens the My list tab. Recently added is full far more often and has no such tile, since there is no page of everything that is new. Recently added and My list use the poster when present and otherwise crop the thumbnail to fit the card.

Home is drawn from SQLite before any network refresh; picks refresh after the copy has caught up. A failed pick request does not replace saved ids with a partial result. An explicit retry can cancel a refresh already in flight, including one waiting for picks. While changes are pending, the TV skips separate refreshes because each successful change triggers a sync.

Focus starts on the first Continue watching card, otherwise the first available hero (or the first other row, or Home if none). Left and Right move within a row; Up and Down remember the last card in the adjacent row. If a sync moves the focused card within a row, the row scrolls to keep that card in view. Back goes from content to the selected tab, from another tab to Home, and from Home's tab row out of the app. OK opens the film, home video or series without the tab row. Continue watching and Next up open a series on the specific episode shown. Back restores the opening card when it still belongs to that row.

When the server is away, the banner and Try again sit under the tabs, the copy still supplies the rows, and cached artwork remains available. A server with no items shows Nothing here yet and its web address; a nonempty library with no Home rows offers the library tabs. A full or unavailable copy keeps its existing retry and rebuild actions.

The Android workflow exercises the live Runnel Home comparisons using the server built at that checkout and small 64 × 64 synthetic videos made by ffmpeg. It compares ordered ids and the displayed row data to the four rows of `GET /home` for two users, one restricted to a library, and checks the pick order and offline persistence. JVM focus and 1920 × 1080 screenshots cover Home, scrolled rows, the library picker, the film page, an empty Home and the server-away state in Paper and Lagoon; no device result is implied.

## The TV's own home screen

The launcher shows the app's banner, and Runnel's part of Android's Watch Next row, which most TVs call Continue watching (TV2). In it are the films and episodes that Home's Continue watching and Next up show, a series once, the last watched first and ten at most. They come from the TV's copy. What is not available is left out, and so are home videos: the row is for films and episodes.

**Whose they are.** The person who is in the app, or was last. When another opens their Home, their entries take the place of these. Each entry names its server and its person. OK on one starts the player at the saved place for that person, and asks nobody who is watching. When that person is signed in no more, it only opens the app. Back from the player goes to that person's Home. Any app on the TV can start the activity, so an entry carries a secret that only the system is given, and without it nothing plays.

**When it changes.** When Home opens, after each sync, and when the app is left from the player, once the server has the last place. An entry leaves when its title is finished or marked as played. Android lets a person take one out of the row. It stays out until they watch more of it, or the series has another episode to go on with. Signing a person out takes theirs away, and so does another server. What that missed goes at the next start.

`WatchNextRow` compares what Android's table holds with what should be there, and writes only what differs. The table asks for the permissions `READ_EPG_DATA` and `WRITE_EPG_DATA`, which Android grants without a question. A TV that has no such table, or refuses, goes without the row. The launcher cannot be relied on to fetch a picture over plain `http`, so the app keeps the pictures of these entries and hands them out itself (`Pictures`). It hands out nothing else. Any app can ask, but the names of the pictures cannot be guessed.

**To try on a TV:** that the row shows Runnel's entries at all, with pictures and progress; opening one with the app closed, and with something else playing; taking one out of the row; switching person; signing out. Some launchers let a person hide an app's entries in their own settings.

## Library grids

OK on a library opens six posters across, with the title, year when known and an unavailable badge when the item or its folder is away. Films, series and home videos use the same top-level list as `GET /items?library=…`. Focus starts on the first poster. Left and Right stay in the row. Up and Down move a row at a time, stopping at the last poster in a short row. OK opens the same pages as Home. Holding OK, or the remote's menu key, opens the poster's menu. Back restores the poster, then the current tab, then Home. Up from the first row reaches the filters and then the tabs, via the retry banner when present.

**Sort** opens a side panel. Title uses the server's sort title, which omits leading articles. Date added uses the newest episode for a series. Release date falls back to the year. Those two and Rating run highest first with missing values last. Ties go by sort title and id. **Genre** opens the genre choices with library counts. **Unwatched** includes a series while a numbered episode outside the specials remains unplayed. Both filters are also in the sort panel. Changes apply immediately and keep the current poster when possible, also when a sync's read is still under way. Back restores the opening control. With no matches, **Show everything** clears both filters. An empty library shows the web address for adding folders.

In title order **Jump to a letter** starts on the current poster's group and skips empty groups. OK moves to the first matching poster. As in `GET /items/letters`, # covers titles before A and ~ appears for titles after Z.

The TV reads a window of up to 24 cards from the open per-person copy. SQLite computes counts, letter offsets and the current item's position after a change. The grid does not wait for a sync request or a pick. If the focused poster leaves the list, as when a sync marks it played under Unwatched, the poster that takes its place gets the focus, or the last one if it was at the end. A change of sort or filter that leaves it out starts at the top. A move, a sort or a filter chosen while a sync reads the grid again is kept: the read it overtakes is dropped. While a row is being read the grid ignores further Up and Down presses, so a slow read slows a held arrow and does not stop it. If the copy cannot be read, the grid keeps the posters it has under the banner, and the next press tries again. The live JVM comparison uses the same generated videos and two accounts as the Home test. It seeds synthetic provider fields in the stopped test server's database before the first sync and compares grid ids in order and totals with `GET /items`.

A failed read of a grid window keeps the previous posters. If the copy reopens successfully the TV reads the window again. A persistent failure leaves the existing retry and recovery controls available.

## Search, genres and My list

**Search** has the TV's own keyboard on the left and the results on the right. The keyboard has ten columns, so Up and Down keep the column. Each letter asks `GET /search` for at most 100 titles, after a pause of 150 ms that lets a quick hand finish. The server matches and orders, and the cards are drawn from the copy by the ids it answers, so they look and open as everywhere else. When the copy lacks a title that the server found, the TV syncs at once, once for each text, and says that something new is on its way if nothing else was found. What was found stays while the next answer is on its way, and while the server is away. Right from the keyboard goes to the first row in view, Left from the results back to the key that was used last. The best answers are in view after every letter, and a result or a genre that moves while it has the focus keeps it. Delete repeats while it is held. Letters from a hardware keyboard are typed too, and bring the focus back to the keyboard. A phone's remote app works only if it sends keys, since there is no text field for an input method: that is untested. With nothing found the focus stays on the keyboard, where the text can be shortened.

With no text, Search shows the genres of every library with their counts, most titles first. They come from the copy and work while the server is away. A genre that only one library has opens that library filtered by it. Another opens a page with a row for each library, up to 20 titles, and **See all** opens the library filtered. Opening the library from its tab, or from Libraries, shows all of it again. The text, what was found and the place in the tab are kept while Settings is open and when Android makes the activity again. A new start of the app begins at Home.

**My list** is a grid like a library's, of every library at once, newest first. **All**, **Films** and **Shows** filter it, and **Sort** orders by when a title was added to the list or by title.

The copy answers all but the search itself, so the server needs nothing new for them.

## Settings

Settings opens from the person panel. The entries are on the left, and the page of the entry in focus is on the right. Right or OK goes into the page. Left and Back go one step back: out of a list, to the entries, and then out of Settings with Back. The focus is in one of the two sides and nothing in the other can take it, also when a sync or an answer takes away what had it.

- **The person**: switch person, add a person, sign out.
- **Languages**: the audio and subtitle language and when subtitles show, for everything the person watches. They are the person's general defaults on the server (`GET` and `PUT /auth/me/prefs`, [7.8](04-api.md#78-track-preferences)), so they follow them to every device. A choice made in a series wins over them, and so does a library's own default (D110), which is set in the web interface and not here; the line at the foot of the page says so. A choice shows at once and is saved even when Settings is left. Each choice changes only its own part of what the server has at that moment, so a change made on another device in between stays. If it cannot be saved, the page goes back to what the server had and says so. A language or a mode that the TV does not know, chosen elsewhere, is shown and kept.
- **Subtitle appearance**: the size, how far up, and a box behind plain subtitles, with a picture of two lines as they will look. Left and Right change a value where it stands, so Back is the way out of those two rows.
- **Playback**: whether the next episode starts by itself. Both of these are kept on the TV for each person, in the app's private preferences. Below it is a switch for each video format: what this TV plays as it is (D37). One that its chip decodes starts on, and one that it would decode in software starts off. They are for everyone on the TV, since its chip is. H.264, HEVC and AV1 are always there, and what else the person's libraries hold comes after them, once the server has said so. Eight and ten bits share a switch where the chip treats them alike.
- **Theme**: Paper or Lagoon, at once. It is kept on the TV, for everyone who uses it, in the app's private preferences, and is not in a backup.
- **Let a device sign in**: below.
- **Server**: its name, address, version and how fast it answers, which is the median of ten requests made when the entry is opened. **Get the library again** asks first, then drops the person's copy and gets it from zero. The server and the sign-in are checked before anything is dropped, so that a server that is away costs nobody their library. The versions chosen on this TV go with the copy. **Choose another server** asks first, and signs everyone on the TV out. A QR code opens the web interface.
- **About**: the versions, Runnel's licence and source code, TMDB's notice, and the licences of everything the app is built with, in full. `tv/src/main/res/raw/licences.txt` holds them: add to it when a dependency is added. **TMDB asks for one of its logos beside the sentence** (`06-library-and-metadata.md`, section 6.4). The logo is not in the repository yet, neither here nor in the web interface.

**Letting a device sign in** opens from Settings and from the person panel. The keyboard is the one of Search, in capitals, with the characters that a code never has switched off and skipped. With the sixth character the TV asks the server which device waits (`GET /auth/pair/{code}`), shows its name and app, and puts the focus on **Approve**. An admin whose sign-in on this TV is a full one can choose whom the device is signed in as. A TV that was paired has a `playback` sign-in, and lets devices in as its own person only. A code that no device waits with puts the focus on Delete, and a server that does not answer on **Try again**. An approval that was sent is for the person who was shown when **Approve** was pressed, and is finished even when the page is left. Afterwards the TV says for three seconds which device is signed in, and as whom if it is somebody else, or that it was not let in. It returns to Settings, or to Home with the panel closed, which would hide what it says.

## What a screen reader says

Every control has a name, and every panel and dialog a title that is spoken as it opens. The screenshot tests check both on every screen they draw. A card is one element, and its episode and time are spoken in words: "season 1 episode 4, 16 minutes left". In Settings and in the list of people and versions, one choice of several is a radio button that says whether it is chosen. This is checked on the JVM, not with TalkBack on a TV.

## Film and series pages

A film or home video opens on **Play**, or **Resume** with the time left when the runtime is known. A series opens on the episode the server would resume. These pages read the person's SQLite copy independently of the grid window or Home row. A background sync can move or remove the opening card without closing a page whose item is still present. A deleted title or withdrawn library closes its page. A copy reset also discards any open episode options.

The header shows the title, backdrop, year, runtime or series counts, age rating, score, genres, progress and overview where present. Season, episode and unwatched counts appear only when positive. The progress bar sits above the captions of the round controls. An unavailable item or folder dims the backdrop and leaves **Not available** focusable. OK on the main button or on an episode plays it ([The player](#the-player)). **Play from the beginning** stands beside **Resume**, and a series has **Play from the first episode** where the main button would start elsewhere. While the server is away, playing and changes explain that the server is needed.

The series action follows the three steps of `resume` in [the API](04-api.md#22-item-detail). It takes the most recently started unfinished episode by last playback time, including a special or one without a number. Otherwise it takes the next unplayed numbered episode after the last one played, skipping specials and unnumbered episodes for both positions. Without a candidate it starts at the first episode in list order.

Down reaches the selected season and then the episode. Left and Right move among season chips and the season mark. OK selects a season. Sync keeps focus on the same chip if it still exists. If that chip disappears, focus returns to the selected season.

Specials come last. Decimal episodes take their place between numbers, other unnumbered episodes follow the numbers, and a file spanning two episodes has one row. The change feed carries running numbers on episodes, so a series with those numbers has one continuous list without season chips. A double episode reads **S2 E1–E2**, **Special 1–2** or **E 113–114**. When the server maps running episode 113 to season 2, episodes 13–14, the TV adds the span (14 minus 13) to 113 to get 114. The played or unavailable badge sits at the top right of the thumbnail.

Up and Down move through the list. Holding OK, or the menu key, opens the episode's menu, which starts with **Play** and, for an episode in progress, **Play from the beginning**.

The round controls change My list and played state. Marking an entire series asks for confirmation, initially on Cancel, and includes specials. A season mark affects only that season. Both password and paired sign-ins can send the changes. The TV processes changes in the order pressed. It sends one PUT or DELETE for each change and waits for the resulting sync before sending the next change. It shows the new state only after the change arrives through the feed. A failed request is never queued for replay. Leaving Home for another page, a switch of person or a sign-out cancels every change that is still waiting its turn.

### File facts, versions and cast

A page draws from the copy at once and then asks for `GET /items/{id}`. The answer is kept in the person's copy with its `seq`, so the next visit has it at once and it is there while the server is away. The TV asks again when the card's `seq` has moved past it, when it said that a file was away, and while a disk of the library is away, since a disk does not move an item's `seq`. A series asks for its own details, for the cast, and for those of the episode that its main button plays. The request runs beside a sync. If a refresh replaces the connection meanwhile, it asks again on the new one. A failure leaves the page as it is, and the next sync asks again. A `401` or another instance takes the same way out of the page as it does in a refresh. A `reset` drops what was kept with the rest of the copy (`10-clients.md`, section 3).

The info chips give the picture, its codec and range, the sound of the default track, subtitles and the number of versions. They are one control, above the main button, and their row keeps its height before the answer comes, so nothing moves. OK opens **File details** in a side panel: the picture, every sound and subtitle track, and the file. Down reads on through a long list. With several versions the panel starts with them, as the round **Versions** button does. Choosing one sets what Play will use for that title on this TV, for that person. It is not sent to the server. If its disk is away and another version is there, that one is used.

Cast and crew stand below the overview of a film, and after the last episode of a series: the cast in billing order, then directing, then writing. Down brings the row up. Photos load as the row reaches them. OK opens the person's page, with the titles in the libraries this person may see and the role in each. It is asked for on every visit and kept for when the server is away. The name and the photo come from the card that opened it.

A film of a collection has a row of that collection's films, numbered in release order with their progress, and **See all** opens the collection's page. Both come from the copy and need two of its films. The page's main button plays the first film not played. Marking a collection asks first.

A title with no artwork has a plain tile in place of the backdrop, and while the server has not matched it, a line that says why. Pages open above one another, and Back returns to the card that opened each.

### Card menus

Holding OK on a card, or the menu key, opens its menu: **Add to My list** or **Remove from My list**, **Mark as played** or **Mark as unplayed** (a series is played once its specials are too, as marking it takes them all), **Go to series** on an episode outside its series' page, and **File details**, which a series does not have. People have no menu. Marking a whole series asks first. The panel ignores the key that is still held until OK is pressed afresh, and Back returns to the card. Every side panel has a title that a screen reader speaks as it opens. When a change takes the card out of its row, the focus stays on the card beside it, or on the next row when that was the last.

A poster carries one badge: away, then how many episodes are new, then how many are left to watch, then played. A film in progress has its bar. A card that is away is dimmed and says **Not available**.

The Android workflow runs the live two-person comparison in `SyncIntegrationTest`. It compares the page with `GET /items/{id}` and the episode rows with `GET /items?parent=…`, checks resume choices and verifies changes from a paired sign-in. A second live test seeds a collection, credits and people in the stopped server's database, as no metadata key is used, and checks the details of two versions, a subtitle file beside the video, a person's titles, a film whose file is added later, and what is left when the server has gone. Robolectric covers both colourways, remote focus, updates while browsing and the grid across multiple 24-card windows. These are JVM checks. Behaviour on TV hardware remains untested.

## The player

**Nothing here has run on a TV** (D111). It is tested with a stand-in for the engine, with the desktop's mpv against a real server, and with screenshots. What only a TV can show is listed at the end.

**Who does what.** `Playback` in `:core` is one visit to the player: what plays, from where, on which tracks, what comes after it, and what the server is told. It knows the engine only as `PlayerEngine`. `MpvEngine`, also in `:core`, turns that into mpv's commands and properties, over the small interface `Mpv`. `LibMpv` in `:tv` is that interface over the pinned library, with the surface it draws on. `PlayerFlow` keeps one engine for as long as the app lives, since loading it takes longer than opening a file, and opens and closes the visits.

**Where it starts.** At the saved place, in the version chosen on this TV, or else the one the place was saved from, or else the one the server would play. A start and a jump of more than a minute land on the keyframe before. A shorter jump lands where it was asked to. A title in several parts has one clock.

**Progress** follows D64. Nothing is reported before the first picture. Then it is told at the start, every ten seconds while it plays, at each pause and jump, and at the end. Reports go one after another, of all visits in one line. A pause or a stop that gets no answer is held and tried again for about four minutes, also when the player has been left or the next episode plays. It is dropped once there is something newer about the same title, so that it never takes a person back. The page behind waits up to three seconds for it before it asks for changes, so that it shows where the person got to. A player that was left paused for more than five minutes sends no stop: the server has closed that playback by then, and the person may have gone on elsewhere. What ends before the file's own end is asked for once more from there, and then the player says that it stopped. It never counts as watched. One exception: a file whose picture and sound are shorter than it says ends where they do, once it has stopped twice at the same place in its last tenth.

**The remote.** With the controls away: OK pauses and shows them, Left and Right move ten seconds and show the bar, Up and Down show them, Back leaves. With them there: Back takes them away. On the bar, Left and Right move ten seconds, and faster while held, so that any length takes about the same time. It goes there 0.6 seconds after the last press, or at once with OK. The keys for play, pause, rewind, fast-forward and next work throughout. A press that began before a control had the focus does nothing to it. The controls go after four seconds while it plays. They stay when it is paused, while a panel is open, and with a screen reader on, and they come by themselves when something else has paused it.

**Tracks.** The lists are side panels. What is picked is kept on the server for the season, which makes it the series' choice too, or for the specials alone (D110; `04-api.md`, section 7.8). To a server without `prefs_levels`, which sends no `prefs_fallback`, it is kept for the series. The line at the foot of both lists says which. What a file starts on goes down the levels of the detail, `prefs` and then `prefs_fallback`, by rule 5 of `10-clients.md`, section 3, whose shared cases, `internal/api/testdata/track_choice.json`, run in `TrackChoiceTest`. Within a visit, a pick goes on to the next episodes of its season even where it could not be saved; another season starts as the server says. A pick in a film lasts as long as the film plays. **Subtitle appearance** opens its settings over the paused picture.

**The next episode** is offered from a chapter that is named as the credits, in the last quarter, or else for the last 30 seconds. **Play now** has the focus, except from someone who is moving along the bar. It starts by itself at the end, unless **Hide** was pressed or the setting is off. At the end of a film, or of the last episode, the player closes.

**What the TV does not play as it is** is converted by the server as it plays (`04-api.md`, section 7.3). `Conversion.kt` decides, from the file's codec, bits and size, what Android says of the TV's own decoders (`Chip.kt`) and the switches in Settings. It asks for the first of HEVC, H.264, VP9 and AV1 that the server makes, the chip decodes and no switch turns off: with ten bits where all of that holds for ten, and at 1080p at most where the picture is larger than the chip takes. With nothing known to suit it asks for H.264. Where the server makes none of these, the file plays as it is, in software.

- **A stream cannot be moved about in.** A jump goes to what the player still holds, or else takes another stream that starts there. Another audio track, or another subtitle track inside the file, takes another stream too, from the same place. A track in a file beside the video does not. A track that a stream cannot carry (`in_transcode`) is not in the lists while the file is converted. The player keeps five seconds ahead, so that the encoder does not run off.
- **It starts ahead of Play.** What would play when OK is pressed, a card of Continue watching or Next up or the main button of a page, is got ready once it has had the focus for half a second (`prepare`, section 7.5 there). So is an episode in its series' rows, and the next episode, 25 seconds before the end. The server takes one of these every three seconds, so one that comes sooner after the last waits for its turn. Cards that open a page first are not: their page does it. Play takes the stream that waits, if it asks for exactly that one within 28 seconds. Nothing is said when the server refuses this.
- **The fonts** of a file's styled subtitles are fetched once, before its stream is got ready, and kept in the app's cache, 256 MiB of them at most, until someone signs out, as the artwork is (D67). Until they are here a stream brings them itself. Each file has a folder of its own, since mpv looks in one, with the app's own font in it.
- **Coming back to the app** takes another stream from the same place. mpv starts a file again when it is given a new screen, and in a stream it would go on from the next keyframe.
- **When it is refused**, the player only knows that nothing came. The app asks the server to get the same stream ready, and that answer says why. With no room it says who is watching, where, and who has paused, and offers **Try again** and **Play without converting**. For a kind of Dolby Vision that the server cannot convert (D117) it says so at once, and offers the same two. It asks once more by itself in one case: another playback that has just started, for which it waits as long as the server says. A codec or a height that the server does not make is asked for otherwise.
- **A stream that breaks off** is asked for once more from there, as above, with the same exception: mpv cannot tell a stream that was cut from one that has ended, and a file with a subtitle long after its last picture ends early too. That is also what happens when a player was paused for so long that someone else got its place.
- **The sidecar** of `05-playback.md`, section 9, is for stage 10, and the app does not look for one.

**What interrupts it.** Leaving the app pauses it. So does another app that takes the sound, and headphones that are disconnected. Another app that needs the sound for a moment gives it back, and it goes on. The screen does not sleep while it plays.

**Decoding.** mpv draws the picture and the subtitles together (`vo=gpu`), with frames from the chip's own decoder where it has one. mpv goes on in software where the chip fails, or where a switch in Settings asks for it, which a weak chip may not keep up with. HDR is mapped to what an SDR picture can show, and Dolby and DTS sound is decoded on the TV, not passed on to a receiver. A file wider than 1080p gets the whole of a 4K screen.

**To try on a TV**, beside what `05-playback.md`, section 12, lists: that there is a picture at all, and how soon; H.264, HEVC 10-bit and AV1, with the decoder that **More**, **Show playback stats** names and the frames it drops; 4K, whether it is sharp and keeps up; sound and picture together after a pause, a jump and a change of audio track; the home button and back again; letters that Figtree lacks, in Japanese or Arabic subtitles; an address with `https`; the held keys of that remote; and ten episodes in a row, for memory. Of converting: whether the switches in Settings name what the chip decodes; the time to the first picture, cold and after a second on the button; a jump and a change of audio; styled subtitles with their own fonts; a pause of ten minutes; and two TVs at once, with room for one.

## Where the stage stands

The fourteen exit criteria of stage 6 (`01-roadmap.md`, section 8) are met on a real TV or not at all, and **nothing here has run on one. The stage is not done.** What is below is what the tests show so far, on 1 January 2027. "By tests" means on the JVM: with a server built from the same checkout, with desktop mpv in place of the app's own, and with key presses sent to screens that are drawn and not seen on a TV.

| | Criterion, in short | Where it stands | What shows it |
|---|---|---|---|
| 1 | Pair, browse, search, play, resume, next episode, with the remote alone | Each part by tests. Needs a TV as one walk | `SignInTest`, `BrowseTest`, `PagesTest`, `PlayerTest`, `NavigationTest`; `PlayerIntegrationTest` plays, resumes and goes on |
| 2 | A file the TV decodes: first frame in 0.5 s, audio switch in 0.1 s | Built. Needs a TV | No figure exists |
| 3 | One it does not: 1.5 s cold, 0.5 s after a warm-up, audio switch in 1.5 s | Built. Needs a TV, and the server's own GPU | No figure exists |
| 4 | A position saved on the TV reaches a second device | By tests | `SyncIntegrationTest`, `PlayerIntegrationTest` |
| 5 | With the server stopped Home draws, and says so | By tests | `NavigationTest` |
| 6 | A format decoded in software only is re-encoded, and played as it is with its switch on | By tests, with a made-up list of decoders. What a real chip answers needs a TV | `ConversionTest`, `ChipTest`, `SettingsTest` |
| 7 | The app finds the server, and takes a typed address | Each side by tests, and never together: the server's with Avahi and on a simulated network, the app's with a stand-in for Android's search. Needs a TV | `internal/discover`, `DiscoveryTest` in both modules; `RunnelClientTest` and `SignInTest` for a typed address. Refusing the permission has no test |
| 8 | An early end is asked for again once, then told, and never goes on | By tests | `PlaybackTest`, `PlayerIntegrationTest` |
| 9 | No slot: who watches, on which device, and the file as it is | By tests | `PlaybackTest`, `PlayerTest`, `NavigationTest` |
| 10 | Fonts are fetched once, every request asks for none, and criterion 3 holds with tens of megabytes of them | By tests, but that a stream asked for before they are here brings them itself. The times need a TV | `PlaybackTest`, `FileFontStoreTest` |
| 11 | A database put back, a stop that was not clean, unknown values, a second person | By tests | `SyncIntegrationTest`, `LibrarySyncTest`, `LocalCopyTest` |
| 12 | A film stopped at once keeps its place; reports are numbered; dropped frames reach the log | By tests. That the count is right needs a TV | `PlaybackTest`, `PlayerIntegrationTest`; `internal/api/progress_test.go` for the log |
| 13 | The next episode starts on the tracks chosen | By tests | `TrackChoiceTest`, `PlaybackTest` |
| 14 | The server work is merged, each piece with its test | Merged | The list in `01-roadmap.md`, section 8 |

Not built: TMDB's logo in **About**.

## To try on a TV, in this order

For one person with a TV, its remote, a server and a second device that can show its web interface. Each part rests on the ones before it, so stop at a fault that the next part needs, and write down what the TV, the file and the screen were. Keep what you find about your own devices and library out of the repository (D28).

The server first: run the checks that section 7a of `01-roadmap.md` still owes, on the same build. A slow server is otherwise taken for a slow app.

**1. It starts**

1. Install `tv-debug.apk` (see [Build and test](#build-and-test)) and open it from the TV's home screen. Is Runnel's banner there, and is the text inside the screen's edges?

**2. Signing in**

2. On a TV with Android 17 or later, refuse the access to the local network, read what the app says, and allow it in the TV's settings. Is the server found without an address, and how soon? Does a typed address work too?
3. Pair with the code from a phone, by the QR code and once by typing it. Let one code expire.
4. Add a second person with a password, on the TV's keyboard. Sign that person out, and in again.
5. **Settings**, **About**: a debug build shows mpv's version. If it does not, the player's library does not load on this TV, and nothing from part 4 on will work.

**3. Browsing, with the remote alone**

6. Is the first sync done, and how long did it take? Then **Settings**, **Server**: note the response time. It says how much the copy should hold (D106).
7. Walk Home, a library, a letter, a filter, a film, a series, a person, a collection and back. Is it always clear where the focus is? Hold each arrow down in the largest library. Do the posters keep up, and does it stop when you let go?
8. Hold OK on a card, and press the menu key if the remote has one. Mark something as played and put something on My list. Does the second device show it?
9. Search with the TV's own keyboard, then from a phone's remote app.
10. Press the TV's home button, wait ten minutes, and come back. Turn the TV off and on.
11. Stop the server. Home still draws and says that the server is away. Start it, and choose **Try again**. Then kill the server with `kill -9`, start it, and look whether the library is complete after the next sync.
12. Turn on TalkBack, and do steps 7 and 9 once more without looking.

**4. A file the TV decodes**

13. Play an H.264 film. Is there a picture, and sound? **More**, **Show playback stats**: is the decoder the chip's, and how many frames are dropped after ten minutes?
14. The same with HEVC in ten bits, AV1, and a file in 4K. Is 4K sharp?
15. Pause, jump by ten seconds, hold an arrow on the bar, change the audio track and the subtitles. Are sound and picture together after each?
16. Subtitles: styled ones with their own fonts, plain ones, pictures (PGS), and a language that Figtree has no letters for, such as Japanese or Arabic.
17. Leave in the middle and choose **Resume**. Leave within a second of choosing it. Is the place kept both times, and does the second device show it?
18. Let an episode end: is the next one offered at the credits, and does it start on the same tracks? Pick other tracks in one season of a series whose next season has a choice of its own: does that one keep it? Does a file with a commentary start on the film's own sound? Play ten in a row. Does the app get slower, or close?
19. During a film: the home button and back, another app that plays sound, headphones taken out, the TV switched off.
20. Twenty starts of such files. Then, as an admin, open **Playback** in the web interface and take the middle of the times of those twenty rows: it is to be within 0.5 s. The median at the top is of everything that was played today. Open one of the rows: does **Frames dropped** say what the TV's own figure said? No log times an audio switch: film the screen with a phone, and count from the press to the new sound. It is to be within 0.1 s.

**5. A file it does not**

21. **Settings**, **Playback**: are the formats that the TV decodes itself the ones switched on?
22. Play a file of a format that is switched off. The first picture is to come within 1.5 s, and within 0.5 s after a second on its button; **Playback** says which starts were cold and which warm. Jump, and change the audio: within 1.5 s.
23. The same with a file that has tens of megabytes of fonts.
24. Switch that format on and play the file again. Does the TV keep up? Look at the dropped frames. Switch it off again: the next steps need the server to convert.
25. Pause for ten minutes, and go on.
26. Kill ffmpeg on the server while it plays. It is to go on from the same place once. Kill it again within half a minute: the app is to say so, and is not to start the next episode. After half a minute of playing it may go on once more.
27. Start the server with `RUNNEL_TRANSCODE_SLOTS=1`, and play something on a second device that the server converts for it. The TV is to say who is watching and where, and to offer the file as it is. Take the setting away again.
28. A video in HDR10, one in HLG and one in Dolby Vision: are the colours right? A video that the server will not convert is to say so.

**6. Around the app**

29. The TV's own home screen: is there an entry for what was watched, with its picture? Does it start with the app closed? Take one out of the row. Switch person, and look again.
30. Two TVs, or a TV and a phone, at once, as two people. Does each see only their own?
31. Put back an older copy of the server's database, and open the app. Is its library what the server's is?
32. Put Runnel behind a proxy with `https`, and do steps 3, 13 and 22 through it.

**7. The release build**

33. Take `runnel-tv.apk` from a release ([Releases](#releases)). Uninstall the debug build, which has another key, and with it everything it kept. Install this one and go through steps 3, 9, 13, 16, 22 and 29 once more. It does not show mpv's version; a picture in step 13 says as much. A fault that only shrinking makes shows here.

Each criterion is met when its steps are: 1 by parts 2 to 4, 2 by step 20, 3 by 22, 4 by 17, 5 by 11, 6 by 21 to 24, 7 by 2, 8 by 26, 9 by 27, 10 by 23, 11 by 11, 30 and 31, 12 by 17 and 20, and 13 by 18. Criterion 14 is met. Stage 6 is done when all fourteen are, and the checks of section 7a that the server still owes have run (D70, D104). Then `01-roadmap.md` and `00-start-here.md` say so.

## Debugging and comparing the screens

Debug builds also show the loaded mpv version in Settings, under About. Check the library loads there on a TV. The component gallery stays in debug sources for the rendering and remote tests. Release builds include neither the gallery nor the version probe.

At xhdpi one dp is two pixels. Content starts 48 dp from either side and 27 dp from the top and bottom. Focused buttons and list items use the focus fill and contrasting text and icons without moving. The field gets a 4 dp border, and OK starts editing. The dialog starts on Cancel.

The three Figtree files are static instances at weights 400, 500 and 600 of [Google Fonts' variable TTF](https://github.com/google/fonts/tree/main/ofl/figtree). Its OFL travels with the APK. Times and codes use the font's tabular figures.

For an intentional change run `RECORD_GALLERY=1 ./gradlew :tv:testDebugUnitTest --rerun` and review the changes in `tv/src/testDebug/screenshots/`. A normal run compares the pixels and leaves its own images in `tv/build/screenshots/`. The tests render the composable with sample data and skip the native probe.
