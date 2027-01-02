# Clients and design brief

Runnel has its own official clients. This document says which, in what order, and what a designer needs to know to design them. It is the starting point for the design chats (`08-decisions.md`, D26). Read `00-start-here.md` and `09-brand.md` first.

Nothing here describes a particular household's setup, so it can be published as it is.

**State, 20 November 2026.** The designs exist under `design/`. They were reviewed (`11-design-review.md`) and accepted with fixes (D29). Section 4 says what the server gives now, after the designs' asks were folded into `04-api.md`. The questions of section 7 are answered. What each client is built with is decided (D41 to D44), and so is how a browser is fed (D39, D40).

## 1. The clients

| Client | Runs on | Input | Role | Built in |
|---|---|---|---|---|
| Web interface | Any browser. Served by the server itself. | Pointer, touch, keyboard | Setup and administration. Browsing. Playback in the browser. | Stage 5, and stage 7 for the player |
| TV app | Android TV and Google TV devices | A remote: D-pad, OK, Back | Where most watching happens. | Stage 6 |
| Desktop app | Linux, then Windows and macOS | Pointer and keyboard | The best playback on a computer: every format, instant track switching. | Stage 8 |
| Phone and tablet app | Android, then iOS | Touch | Watching around the house, and away from it wherever the device can reach the server (D32). | Stage 9 |

**Design order:** the design system, the web interface and the TV app first. The phone, tablet and desktop designs follow from the same system and can wait.

## 2. Two kinds of player

A designer needs to know this because it changes what a screen can promise.

| | Apps (TV, phone, tablet, desktop) | Web player |
|---|---|---|
| Player | mpv, inside the app | The browser's own video element |
| What it plays | Every file in the library, as it is on disk | What the browser can decode. The server repackages the stream, and re-encodes the video when it must. |
| Audio or subtitle switch | Instant, when the file is played as it is. About a second when the video is being re-encoded. | A fraction of a second. Only the audio stream is replaced, and the picture keeps playing. |
| Seek | Instant inside the file | About a second for a long jump |
| Subtitles | Drawn by mpv, styled as the file says | Drawn by the page, styled as the file says. Picture subtitles are not shown in version 1. |

So every player screen needs a short "switching" state that is not a spinner on black: the last frame held, the control that was used still visible.

How a browser is fed: two MP4 streams made on request, video and audio, which the page plays, with the video copied whenever the browser can decode it (D39). `05-playback.md`, section 13.

## 3. What Runnel should feel like

These come from how the server is built. A design that fights them cannot be made fast.

1. **Screens draw from a local copy.** Every app keeps the library on the device and asks the server only for what changed. Home, a library and a detail page appear at once, with no spinner for anything already known. The first sync after sign-in is the one place a progress screen belongs: its first page says how many items the copy will hold (`total`, `04-api.md`, section 5), so the screen can count them. The copy holds what a grid sorts by, each card's `sort_title`, and a season's order, its episodes' numbers and, for an episode without one, its `episode_order` (section 2.1 there), so a list drawn from the copy is in the server's order. The web interface keeps no copy: it asks the server for each page, which measured as fast, and a browser on a plain-HTTP address cannot open a page while the server is away (D58).

   **A local copy belongs to one instance id and one person, and is of one epoch of the server's change feed. It is built again when the instance id or the person is another, and when the feed says so** (D60, D73; `04-api.md`, sections 3.1 and 5). The instance id says which server, and the person whose watch state, list and track choices are in the copy. The epoch says which run of the server the copy last synced with: every start of the server makes a new one, and the server knows which of the epochs before it its sequence carries on from. So every app:
   - keeps the three with its copy, and never reads a copy made for one server or person as a copy for another: an app that two people use, or that knows two servers, keeps a copy for each or builds its copy again at each change;
   - takes the `instance_id` and the `epoch` from each page of `/changes` as it applies it, in the same write as the page's rows, and sends that `epoch` with every `since` above 0;
   - on a page with `reset` true, drops the copy and builds it again from `since=0`, with the first sync's progress screen if it takes long enough to need one. It does not try to keep the rows that look the same: the database may have gone back, and only a copy made from 0 says what it holds. It does the same when a page or `GET /server` gives another `instance_id`;
   - on a page that is not a `reset` and carries another `epoch` than the copy's, applies the page and keeps the new epoch. The server was restarted cleanly, and the copy carries on. This happens at every update of the server, so it is the ordinary case, and an app that dropped its copy for it would fetch the whole library after every restart;
   - drops with the copy everything else it kept by id, the details it fetched among it, and sends nothing it had still to send that names an id of the old copy. Its images stay: an image's key is made from where the image came from, never from an id;
   - treats the epoch as text that is equal or not, and reads nothing from it.

   **An app sends what names an id without looking at the epoch first** (D92; `04-api.md`, section 3.1). The server never gives an id again, also after a copy of its database was put back: a progress report, a played mark, a change to My list, a `prepare` or a request for a file that was held back, or comes from a screen left open, as one on a TV is for hours, lands on what the id named, or is answered `404`. On a `404` for something the app shows, it syncs.

   A feed that starts again is not an error and needs no word to the person: the server was stopped uncleanly, or an admin put a copy of its database back (`03-data-model.md`, sections 4 and 7). It costs one full sync, which for 20,000 generated items was 3.8 MiB (D58), and is 5.6 MiB, 0.37 MiB gzipped, since cards carry what Play starts with (`03-data-model.md`, section 4). An app that keeps its place on a screen by id checks that the item is still there after the sync.
2. **Artwork arrives into a prepared space.** For every image the server supplies its aspect ratio and a placeholder colour. Nothing jumps when an image loads.
3. **Focus is a signal.** When an item has rested in focus for about half a second, the app tells the server to get ready to play it. The card's `play` names the file Play starts with, and its codec, profile, bit depth and HDR, so the app decides from the card whether the device plays it as it is, and warms it up, without waiting for the detail (`04-api.md`, sections 2.1, 7.1 and 7.5). Do not hang anything heavy on focus: no trailers that start by themselves, no moving backdrops.
4. **Play is one press.** A detail page has one main action. It resumes where the person left off, or plays the next unwatched episode, or starts from the beginning, and says which. A position is in the file it was saved from, the state's `file_id`: a resume plays that file, which may be another version or part than the card's `play`, and the detail lists it. A position at or past that file's end, as a file replaced by a shorter one can leave, starts the file from the beginning: the server refuses a transcode that would start there (`04-api.md`, section 7.3).
5. **The player gets out of the way.** The audio and subtitle choice is remembered for each season and its series, over a default for each library and one for everything (D110). The next episode starts on the same tracks.
   A language does not say which track, since a dual-audio release has two English subtitle tracks, and often an audio track in stereo beside one in 5.1. So a choice also holds what the chosen tracks looked like (`04-api.md`, section 7.8), and the app starts the next episode on a track by this rule, which is the same in every client, from the detail's `prefs` and `prefs_fallback` and the file's `audio` and `subtitles`. The first part says which track one choice names, and the second which choice is used. An app looks only at the tracks it can play: one that cannot draw picture subtitles leaves them out before it applies the rule.

   **Which track a choice names:**
   - **Language first.** The tracks whose `lang` is the choice's `audio_lang`, or `sub_lang`, are the ones that are looked at. A track of a file beside the video is looked at the same way. When none is in the language, the choice names nothing in this file, and the next level is asked (below).
   - **A track that names no language** (D94) has a `lang` that is null or `und`, and the two are one. A choice whose language is null or `und` was made of such a track when it records what the track looked like, `audio_title` or `audio_channels` for audio, `sub_title` or `sub_forced` for subtitles, and the tracks that name no language are then the ones looked at, by the same steps. A choice with no language and nothing recorded names no track, as a person's defaults that set no language do; one of `und` still looks at them.
   - **A commentary is never picked by default.** A track with `comment` true is left out of what is looked at, and the person picks one in the player. The app does not store that pick: a choice it could never apply says nothing about the next episode.
   - **Then the title.** Among what is left, the tracks whose `title` is the choice's `audio_title` or `sub_title`, ignoring case and the spaces around it. When none is, the ones with the most words in common with it, a word being a run of letters and digits. When there are none in common either, nothing is dropped for the title: a choice that named "Signs & Songs" and finds "Full" and "Dialogue" does not guess.
   - **Then the channels, for audio, and the forced flag, for subtitles.** The tracks with the choice's `audio_channels`, or with `forced` equal to `sub_forced`. Where the choice has no `sub_forced`, the tracks that are not forced, or the ones that are when `sub_mode` is `forced`: a forced track holds the lines in another language only, which is not what "English subtitles" means. When none of them fits, nothing is dropped.
   - **Then the first of what is left, in the file's order.**
   - **A choice made of languages alone**, from a server without `track_flags` or from before it, goes through the same steps, and the steps of the title and the channels drop nothing: the first track in the language that is not a commentary, and for subtitles not a forced one.
   - What `sub_mode` says about whether subtitles are shown at all is not changed: this is only which track.

   **Which choice is used** (D110; feature name `prefs_levels`, `04-api.md`, section 3.1). There are four levels, the most specific first: the **season**, the **series**, the person's default for the **library**, and their **general** default. The detail's `prefs` is the most specific that is there, and `prefs_fallback` the others, in order; a server without the name sends `prefs` alone, which is then the only level. A film and a home video have the last two. Audio and subtitles are resolved separately, the audio first.
   - **Audio.** The first level whose choice names a track of the file, by the steps above. When none does, the file's default audio track: the first with `default` true that is not a commentary, else the first that is not a commentary, else the first.
   - **Subtitles.** Down the levels, each is asked by its `sub_mode`, and the first that answers ends it:
     1. `off`: none. An app takes a `sub_mode` it does not know for `off`.
     2. `forced`, with a `sub_lang` (`und` is one: that of the tracks that name none): when the file has a subtitle track in that language that is not a commentary, the one that the choice names among the forced ones, or none when none of them is forced. When it has no track in the language, the next level is asked.
     3. `forced`, with no `sub_lang`: the language is that of the audio track that plays, and this level always answers: the forced track in it that the choice names, or none. When the audio names no language, a forced track that names none, else the first forced track with `default` true that is not a commentary, else none.
     4. `on` and `auto`, when the choice has no `sub_lang` and no `sub_title` or `sub_forced`: it names no track, and the level is skipped.
     5. `auto`, when the audio that plays is in the person's audio language: none. That language is the one of the first level, from this one down, whose choice names an audio track, or when none does, of the first of all levels whose choice does. When that choice's language is null or `und`, or no level names one, the audio is in it when it is the file's default audio track. Against a language, an audio track that names none is taken to be in it. With no audio at all: none.
     6. `on`, and `auto` otherwise: the track that the choice names. When the file has none in the language, the next level is asked.
   - **When no level answers**, the most specific level that was not skipped decides, and when all were skipped the general default does: for `forced` there are none, and otherwise the file's default subtitle track is shown: the first with `default` true that is not a commentary, else the first that is neither forced nor a commentary, else none. An `auto` general default that was skipped is judged by step 5 first, with the audio language of the first of all levels that names one: a person who picks another audio track gets no subtitles for it.
   - With one level alone this is the rule as it was before there were more, but for one thing: forced only with no language, where the audio's is `und`, now looks at the forced tracks as it does where the audio has none.

   **What a pick stores.** The whole choice, with `PUT /items/{season_id}/prefs`, the episode's `season_id` (`04-api.md`, section 7.8): the half that was picked from the track, and the other half as `prefs` has it. Forced only, picked as such, keeps the `sub_lang` that `prefs` has when the file has a subtitle track in it, and is stored with null otherwise, which is the language of the audio. So the pick shows at once what the next start of that file will. The server saves it for the season and as the series' choice, or for the specials alone. To a server without `prefs_levels` an app sends the series' id. A pick in a film or a home video is not stored.

   **A local copy** holds a season's, a series' and a library's choice from `season_prefs`, `prefs` and `library_prefs` of `/changes`, and the general default from `GET /auth/me/prefs` (`04-api.md`, sections 5 and 7.8). A copy made by an app that did not read the two new arrays lacks the rows it was sent then: the app that starts to read them builds its copy again once, or takes every choice from `GET /auth/me/prefs`.

   **The cases are in `internal/api/testdata/track_choice.json`,** for the first part as `cases` and for the second as `levels`, and every app's own tests read that file. The web player, the TV app (`TrackChoiceTest`; `19-tv-app.md`) and a test of the server (`TestTrackChoiceCases`) hold to it, each with code of its own. Another test of the server (`TestNextEpisodeStartsOnTheChosenTrack`) holds that it sends what the rule needs, for a real file with two English subtitle tracks. Not tested on a TV.
6. **States are honest.** A file whose disk is away says so and cannot be played. An item without metadata yet shows the title from its file name and a plain tile. A server that cannot be reached leaves the app browsable from its local copy, and says the server is away.
7. **Technical detail stays out of the way and within reach.** Whether a file is played as it is or re-encoded, which decoder, dropped frames, start time: all of it in a stats overlay, none of it in the normal interface.
8. **Calm and light.** The brand is an island and a small stream. Two colourways, Lagoon and Paper. The cheapest TV sticks have weak graphics chips: no full-screen blur, no parallax, no layers of animation.
9. **A server and an app are rarely the same age.** An app put on a TV by hand is the client people update least (D61; `04-api.md`, sections 1 and 3.1). So every client:
   - sends `X-Runnel-Client: <app>/<version> (<platform>)` on every request it can put a header on, as `runnel-androidtv/1.0.0 (android-tv)`;
   - takes a value it does not know in a list of the API, such as an item's `type`, a library's `kind`, a codec's name or an error's code, as `other`: it shows the item plainly, or leaves the row out, and goes on. It never fails a page or a sync on one, and a decoder is set up for that from the first line of it, not after the first failure;
   - ignores a field it does not know, and reads an error whose code it does not know by its status and its message;
   - on `400` with the code `client_too_old` says that the app must be updated, and stops calling: the answer carries the version that is needed. It may read `api.min_client` from `GET /server` first and say so before any other call;
   - is built against an `api.revision`, and when a server answers a lower one says that the server needs updating, and does not call what that server may not have; before it uses an addition, it checks that the addition's name is in `api.features`;
   - builds its copy again once `api.revision` has passed the number its copy was built from, if it needs a field that an older server did not stamp on every row;
   - on `404` with the code `no_route` takes the call as one this server does not have, and not as an item that is gone.
10. **An early end is not the end.** A transcoded stream that stops anywhere but the file's end ends with its connection reset, never as a clean end: ffmpeg failed, the server stopped, an admin stopped the session (`04-api.md`, section 7.3). The app asks once more, from the position it reached, and says the stream failed if that fails too. It never marks the item played or starts the next episode for it. A player may report a reset as the end of its input: in mpv 0.37's source an error reading its input ends the stream as its end does, and ffmpeg's HTTP client, which mpv reads through, does not reconnect to a stream that cannot seek, as this one cannot. So the app also takes an end that comes more than a few seconds before `files[].duration_ms` for an early one, whatever the player says. How mpv and ExoPlayer report the reset has not been run. A stream ends this way too when its player has been paused for over a minute and someone else asked for the slot (D63): the app asks again when the person resumes, and may then be told that someone else is watching (item 11).
11. **Someone else is watching.** A transcode refused with `503 busy` says why (`reason`), and who holds each slot and on which device, and never what plays (`04-api.md`, section 7.3). With no number set the server runs as many transcodes as the machine keeps up with (D76). So the app:
   - for `starting`, another playback that started less than 10 seconds before, asks once more by itself after `Retry-After`, and shows nothing unless that is refused too. Every start counts, a seek or a change of track on another device among them, so that one try can be refused for `starting` again: the app then says so as below, and does not ask again by itself;
   - says who is watching and where, as "Noor is watching on Bedroom TV", from `holders`; with none listed, that the server is busy converting another video; for `memory`, `behind` or `cpu`, that the server has no room to convert another video now, with who is watching;
   - offers to play the file as it is, without converting it, where the device can decode it in software, which a TV does not do by default (D37; `00-start-here.md`, section 6), and says that it may not play smoothly;
   - offers to try again, and never asks again by itself beyond that one try for `starting`, in silence or in a loop: the slot is freed when the other stream ends, or once that player has been paused a minute and someone asks. A holder whose `stalled_ms` is near 60,000 is a paused player that the next try will take the slot from, and the app may say that it is paused;
   - treats a `503 busy` to a `prepare` as nothing to show: a warm-up is a guess, and the person has not pressed Play. So is a `429` to a `prepare`, which a device gets when it asked for a transcode's warm-up less than 3 seconds before (`04-api.md`, section 7.5): the app does not ask again for that item, and Play works without a warm-up.
12. **Progress is reported in order** (D64; `04-api.md`, section 7.6). The server judges a playback by its reports, and a report that clears or overwrites a position cannot be taken back. So every client:
   - reports nothing before its player has made its first seek to the place it resumes from. A player just opened is at 0, and a report there clears the position that was saved;
   - gives every report of a playback its number, `seq`, from 1, the stop included, and a report sent again after a failure keeps its number. The server takes no report older than the newest it has, so a report that arrives late changes nothing;
   - sends `stats` again with its `stopped` report, with the frames dropped over the whole playback. The playback log keeps them, and they are the figure from real use that D37's switch needs;
   - reports a seek at once, and the server writes it at once;
   - keeps reporting every 10 seconds while it plays. A session that sends nothing for five minutes is closed by the server as if it had stopped at its last report, so a stop the app could not send, as when the system killed it, is not lost; and its next report opens the session again.
13. **A file's fonts are fetched once.** Styled subtitles come with their fonts attached to the file, sometimes tens of megabytes of them, and a transcode with fonts sends every one ahead of its first frame, again at each seek outside the buffer and each change of audio track (`05-playback.md`, section 10). So an app that transcodes (D67):
   - fetches the fonts of a file when its detail page opens, each attachment of `files[].attachments` from `GET /files/{id}/attachments/{idx}`, before Play is pressed. The address carries the file's `fingerprint`, so what was fetched is kept for that file for as long as the fingerprint is the same, and a replaced file has new addresses (`04-api.md`, section 7.9);
   - gives them to its player, and asks for every transcode of the file with `fonts=false`, a warm-up's `prepare` among them, since a warm-up never carries fonts (`04-api.md`, section 7.5);
   - asks with `fonts=true` until the fonts have arrived, and when a `503 busy` to them says that the server is starting a playback, it asks again later, as `Retry-After` says, and never in a loop;
   - keeps them by file, not by font: a font cache shared between files, keyed by a font's hash, is for later (stage 10). The TV app gives mpv a folder for each file, by `sub-fonts-dir`, which takes effect with the next file that is opened. That the fonts are drawn is untested.
14. **A token stays out of addresses, and a paired device browses and plays.** An address is written down where a header is not, as in a proxy's log, so the server takes a device's token in the header only, and a token has a scope (D62; `04-api.md`, sections 1, 3.2 and 3.5). So the app:
   - gives its player the token as a header where the player takes one, and puts nothing in the address. Which of the apps' players take a header is found out when each app is built: untested;
   - where a player cannot send a header, asks for a media token (`POST /auth/media-token`) and puts that in the address as `t`. It keeps it in memory only, and asks for another before its twelve hours end, or when a media call answers `401`, and opens the address again;
   - reads its own token's `scope` at sign-in. A paired device holds a `playback` token: it offers nothing of administration, and takes `403` with the code `playback_only` as "sign in with a password to do this", not as an error of the server. In its list of the person's devices it offers to sign out itself and the other `playback` devices, and not a `full` one;
   - when it approves another device's code, asks for a `full` token only where the person turned that on, and offers the choice only from a `full` token of its own.
15. **A mark keeps what Undo needs, and a retry carries a key** (D75). A mark that asks for `?return=previous` is answered with the states it replaced and a `seq`. The app keeps both while its Undo is on screen, and sends them back as `states` and `if_seq` of `PUT /items/state`, which leaves an item that another device wrote to since and says which; the app tells the person that some were left. A mark that the app may send again, because its answer was lost, carries an `Idempotency-Key`, a new one for each mark and the same for each retry of it, so that the retry gets the first answer, with its `previous` (`04-api.md`, section 7.7). An episode's card names its season (`season_id`), so a local copy finds a season's episodes and an episode's season from its cards (`04-api.md`, section 2.1).
16. **Which codec to ask for** (D77). The server makes up to four codecs, and a client says nothing to it of what its device decodes: it asks for one by `v` (`04-api.md`, section 7.3), from `transcode.video` of `GET /server`, and from that list alone. A transcode is the second choice: a client plays the file as it is whenever its device can decode it (`05-playback.md`, section 2, rule 1; `04-api.md`, section 7.1), and asks for a transcode only when it cannot, so the choice below is for a file it cannot play as it is, and a server that makes more codecs does not make a client ask for a transcode sooner. The one exception is the setting below. So every client that asks for a transcode:
   - keeps its own order of the codecs it decodes on this device, best first, and asks for the first that the server lists. The server's list is in no order of preference. The order is the client's to make, and it has to come from what the device decodes in hardware, which differs by device, and for what it decodes only in software from the decoding test of `00-start-here.md`, section 6. The TV app asks Android's list of decoders for those that are hardware, and their profiles and sizes (`19-tv-app.md`): untested on a TV;
   - asks for `depth=8` when its device decodes the codec only at 8 bits, and leaves `depth` out otherwise, so that a 10-bit source stays 10-bit where the server can (H.264 is 8-bit only). A codec in `transcode.depth10` is one the server encodes at 10 bits;
   - asks for H.264 at 8 bits where it knows nothing better, as the web player does (`04-api.md`, section 7.9), and where the server lists it;
   - does not ask for a codec that is not listed, and on `409 unsupported` reads `supported` and asks again once for another it decodes, as it does for any codec. A `409` with `max_h` in its body is about the size, not the codec: the client asks again for the same codec with that `max_h`. One with `"reason": "dolby_vision"` is about the file (D117): no other codec is asked for, and the client plays the file as it is where its player can show it, or says that it cannot be played here;
   - takes a codec it does not know in the list as `other` and leaves it out of its choice (rule 9).

   **A codec that is always asked for.** A client may have a setting that always converts to one codec, which the person turns on and which is off until then. With it on, the client:
   - asks for that codec for every file, whether its device could play the file as it is or not, and does not use its own order of codecs. It still asks for `depth=8` where its device decodes the codec only at 8 bits;
   - plays the file as it is when its video is already in that codec at a depth the device decodes: converting a file to its own codec would only lose quality and use the server's processors;
   - does not ask for the codec when the server does not list it, whether it has no encoder for it or the check found none working, and on `409 unsupported` takes it as not listed. It then plays as it would with the setting off, and tells the person once that this server cannot convert to it;
   - on `503 busy` for such a request does as rule 11 says, which offers to play the file as it is where the device can decode it.

   The server does not see the setting: it gets a transcode request like any other, and does not choose between codecs (`05-playback.md`, section 2, rule 2). Untested: no client has the setting yet.

   What a server's software encoders can keep up with is not told: VP9 and AV1 in software take more of the processors than H.264 does, and a stream that cannot keep up with real time is `behind` (`04-api.md`, section 7.3). A client may ask for a smaller picture (`max_h`) where its screen is small. The web player makes the same choice for `video.mp4`, from what `MediaSource.isTypeSupported` says (`04-api.md`, section 7.9).

## 4. What the server gives a client

All of it is in `04-api.md`. In a designer's terms:

**To show**

- Libraries, each of films, of shows, of both (a mixed library), or of home videos, with the kinds of video each holds (codec and bit depth, and how many files of each), for a page of playback settings.
- A card for every film, series, season, episode and home video: title, year, runtime, overview, genres, a rating, an age rating, artwork (poster, backdrop, episode thumbnail, logo; a frame of a home video), how far the person has watched, whether it is played, whether it is on their list, and whether its file is there. All of that is in the device's local copy, so it draws at once.
- For a series: number of episodes, number unwatched, number of seasons, and the episode to resume.
- A home-videos library by its folders, such as `2019/Summer`, with the videos in each.
- A detail page, fetched when it opens and kept: cast and crew, the collection a film belongs to, the episode before and after.
- Collections: films that belong together, shown when a library holds two or more of them.
- People: a photo, what they are known for, and the films and series on the server that credit them.
- For each file: resolution, HDR or not, every audio track with its language and channels, every subtitle track with its language, chapters with their times, and other versions of the same film.
- Home rows: Continue watching, Next up, Recently added (new episodes folded into their series), My list. The TV has a large-card row of up to eight server-chosen picks before them (D108); the web has a row of three, with a shuffle button (D103, D127).
- Search, by any part of a title, and a list of genres, for one library or for all.
- The server's name, and whether a library folder is away.

**To do**

- Sign in with a pairing code, or a name and password. Approve another device's code, after seeing which device is asking.
- Play, resume, seek, switch tracks, go to the next episode.
- Mark played or unplayed: an episode, a season, a whole series, a collection, or several items at once. Undo it.
- Put a film, a series or a home video on My list, and take it off.
- Set preferred audio and subtitle languages, for everything, for one library, or by picking tracks in a season or a series. Reset a library's, a series' or a season's choice.
- See one's own signed-in devices, sign one out, change one's password.

**To administer** (web interface only)

- The first run, started with the setup code from the server's log (D35).
- The server's name and the metadata key.
- Libraries and the folders they scan, chosen in a browser of the server's folders. Scans and other background work, with their progress and results.
- People and their devices. Devices waiting with a pairing code, and approving one.
- A review list of items the server could not match with confidence, each with why, candidates to pick from, and a manual search. Leaving an item unmatched. A preview of how a series' files will map.
- A one-time import from Jellyfin, with a dry-run report before anything is written.
- What the server can encode. Playbacks in progress. A log of how long playbacks took to start.

**Not there in version 1.** Trailers, playlists, favourites, personal ratings, recommendations, parental controls, downloads for offline viewing, casting to another device, music, live TV. (Cast and crew, collections and a watchlist were on this list. They are in version 1 now: D33. A Jellyfin user's favourites go onto My list when Jellyfin is imported, D115, and are not favourites here. Choosing which whole libraries a person sees is in too — D99 — and is not parental controls, which stay out: no age-rating or single-title limits, and no PIN on switching person.) Do not design for these as if they exist. If a design needs one, it goes in the list of asks (section 8), and it is decided before it is drawn in detail.

## 5. Screens

**Every client that browses**

1. **Sign in.** Find a server on the network or type its address. Show a pairing code and a QR code, and wait for approval. Name and password as the other way.
2. **Home.** Continue watching, Next up, Recently added, and a way into each library.
3. **Library.** Thousands of posters. Sort by title, date added, release date or rating. Filter by genre and by unwatched. A way to jump through the alphabet.
4. **Search.**
5. **Film.** The main action, overview, facts about the file, other versions.
6. **Series.** The main action, seasons, episodes with their progress, mark as played.
7. **Player.** Transport and seek with chapter marks. Audio and subtitle pickers. A prompt for the next episode near the end. The switching state. The stats overlay. What an error looks like.
8. **Settings.** This device and who is signed in. Preferred languages and subtitle behaviour. What this device may play as it is, and, where an app has it, a codec to always convert to (section 3, rule 16). About, with the notice TMDB requires and the licence.
9. **The states of section 3, item 6**, and an empty library.

**Web interface, administration**

1. **First run.** Make the first user, add a library, enter the metadata key, check what the server can encode. Someone who has never seen Runnel should finish it without reading documentation.
2. **Overview.** What the server is doing now: scans, background work, who is playing what, memory.
3. **Libraries.**
4. **People and devices**, with approval of pairing codes.
5. **Review and match.**
6. **Import from Jellyfin.**
7. **Playback**: what can be encoded, limits, the playback log.
8. **About.**

**Only on some surfaces**

- **TV:** the banner on the launcher, and whether Continue watching appears on the TV's own home screen.
- **Phone and tablet:** portrait layouts, gestures in the player, picture-in-picture, controls on the lock screen, two panes on a tablet.
- **Desktop:** a window that resizes, keyboard shortcuts, hover, full screen.

## 6. Constraints

**TV**

- A remote only. Every screen is reachable and usable with D-pad, OK and Back. Focus is always visible, and where it goes next is never a surprise.
- Read from three metres. Generous type. Keep clear of the screen's edges.
- Avoid typing. Pair by code, search with as few letters as possible.
- Weak hardware: little memory, a small graphics chip. Few images on screen at once, simple motion.

**Web**

- From a 360-pixel phone to a large monitor. Usable with a keyboard alone and with a screen reader.
- Light and dark, from the two colourways.
- It is served from inside the server binary, so it must stay small. A first load in the low hundreds of kilobytes is the aim.
- On a home network it is reached over plain HTTP. A browser then gives a page no camera, no clipboard access and no service worker, so nothing in the web interface may depend on them (D45). Scanning a pairing QR code is for the apps, and for a phone's own camera, which opens the `/pair` link.

**Phone, tablet, desktop**

- Whether these follow each platform's own look or one Runnel look everywhere is a design decision (section 7). It interacts with what they are built with: one shared toolkit favours one look. Both are decided since (DS2, D43, D44).

**Everywhere**

- Contrast and text size that meet accessibility guidelines.
- Text kept in resources, never drawn into images, so it can be translated. English first.
- The mark, colours and wordmark as `09-brand.md` gives them. The design system extends the brand. It does not redraw it.

## 7. Questions the design has to settle

Each is decided with the maintainer, and the answer is recorded at the top of the design's own document.

All six were answered on 20 November 2026: DS1 to DS7 in `design/00-design-system.md`, TV1 to TV3 in `design/tv.md`, and the further decisions at the top of `web.md` and `mobile.md`.

1. **Who is watching.** One person per device, or a quick switch between people on a shared screen? The server can hold several signed-in people for one device. A picker is the client's to design.
2. **One look, or each platform's own.**
3. **How much administration the apps carry.** The proposal is none: administration lives in the web interface, and apps link to it.
4. **The TV's own home screen.** Whether Runnel puts Continue watching there.
5. **Which of the "not there" features version 1 needs after all.** Favourites or a watchlist are the likely ones.
6. **Subtitle appearance.** Which controls a person gets over size, position and style, given that styled subtitles carry their own.

## 8. What a design chat produces, and where

- `design/00-design-system.md`: colours that extend Lagoon and Paper, the type scale, spacing, shapes, focus and pressed states, motion, the components, the icons. For TV, touch and web.
- `design/web.md`, `tv.md`, `mobile.md`, `desktop.md`: the screens, what each is for, its layout, its components, its states, how one leads to another, and the names of the design files that show them.
- In each of those, a section **"Asks of the server"**: any data or action the design needs that section 4 does not list.
- Decisions made along the way, dated, at the top of the document they belong to.

Rules for design chats:

- Write under `design/` only. Leave documents 00 to 10 and `brand/` as they are.
- Put nothing in a design document about a particular household's devices or library. These documents are meant to be publishable as they are.
- Use made-up titles and artwork in mock-ups. No real posters, no real titles, no real names.

## 9. After the design

The designs come back to the engineering documents:

1. The asks of the server are weighed, and what is accepted goes into `04-api.md` and `03-data-model.md`. Done on 20 November 2026 (`11-design-review.md`, D29 to D37).
2. What the native clients are built with is decided, with research. So is the web interface's framework, and how a browser is fed. Done on 20 November 2026: D39 to D45. Two points are open: the desktop shell (O12) and the iOS app under the GPL (O13).
3. `01-roadmap.md` gets exact exit criteria for stages 5 to 9. Done for stages 5 to 7. Stages 8 and 9 have their first steps.
4. Each client gets its own engineering document.
