# Playback

How a file gets from disk to a moving picture, and how to keep that fast. This covers the server's side in full and the player settings the client needs. The numbers come from tests in the project's research notes, which are not published. They were measured with desktop mpv 0.37 and ffmpeg 6.1 on a 2-vCPU sandbox with software codecs. Since then the hardware form of section 4 has run by hand on real hardware, with VAAPI on an Intel GPU (section 12). Its figures are kept outside the repository (D28). Nothing here has run on a TV yet.

**Revised, 20 November 2026.** Every Runnel app plays with mpv (D42, D43), so the player settings of section 11 are for all of them. New: how a browser is fed (section 13, D39, D40), with its own tests. The targets are now section 14.

## 1. The paths

| Path | When | Start, measured | Audio switch, measured | State |
|---|---|---|---|---|
| **Direct play** | The device can decode the file. | 30–130 ms from a keyframe | 47 ms | Designed. Mechanism tested on desktop. |
| **Piped transcode** | The device cannot decode the video. | About 0.1 s with a fast encoder, 0.6 s with a slow one. About 0.15 s after a one-second warm-up. | 240–266 ms by restarting, 1.7 s when the encoder is slow | Designed. Software form tested. Hardware form run by hand on one GPU. |
| **Piped transcode with sidecar** | Same, once the sidecar file exists. | As above | 16–113 ms | Designed. Tested on desktop. Stage 10. |
| **In a browser** | A page plays it: two piped MP4 streams, video and audio. | Play to first frame 0.25–0.34 s with the video copied, 0.45 s re-encoded, on one machine | 65–84 ms in Chrome and Firefox, 280–300 ms in WebKitGTK | Built (stage 7). Tested in a development sandbox. Section 13. |

For comparison, the same slow encoder cut into 3-second HLS segments took 2.3 s to start.

## 2. Rules

Each rule comes from a measurement.

1. Play the original file whenever the device can decode it. The one exception is a client's own setting that always converts to a codec (`10-clients.md`, section 3, rule 16; D77).
2. The client decides. The item detail carries every fact it needs, so there is no negotiation call before playback.
3. Resume with a keyframe seek, on the server and in the player. An exact seek decodes and discards everything from the previous keyframe: 916 ms against 123 ms in the test.
4. Pipe the transcode. Do not cut it into segments: a segment is only usable when complete, so its length divided by the encode speed is dead time.
5. Re-encode video. Copy audio, subtitles and attachments. What cannot go into the stream as it is, is converted or left out (section 4.1): sound that Matroska cannot hold is encoded again, and a subtitle stream is converted to SubRip when it is MP4's timed text and left out otherwise (D84).
6. Give the muxer `-max_interleave_delta 500000` whenever a subtitle stream is copied. Without it a subtitle track with nothing to say held the first packet back by 4.9 s.
7. Never give ffmpeg an output time limit (`-t`, `-to`) together with a copied subtitle stream. It kept decoding and held every frame: 3.3 GB and 6.1 GB in two runs.
8. Do not switch tracks inside a stream that cannot seek. mpv starts the new track where its buffer ends, which was 223 s away in the test.
9. Keep the player's readahead on a piped stream to a few seconds. Unbounded, the encoder was 222 s ahead after 10 s of playback.
10. Start a transcode when its item has focus, not when Play is pressed (section 6).
11. Remember track choices on the server, per season and per series, with a default for each library and one for everything (D110), by language and by what the chosen tracks looked like (their title, and the audio's channels and the subtitle's forced flag), so the next episode starts on the right tracks even where a file has two of one language (`04-api.md`, section 7.8; `10-clients.md`, section 3).
12. Kill ffmpeg the moment the client disconnects, with SIGKILL or by closing its pipe. SIGTERM can hang: ffmpeg tries to flush into a pipe nobody reads.
13. Background work that uses the CPU or the disks does not compete with the first seconds of a playback. Probes, sidecar builds and image scaling pause while a session starts. Matching and fetching from the metadata provider go on: at the rate the provider allows they cost a transcode's start about 20 ms in 200 in the sandbox, where probes let through cost it 115 ms (D72).

## 3. Direct play

**Server.** `GET /files/{id}/raw` opens the file and hands it to the standard library's ranged file server. On Linux that copies from the page cache to the socket inside the kernel. Memory did not grow while streaming in the prototype.

- `ETag` is the file's fingerprint, so a player that reconnects resumes its range.
- No write timeout on this route. A paused player may sit on a connection for hours.
- A request for a file with `missing_since` set, or on a root marked unavailable, is `503 unavailable` without touching the disk. So is one for a file that cannot be opened, which the next scan marks missing.
- Checked in the development sandbox: `strace` showed `sendfile` carrying everything after the first 512 bytes of each response, whole files and ranges alike, through the server's middleware.

**Warm-up for direct play.** `prepare` with `mode: direct` reads the first 4 MiB and the last 1 MiB of the file and discards them. That pulls the header, the attachments and usually the index into the page cache, and spins up a sleeping disk before Play is pressed. It answers before it reads, so the request never waits for a disk to spin up.

**Player.** See section 11.

## 4. Piped transcode

One ffmpeg child per stream. Its standard output is relayed to the HTTP response as it arrives, flushed after every read.

### 4.1 The command

Built as an argument array, never as a shell string, from the request and from what the probe found in the file (`06-library-and-metadata.md`, section 3). In order:

| Part | Arguments | Why |
|---|---|---|
| Quiet | `-hide_banner -loglevel error -nostdin` | Errors only, on standard error, which the server logs. |
| Hardware input, when used | `-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate` on the first rung of the ladder (4.3), `-vaapi_device <device>` on the second | Decode on the GPU and keep frames there. These three are taken from a command that is known to work with VAAPI, and ran on real hardware as they are: ffmpeg found the render device. A device other than `/dev/dri/renderD128` is named with `-hwaccel_device`, which is untested. |
| Seek | `-ss <seconds>` and, for `seek=key`, `-noaccurate_seek` | Before `-i`, so ffmpeg seeks in the file. `-noaccurate_seek` starts output at the keyframe. The seconds count from the file's start: ffmpeg adds the file's start time to them. |
| The file's own turn set aside | `-display_rotation:<idx> 0`, when the probe found a turn | The filters make the turn, the same on every rung (below). |
| Input | `-i <path>` | |
| Streams | `-map 0:<idx>` for the video, then `-map 0:<idx>?` for each audio stream kept, then the same for each subtitle stream kept, then `-map 0:t?`, as asked | The video is the probe's first video stream, which is never a cover's picture (below). Audio and subtitles are mapped one by one, by codec (below). One audio stream asked for by its index is `-map 0:<idx>`, and none is no `-map`. Where the probe found no audio, all is `-map 0:a?`. The `?` keeps a file without attachments from failing, and keeps a stream that is gone, from a file replaced since its probe, from failing the start: without it ffmpeg stops at once on a file with no audio [checked with ffmpeg 6.1]. |
| Copy by default | `-c copy` | Everything is copied unless overridden. |
| Sound encoded again | `-c:a:<n> flac`, or `-c:a:<n> aac -b:a:<n> <rate>`, for each audio stream that is not copied, `<n>` its place among the audio streams kept | Below. |
| Subtitles converted | `-c:s:<n> srt` for each `mov_text` stream, `<n>` its place among the subtitle streams kept | Below. |
| Video filters and encoder | See 4.2 | Overrides the copy for video. Deinterlacing, then the turn, then the scale, in one `-vf`. |
| Timestamps | `-copyts -start_at_zero` | Output keeps the file's own timestamps less its start time, so that the player's position is the real one, counted from the file's start (below). |
| Interleaving | `-max_interleave_delta 500000` | Rule 6. |
| Output | `-f matroska -flush_packets 1 pipe:1` | Every packet leaves ffmpeg as soon as it is muxed. |

The software form of this command, for a Matroska file whose video is stream 0, with an AC-3 track at stream 1 and an ASS track at stream 3, as the package's tests expect it:

```
ffmpeg -hide_banner -loglevel error -nostdin \
  -ss 65 -noaccurate_seek -i INPUT.mkv \
  -map 0:0 -map 0:1? -map 0:3? -map 0:t? \
  -c copy -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p \
  -copyts -start_at_zero -max_interleave_delta 500000 \
  -f matroska -flush_packets 1 pipe:1
```

What phones, cameras, broadcasts and taggers write needs four things more of it. Each was run with ffmpeg 6.1.1 and 8.0.1 in a development sandbox on 5 December 2026, on generated files, as the server's tests do (`internal/api/shapes_test.go`): a phone's video, a broadcast's interlaced recording, a camera's MP4 that starts 10 s in with its lines as timed text and as TTML, and an MP4 whose cover is its first stream. The GPU's filters are built from ffmpeg's documentation and source, and are untested (section 12, item 11).

**The video stream the probe chose.** The probe skips a cover's picture, a video stream marked as attached, and the command maps the probe's first video stream by its index. ffmpeg's own first video stream, `0:v:0`, can be the cover: an MP4 whose tags come before its tracks, as some taggers write them, has its cover as stream 0, and `0:v:0` gave a stream of one frame of the cover. ffmpeg's own MP4 muxer writes the tags after the tracks.

**Sound by codec** (D84). One audio stream that the muxer cannot write stops the whole transcode, as a subtitle stream does, so each is mapped by its codec:

- **Copied**: AAC, AAC in LATM, AC-3, E-AC-3, DTS, TrueHD, MLP, FLAC, ALAC, Opus, Vorbis, MPEG layers 1 to 3, the PCM that Matroska has a name for, and the other codecs its muxer names (the list is in `internal/play/args.go`).
- **Encoded again as AAC**, at 96,000 bits a second for each channel (a proposal): AAC in a transport stream or a program stream. It comes without the description that Matroska's header needs, and ffmpeg stopped with `unable to determine samplerate`, also with the `aac_adtstoasc` filter. AAC of AVI and FLV copies.
- **Encoded again as FLAC**, which loses nothing: PCM that Matroska has no name for, as a Blu-ray's (`pcm_bluray`) and a DVD's (`pcm_dvd`), signed 8-bit and planar PCM, the other ADPCM, and a few codecs the muxer does not take.
- **Left out**: a codec that is not known, and every codec not listed. `files[].audio[].in_transcode` says which of a file's tracks a transcode carries (`04-api.md`, section 2.2), and the stream holds them in the order of their indexes. Asking for one that is left out is `400`.

What was run, with ffmpeg 6.1.1 in a development sandbox on 23 December 2026, on generated files, as the server's tests do (`internal/api/sounds_test.go`): AAC in a transport stream, Blu-ray PCM beside AC-3 in an M2TS, and signed 8-bit PCM in a QuickTime file each stopped the copy before its first output, and each plays now. Codecs that ffmpeg could read and not make were not tried.

**Subtitles by codec.** A stream that Matroska cannot hold stops the whole transcode: ffmpeg writes a few hundred bytes of header and exits (4.3). So each subtitle stream is mapped by its codec:

- **Copied**: SubRip, ASS, WebVTT and plain text (`text`, which Matroska keeps as SubRip), and the pictures of PGS, VobSub (`dvd_subtitle`) and DVB. Each was copied into the stream: the text tracks made from SubRip, ASS and WebVTT files, the pictures from a PGS track generated byte by byte, which ffmpeg converted to VobSub and to DVB.
- **Converted to SubRip**: MP4's timed text, `mov_text`, which Matroska cannot hold. It keeps its bold, italics and underlining as SubRip's tags (checked with both versions), and leaves the rest of its look to the player, as the person set it. Converted to ASS it would carry a look ffmpeg makes up, Arial at 16 on a 384×288 canvas.
- **Left out**: every other codec, such as TTML, which ffmpeg reads from an MP4 and which Matroska cannot hold (`Subtitle codec 94232 is not supported.`, in ffmpeg 6.1.1's words), closed captions as a stream of their own (`eia_608`), and teletext (`dvb_teletext`). Matroska's muxer also takes Blu-ray's text subtitles (`hdmv_text_subtitle`) and ARIB captions (`arib_caption`), by its source, but ffmpeg cannot make them to try: they are left out until a run shows that they copy.

`files[].subtitles[].in_transcode` says which of a file's tracks a transcode carries (`04-api.md`, section 2.2), and the stream holds them in the order of their indexes.

**A turned picture.** A phone records a landscape picture and a display matrix that turns it for showing. The probe keeps the turn, and the command makes it on every rung, ahead of any scaling, so that the stream is upright and carries no turn for a player to make:

| Turn, clockwise | Software | On the GPU |
|---|---|---|
| 90° | `transpose=clock` | `transpose_vaapi=dir=clock` |
| 180° | `hflip,vflip` | `transpose_vaapi=dir=reversal` |
| 270° | `transpose=cclock` | `transpose_vaapi=dir=cclock` |

`-display_rotation:<idx> 0`, before the input, replaces the file's matrix with one that turns nothing. Left with the file's own, ffmpeg turns the picture itself on the software rungs and takes the turn out of the stream; but it does not turn frames that are on the GPU (its source skips them: `fftools/ffmpeg_filter.c`), and with `-noautorotate`, as the first rung has, it writes the turn into the Matroska stream for the player to make. So the stream was upright or on its side by the rung that made it. Checked in software, with `-noautorotate` standing in for frames on the GPU: on its side, with the turn in the stream; and with the command, upright, with none. The software filters gave the frames of ffmpeg's own turn of the file, to the bit, for each of the three turns. `max_h` counts the height as shown, which is the coded width for a quarter turn. A turn that is not a quarter or a half, which a phone does not write, is set aside and made on no rung: the picture comes as it is coded. A matrix that only mirrors the picture, which the probe does not keep, is left to ffmpeg, as before. One that mirrors and turns it is kept as its turn alone (`06-library-and-metadata.md`, section 3), so it is turned and not mirrored, on every rung: the mirror is lost. No phone is known here to write one; untested on real files.

The GPU's filter takes the same three directions, in both builds, and turns by VA-API's own rotation (`libavfilter/vf_transpose_vaapi.c`). A driver that cannot turn fails it as it starts (`VAAPI driver doesn't support transpose`), before any output: the second rung, which turns in software, plays (4.3). That failure is remembered as the rung's, by the source's codec, profile and bit depth and the target (4.3), so files of that kind skip the first rung for those 10 minutes, upright ones too. Untested.

**An interlaced picture.** Video whose field order the probe found, `tt`, `bb`, `tb` or `bt`, is deinterlaced on every rung, first among the filters: `yadif` in software, and `deinterlace_vaapi` on the GPU. Both at their defaults, which make one picture of each frame, so the stream keeps the file's frame rate, and deinterlace every frame. A broadcast's recording, 720×576 MPEG-2 in a transport stream and H.264 in MP4 and Matroska, each frame two fields a 50th of a second apart: without the filter, ffmpeg's detector of interlacing (`idet`) found all 100 of the stream's frames interlaced, top field first, and ffprobe read the stream's field order as `tb`; with it, 96 progressive and 4 top field first, the field order `progressive`, and 100 frames at 25 a second. The same in each of the three containers. `bwdif` was not chosen: at its defaults it makes a picture of each field, 200 frames at 50 a second. On the GPU the driver chooses its best way to deinterlace, and a driver that cannot fails the first rung as it starts, as for the turn. Untested.

**A start time that is not 0.** A transport stream starts past 0, about 1.4 s as ffmpeg writes one, and a camera's cut of a longer recording may start anywhere. ffmpeg's `-ss` counts from the file's start, so with `-copyts` alone the stream of such a file said the file's start plus `start_ms`: a transport stream that starts at 1.46 s, asked for 2 s, began at 3.48 s, and a camera's MP4 that starts at 10 s, asked for 2 s exactly, at 12 s. A player that reports that position, and a client that resumes from it, were off by the start time. `-start_at_zero` takes the start time off: both began at 2.04 s, the picture at 2 s plus the 23 and 24 ms by which each file's audio starts before its picture, on the encoder's grid of a 25th of a second. Positions then count from the file's start, from 0 to its `files[].duration_ms`. A Matroska file whose AAC starts 23 ms before its picture, as ffmpeg writes one, has its times 23 ms later than before: its picture began at 0.04 s, where it began at 0. The text tracks given as files count the same way (section 10.1), so that a line meets its picture: 2.02 s as ASS and 2.024 s in the stream. A transport stream has no index, and ffmpeg's seek in one lands on the keyframe after the time asked as often as on the one before: asked for 2.5 s, with a keyframe each second, both seeks began at 3.04 s. That was so before this change too.

**Dolby Vision** (D117). Nothing here maps one dynamic range to another (`01-roadmap.md`, section 14), so a re-encode is of the picture ffmpeg decodes, which for Dolby Vision is the base layer: the metadata beside it is not applied. What that gives depends on the base layer, which the file's Dolby Vision record tells (`06-library-and-metadata.md`, section 3):

| Profile, and its base layer's compatibility | The base layer | A re-encode |
|---|---|---|
| 5; or 10 and above with a compatibility of 0, as AV1's can be | In a system of Dolby's own, IPTPQc2, which ffmpeg's source names so for profile 5 and for such a profile 10. Shown as ordinary video its colours are wrong. | Refused: `409 unsupported`, `reason` `dolby_vision` (`04-api.md`, section 7.3) |
| 8, and 10, with 1, 2 or 4; 9 | HDR10, SDR or HLG, the same as in a file without Dolby Vision | Made from it, with its transfer |
| 7 and 4 | As the record's compatibility says, with a second layer that ffmpeg's decoder leaves out | Made from the base layer |

A record of four bytes has no room for the compatibility, and ffmpeg then gives 0 too (`libavformat/dovi_isom.c`), so for the other profiles up to 9 a 0 refuses nothing. Read in ffmpeg 8.0.1's source: `libavcodec/dovi_rpuenc.c` for the profiles and what each base layer is, and `libavcodec/hevc/hevcdec.c` for the second layer. Checked with ffmpeg 6.1.1 in a development sandbox on 1 January 2027, on generated PQ files that were given a record of profile 5, 7 and 8, whose stream itself is plain HDR10: each was re-encoded without a complaint, so nothing but the record tells them apart, and each came out as PQ. ffmpeg 6.1.1 also copies the record into the Matroska stream of the re-encode (`fftools/ffmpeg_enc.c`, "Add global input side data"), which then names a Dolby Vision profile over a picture without its metadata; 8.0.1 takes such data from the frames instead, by its source. What a player makes of that is untested, and so is every real Dolby Vision file. The file as it is, and its video copied for a page, are never refused.

### 4.2 Video encoder arguments

| Request | Arguments | State |
|---|---|---|
| `v=hevc`, `depth=10`, VAAPI | `-vf scale_vaapi=format=p010 -c:v hevc_vaapi -profile:v main10 -rc_mode CQP -qp 24 -bf 0` | Ran on real hardware (section 12). |
| `v=hevc`, `depth=8`, VAAPI | `-vf scale_vaapi=format=nv12 -c:v hevc_vaapi -profile:v main -rc_mode CQP -qp 24 -bf 0` | Ran on real hardware (section 12). Jellyfin uses the same filter and encoder, with a bitrate target. |
| `v=h264`, VAAPI | `-vf scale_vaapi=format=nv12 -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0` | Untested. |
| `v=h264`, software | `-c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p` | Tested. 220 MB of memory at 1080p. |
| `v=vp9`, `depth=10` or `8`, VAAPI | `-vf scale_vaapi=format=p010` (`nv12` at 8 bits) `-c:v vp9_vaapi -rc_mode CQP -global_quality 128 -bf 0` | Untested on a GPU. Arguments read from ffmpeg's source (below). |
| `v=vp9`, software | `-c:v libvpx-vp9 -deadline realtime -cpu-used 8 -row-mt 1 -tile-columns 2 -lag-in-frames 0 -crf 32 -b:v 0 -pix_fmt yuv420p10le` (`yuv420p` at 8 bits) | Tested in a development sandbox (below). |
| `v=av1`, `depth=10` or `8`, VAAPI | `-vf scale_vaapi=format=p010` (`nv12` at 8 bits) `-c:v av1_vaapi -rc_mode CQP -global_quality 128 -bf 0` | Untested on a GPU. Arguments read from ffmpeg's source (below). |
| `v=av1`, software | `-c:v libsvtav1 -preset 12 -crf 35 -svtav1-params pred-struct=1 -pix_fmt yuv420p10le` (`yuv420p` at 8 bits), with `SVT_LOG=1` in the child's environment | Tested in a development sandbox (below). |
| `max_h` set | Add `w=-2:h=<max_h>` to `scale_vaapi`, put `scale=-2:<max_h>` before `hwupload` on the second rung, or `-vf scale=-2:<max_h>` in software. Only when the source is taller as it is shown, turned (4.1). | Software tested: a phone's 640×360 picture, turned a quarter, came out 270×480 for `max_h=480`. The hardware rungs untested. |
| An odd width or height, in software, when not scaled | `-vf crop=trunc(iw/2)*2:trunc(ih/2)*2`, for H.264 and AV1 | libx264 and SVT-AV1 take only even sizes: the odd row or column is cut off. libvpx-vp9 takes both. Checked with ffmpeg 6.1.1 on generated files. The GPU's rungs are left as they were, untested. |
| Interlaced, or turned (4.1) | Ahead of the rest of the filters: `deinterlace_vaapi`, then `transpose_vaapi=dir=<dir>`, on the first rung; `yadif`, then `transpose=<dir>` or `hflip,vflip`, on the second, before `format` and `hwupload`, and in software. | Software tested (4.1). The GPU's filters untested. |

Choices behind these:

- **Quality-based rate control.** On a home network bandwidth is not the limit, so the encoder is told a quality, not a bitrate.
- **No B-frames.** Fewer frames wait inside the encoder before the first packet leaves.
- **10-bit stays 10-bit** when the client can decode HEVC Main 10.
- **Software has H.264, VP9 and AV1, and not HEVC.** Software HEVC ran below real time in the tests. VP9 and AV1 each have an encoder with a real-time mode, and ran faster than real time at 1080p (below).

**VP9 and AV1** (D77). The same two rungs on the GPU, with the same filters as for HEVC, and a software rung of their own.

- **On the GPU,** `vp9_vaapi` and `av1_vaapi`. Read in ffmpeg 8.0.1's source (`libavcodec/vaapi_encode_vp9.c` and `vaapi_encode_av1.c`) and in the options of 6.1.1's own help: they have no `-qp`. With `-rc_mode CQP` the quality is `-global_quality`, a quantizer index from 0 to 255, and when none is given, 100 for VP9 and 25 for AV1. The index here is 128, the middle of its range, a guess. The profile follows from the pixel format (VP9 profile 0 for `nv12` and 2 for `p010`, AV1 Main for both), so no `-profile:v` is given. `-bf 0` sets `max_b_frames`, which the code shared by the GPU's encoders reads (`libavcodec/hw_base_encode.c`), so it holds for these two as for the others. Untested on a GPU: whether the encoders exist, take these arguments, and how they fail. Which GPUs have them is not known here, and the check of section 8 finds it out for each machine.
- **In software,** VP9 with libvpx-vp9 in its real-time mode at `-cpu-used 8`, tiled and row-threaded, with no look-ahead so that the first packet comes at once. AV1 with SVT-AV1 at preset 12 and its low-delay prediction structure. At preset 10 with the default structure SVT-AV1 took 0.9 to 1.3 s to the first Cluster and peaked at 770 to 1000 MiB, near the child's limit (4.4), against 0.35 s and 530 MiB with the low-delay one, at 7.0 Mbps for the same CRF where it made 4.3 (preset 10, 10-bit, two processors). SVT-AV1 prints its settings to standard error as it starts, whatever ffmpeg's `-loglevel` says, and the server reads that stream for what went wrong (4.3), so its child has `SVT_LOG=1`, which with SVT-AV1 1.7.0 left it empty; where a version ignores it, the first line the server reports for a failure is a line of settings. 10-bit VP9 needs a libvpx that reports high bit depth support: ffmpeg's wrapper takes a 10-bit pixel format only then (`libavcodec/libvpxenc.c`, in 8.0.1). Where there is none, the encode of the row at 10 bits fails and the row says what ffmpeg said; untested, since the libvpx of the sandbox has it. The CRF values are guesses from the encoders' ranges, not judged by eye (P1).

**Above 1080p, VP9 and AV1 are made on the GPU only,** unless a child may take 2,048 MB (`RUNNEL_FFMPEG_MAX_RSS_MB`). In software they take more than the default limit of 1,024 MB at 4K (4.4), and a child over the limit is killed a few seconds into the stream, every time. Measured in a development sandbox on 21 December 2026, with 4 processors, ffmpeg 6.1.1 and SVT-AV1 1.7.0, from a generated 3-second 4K 10-bit HEVC source, the child's peak resident memory, read every 50 ms: AV1 at 10 bits 1,355 MiB, above 1,024 MiB within a second, and 1,289 MiB on 2 processors; AV1 at 8 bits 990 MiB; VP9 at 10 bits 1,166 MiB; AV1 at 10 bits scaled to 1080p first, 652 MiB. VP9 at 8 bits was not measured. So a software encode of either is left out of the ladder where the picture it would make, turned and scaled, has more than 1,088 pixels on its shorter side (1080p, which some files code as 1,088 lines). With no GPU rung for it the request and its `prepare` are answered `409 unsupported` at once, with `max_h` 1080 (`04-api.md`, section 7.3); where the GPU's rungs are tried and fail, the error says that software was not. libx264 is not held back. The rule goes by the size alone, so it also holds back a picture that would have fitted, and what a machine with more processors takes is untested.
- **What was measured,** in a development sandbox on 8 December 2026 with ffmpeg 6.1.1, libvpx 1.14.0 and SVT-AV1 1.7.0: a generated 30-second 1080p film at 24 frames a second, a test pattern with noise, 10-bit AV1 at 6.9 Mbps, run with the server's own command and its output read as fast as it came, on two processors and on four (the processors the shell was held to). It is not a film, and its processors are probably faster than a home server's.

  | Encoder, depth | Speed, 2 processors | Speed, 4 processors | First Cluster | Child's peak memory |
  |---|---|---|---|---|
  | libx264 `ultrafast`, 8-bit | 3.4 × real time | 5.3 | 0.18 to 0.19 s | 215 to 254 MiB |
  | libvpx-vp9, 8-bit | 1.9 | 3.1 | 0.20 to 0.24 s | 327 to 340 MiB |
  | libvpx-vp9, 10-bit | 1.7 | 2.6 | 0.21 to 0.23 s | 368 to 381 MiB |
  | SVT-AV1, 8-bit | 1.5 | 2.4 | 0.23 to 0.27 s | 339 to 340 MiB |
  | SVT-AV1, 10-bit | 1.25 | 1.9 | 0.27 to 0.34 s | 519 to 521 MiB |

  At 480 tall (`max_h=480`) on two processors, VP9 at 10 bits ran at 3.7 times real time and AV1 at 10 bits at 3.1. Both software encoders keep up at 1080p where the processors have room, and a machine that does not keep up shows it as `behind` (4.4). The check does not time them.
- **In the stream.** Matroska holds both. Each was read back by ffprobe as VP9 profile 0 and 2 and AV1 Main, at 8 and 10 bits, and nothing was played: what mpv, ExoPlayer and a browser make of them is untested. The same sandbox's ffmpeg wrote each into a fragmented MP4, which browser delivery needs (section 13), and ffprobe read back `vp09` and `av01`.

### 4.3 The fallback ladder

For each request the server tries, in order, and moves down when a rung fails: its ffmpeg exits before its first output, or gives none within 10 seconds and is killed. The first output is the first that holds media, a Matroska Cluster, or 64 KiB of header (`04-api.md`, section 7.3): ffmpeg that cannot write the stream may write part of the header first, then exit. Nothing has been sent to the client by then, and the next rung runs in the same slot:

1. Hardware decode and hardware encode.
2. Software decode and hardware encode (`-vf format=nv12,hwupload`, or `format=p010,hwupload` for 10-bit output, in place of `scale_vaapi`). Ran on real hardware for HEVC 10-bit (section 12).
3. Software decode and software encode, for a target that has a software encoder: H.264 at 8 bits, and VP9 and AV1 at either depth (D77). A request names one codec (`04-api.md`, section 7.3), so a request for HEVC never gets H.264, and one for VP9 never gets AV1.

**What is remembered** (D63). A rung's failure is remembered for 10 minutes, by the source's codec, profile and bit depth and the target asked for, so that the next requests of that kind start on a rung that works and do not wait on one that hangs. Then it is tried again. The rule is to blame a rung only when the rung is the cause:

- **A request always has a rung.** Where memory would leave a request none, as after a request with a shorter ladder remembered what is now the only rung, the whole ladder is tried.
- **Only when a rung below it then worked**, or the request ended before it could tell. So the last rung of a ladder is never remembered, and nothing is when every rung fails: one file that fails on every rung, such as one with a stream the output cannot hold, is that file's fault, and the next file of its kind is tried from the top.
- **Not when ffmpeg could not open the file.** ffmpeg 6.1 and later say `Error opening input`, and earlier versions begin the line with the input's name; a file the server cannot see either counts too. No rung is blamed and none below is tried. The request answers `503 unavailable` when the file is not there, as a direct play does (section 3), and `500 encode_failed` with what ffmpeg said when it is there but ffmpeg cannot read it.
- **Not for memory.** A child killed for its memory before its first output fails the request without blaming its rung, since the next would hold as much. Nor is a rung blamed whose ffmpeg the system killed (SIGKILL, and not from the server), as the kernel does when memory runs out (4.4): the next rung is tried, with the memory free again.
- **Not when another transcode held what failed** (D76). A rung on the GPU that stops before its first output while another transcode is on the GPU, or was when it started, warm-ups among them, is not remembered: a GPU's encoder that takes no more sessions, or whose memory is taken, fails a start that way, and the rung would work for the next request that comes alone. Nor is a rung that gives no output in its 10 seconds while another transcode runs, or ran when it started, whatever its rung: a machine too full to give a first output in time fails a start that way. The next rung is tried, and the server logs it. A rung that stops beside streams that are not on the GPU is blamed as when it is alone, so a rung broken for a kind of source is tried once beside them, and not at every start. This holds with a number set too. The cost: a rung broken for a kind of source is tried on every request of that kind while another transcode is on the GPU, which costs the start what the rung takes to fail; and a rung that hangs for good is tried on every request while another transcode runs, which costs the start its 10 seconds.
- **A check of the encoders clears every failure** (section 8). What the check finds working is tried again at once, and what it finds not working is off the ladder anyway.

A rung that gives no output within its 10 seconds is blamed like one that stopped, whatever held it: a GPU that hangs, or a disk that is slow to wake. A disk that wakes in time for the next rung costs that kind of source its first rung for 10 minutes, which is slower but plays. When every rung failed, the request is refused with `500 encode_failed` and ffmpeg's first and last lines of error, without the addresses ffmpeg puts in them, and the server logs each rung that failed. The first line is often the cause and the last the sum, as with a file replaced since its probe by an MP4 with a subtitle stream that Matroska cannot hold, copied because the probe found SubRip there (4.1): `[matroska] Subtitle codec 94213 is not supported. … [out#0/matroska] Nothing was written into output file, because at least one of its streams received no packets.`. `GET /admin/encoders` lists what is remembered, with what ffmpeg said and until when (`04-api.md`, section 8.7).

Checked in a development sandbox with ffmpeg 6.1.1, by the package's tests: a file that is not there blames no rung, and a healthy file of the same codec, profile and bit depth then plays; a failure is tried again 10 minutes later; a file that fails on every rung leaves nothing remembered; and an ffmpeg that stalls before its first output, on an input that never answers, is killed when its time is up while the next rung plays. Hardware rungs were stood in for by a render device that is not one, which fails at once: how a real GPU fails or hangs is untested.

### 4.4 Memory and limits

| Limit | Default | Notes |
|---|---|---|
| Transcodes at once | `auto`: as many as the machine keeps up with, at most 16, a proposal to confirm on real hardware (D76) | Streams running at once, and warm-ups (`RUNNEL_TRANSCODE_SLOTS`, D76). A number from 1 to 16 is a fixed count, and the machine is not judged. With none, the first transcode is always let in, and a next one when every rule below holds. A request beyond that is `503 busy`, which says why (`reason`) and who holds each slot (`04-api.md`, section 7.3), unless something gives way: the asking device's own stream (a seek or a change of track ends it and takes its slot, also one its player has just closed that is still being stopped), or its own warm-up of the file, whatever the reason; then a warm-up, then a stalled stream, each only for `slots`, `memory` or `cpu`, which it holds. What gives way is replaced without the machine being judged again. |
| Free memory for another | One child's memory limit | `MemAvailable` in `/proc/meminfo`, read when a transcode is asked for. Below it, `memory`, for any but the first. Where the server runs under a memory limit, a container's or a unit's, what is left of that when it is less (D113, below). With no number set only. |
| Judged over | 10 s | A stream's speed, the time its writes waited on its client, its ffmpeg's processor time, and the processors' idle time, each over the last 10 seconds. A transcode that began to stream less than this ago, from its first byte, is still filling its player's buffer, and another asked for meanwhile is `starting`, with `Retry-After` the seconds left. So is one asked for while no stream that streams has been measured yet, for up to 2 seconds more. Every start counts, a seek's too. Not a setting: a proposal, to confirm on real hardware (D76). |
| A stream is behind | Below real time, and held back by its client less than 10% of the time | Its speed is the seconds of media it relayed a second, by the times of its Matroska Clusters. A player that reads at real time, or is paused, waits on nothing and holds the stream back most of the time, so it is never behind. While one is, `behind`. Not a setting: a proposal, to confirm on real hardware (D76). |
| Room on the processors | Two streams | Idle time, with what streams faster than real time would give up, less what paused streams and held warm-ups keep, against twice what a stream takes at real time on average: the one, and one more for what the others do while it fills its player's buffer. Below it, `cpu`. Not a setting: a proposal, to confirm on real hardware (D76). |
| Warm-ups held | 1 | A transcode's warm-up takes a transcode slot, from before its ffmpeg starts. A real request without its ticket that finds every slot taken evicts it, also while it starts, and only its own token's next `prepare` replaces it: another device's is answered `503 busy` (section 6). |
| Transcode warm-ups started | 1 a token every 3 s | A transcode `prepare` that comes sooner is answered `429` and starts nothing (section 6). Not a setting. |
| A stream is stalled after | 60 s | Of its client taking no byte: a write to it has waited that long, as one to a paused player does once its buffers are full. A transcode request that finds every slot taken, or with no number set the machine full for want of memory or of the processors' room, and no stream of its device's or warm-up to end, ends the stream stalled longest, if one has stalled this long, and takes its slot (D63, D76; section 5, `evicted`). With nobody waiting, a stalled stream keeps its slot for as long as it is paused. A `prepare` never ends one. Not a setting. |
| A client that does not acknowledge | 30 s | What a transcode's client leaves unacknowledged for this long ends its stream (`TCP_USER_TIMEOUT`), lifted while the client is paused and answers (section 5). Not a setting. |
| ffmpeg resident memory | 1024 MB | Read from `/proc/<pid>/statm` every 2 s, from the child's start. Above the limit the child is killed, the stream ends with its connection reset (section 5), and the server logs it. This does not see GPU memory. A software encode of VP9 or AV1 above 1080p is made only with a limit of 2,048 MB or more (4.2); raising it also raises what another transcode needs free (`memory`, above). |
| The first to go when memory runs out | Every ffmpeg and ffprobe child | Each child's `oom_score_adj` is set to 1000, the highest, as soon as it has started. The kernel adds it to the score by which it picks the process to kill, so it takes a child and not the server (D113). It needs no privilege. Linux only; where it cannot be written, the child runs as it is. A probe killed that way says nothing of its file, and runs again later. Not a setting. |
| Time to a rung's first output | 10 s | From ffmpeg's start to its first media (4.3). A rung that gives none in that time is killed with SIGKILL, and the next rung runs in the same slot. Not a setting. |
| A rung's failure remembered | 10 minutes | Section 4.3. Cleared by a check of the encoders. Not a setting. |

**How the machine is judged** (D76). The relay reads the Matroska elements of the stream as it passes, without copying it: the Segment, and in it the Info's time scale and each Cluster's time. So it knows, over the last 10 seconds, how many seconds of media it sent, counted to the furthest Cluster, since ffmpeg 8.0.1 begins audio's up to about half a second before the video's just written (the interleaving the command allows; ffmpeg 6.1.1 did not, in a development sandbox). ffmpeg writes a Cluster a frame at 1080p and one a second at a low bitrate, so the relay keeps where the stream was at most every quarter of a second, and the newest Cluster ends the span: the 10 seconds judged begin at the last place kept 10 seconds ago or more, and a stream is judged only once a Cluster has passed that long ago. It also times how long each write to the client waits. Every 2 seconds, with the child's memory, it reads the child's processor time from `/proc/<pid>/stat`, and the idle time of the processors the server may run on from `/proc/stat`. What a stream takes at real time is its child's processor time divided by the seconds of media it moved, both over the same span of the last 10 seconds, so a stream that fills its player's buffer at three times real time takes a third of what it uses now, and would give the rest up to a newcomer. It is measured only while the stream streams, its last Cluster under 2 seconds old. A claimed warm-up is followed from when what it held has gone out, since that goes at once and says nothing of how fast the stream moves. A paused stream takes nothing now and keeps what it took when it last streamed, and a held warm-up keeps what a stream takes on average, since both stream again. A child is first read as it starts, before its first Cluster, so for up to 2 seconds past the 10 judged there may be no span of readings over which what it takes can be told. Where no stream is measured, and one that streams is about to be, the next is `starting` with 2 seconds to wait, for at most 20 seconds from when that stream began, so that one that is never measured holds nothing back for good (`TestALoneStreamNotYetMeasured`). The processors have room when their idle time, with what the faster streams would give up, less what is kept, comes to two streams. A GPU's load is read nowhere: on a GPU's rungs the speed of the streams is what is judged, and the stream that tips it over is let in. The server logs every judgement of the processors, with what it found (`a transcode was let in`, `a transcode was refused`), for the run on real hardware. The processors the server may run on are read once, at its start: a change of its affinity afterwards is not seen, and where `/proc/stat` lists none of them the processors are not judged. Where `/proc` cannot be read at all, as on another system than Linux, neither the memory nor the processors are judged, and nothing is refused for them; the streams still are, by what they relay, so one is let in every 10 seconds while none is behind, up to 16 (`TestABlindMachine`).

**A memory limit on the server itself** (D113). `MemAvailable` is the whole machine's, also inside a container. So the server also reads the memory limit of its own control group, which its children share, and of each group above it: `memory.max`, `memory.current` and `memory.stat` in version 2, and `memory.limit_in_bytes`, `memory.usage_in_bytes` and `memory.stat` in version 1. What is left of a limit is the limit less what is used, without the files that were read (`inactive_file` and `active_file`), whose memory the kernel takes back when it is wanted: a server that sends films soon fills any limit with them. The least of what is left and of `MemAvailable` counts. A limit that cannot be read is none. So a container of 3 GiB lets another transcode in while 1,024 MB of its 3 GiB is free, whatever the machine has. Read in the kernel's documentation on 1 January 2027 (`admin-guide/cgroup-v2.rst`, `admin-guide/cgroup-v1/memory.rst`, `filesystems/proc.rst`, version 6.18). Run the same day in a development sandbox, with control groups of version 1: with the group's limit at 500 MiB a second transcode was refused for `memory`, and with 3 GiB it was not. With 120 MiB the kernel killed the ffmpeg, whose `oom_score_adj` it logged as 1000, and the server went on and said "the system killed ffmpeg, as it does when memory runs out". Version 2 is tested with files made for it. A processor limit set on a container is not read (D76).

Measured in a development sandbox on 5 and 6 December 2026, with 4 vCPUs, ffmpeg 6.1.1, the software rung, a generated 1080p H.264 film of six minutes for each of up to 16 stand-ins for players, each its own device and keeping 30 seconds ahead, a new one every 12 seconds, in runs of 420 seconds. One stream read at real time took 0.30 to 0.33 of a processor, and alone, read as fast as it came, ran at about 11 times real time. Eight ran at once at real time, with 1.35 to 1.6 processors idle and no stall. A stream that its player held back showed a speed of 0.90 to 1.11. With room for one stream, twelve were let in, and from 237 to 306 seconds the streams ran at 0.91 to 1.00 times real time, behind, their players living on their buffers. With room for one and a half, twelve were let in in two runs, and in one of them the streams fell behind as with one, from 248 to 332 seconds. With room for two, eleven were let in, and twelve in a second run, the twelfth on room just over what it asked; the rest were refused for `cpu` or `starting` until streams ended, every stream kept up, and none stalled. Held to three processors, with the stand-ins on the fourth, nine were let in and the tenth refused, and for one reading, 6 seconds before the first film ended, three showed 0.91 to 0.96. With stand-ins that keep 150 seconds ahead, eleven were let in within 135 seconds while the ones before them still filled their buffers at 1.3 to 6.5 times real time, and none fell behind or stalled. The server held 20.4 to 22.0 MiB at its peak, with nine to twelve streams. These replace figures measured while the relay judged a stream whose Clusters came less than a quarter of a second apart, as these did, from where it began and not over its last 10 seconds, under which one and a half let eleven in and they kept up. Untested: a GPU, and a real player's buffer.

What one ffmpeg held in the tests, same 1080p 10-bit input, software codecs:

| Pipeline | Peak memory |
|---|---|
| Decode only | 158 MB |
| Decode, x264 `ultrafast` | 220 MB |
| Decode, x264 `veryfast` | 380 MB |
| Decode, x265 `veryfast` | 496 MB |

Launch style made no difference (387 MB as a stock-server-style HLS command, 382 MB piped).

VP9 and AV1 are in section 4.2's table, from another film and in the same kind of sandbox: libvpx-vp9 327 to 381 MiB and SVT-AV1 339 to 521 MiB at 1080p, below the child's limit of 1024 MB. SVT-AV1's default prediction structure peaked at 1000 MiB at 10 bits, which is why the server asks for its low-delay one.

Measured again with the server's own command in a development sandbox on 27 November 2026, for stage 3's exit criterion 6 (ffmpeg 6.1, 2 vCPUs, generated 1080p H.264 High 10 files with two AAC tracks, sampled every 50 ms): software decode and x264 `ultrafast`, 159 to 168 MiB at its peak. The same with 30 MB of fonts copied in, 419 MiB. With hardware codecs the frames live in GPU memory, which on an integrated GPU is system RAM that `ps` does not show. It was measured by hand on real hardware (section 12), and the figures are kept outside the repository (D28).

## 5. Sessions

A session is one playback as the client sees it. The client makes its id and sends it with the transcode request and with every progress report.

| State | Meaning | Leaves when |
|---|---|---|
| `warming` | ffmpeg is running for a `prepare`. Its output goes to a buffer. | The buffer fills (`held`), it is claimed, or 30 s pass. |
| `held` | The buffer is full and ffmpeg is blocked on its pipe. No CPU is used. | Claimed, replaced by its token's next `prepare`, evicted, or 30 s pass. |
| `streaming` | Output is going to a client. | ffmpeg exits or is killed, for one of the reasons below. |
| `ended` | ffmpeg is gone. | — |

- The server holds no session state on disk. A restart ends every stream; clients ask again.
- A browser's video stream and audio stream are two requests in one session (section 13).
- For each stream the server records the time from request to first byte sent, the encoder used and whether a warm-up was claimed. They go to `play_log` with the client's own timings, when the session's first report with timings arrives (`04-api.md`, section 7.6), and with them the rungs of the ladder that failed before the one that streamed, each with ffmpeg's last lines. A start that failed, a `503 busy`, and a stream whose end was `failed` or `memory` are logged as they happen (section 8.7 there; D116). The last stream of each session is kept for that until 30 minutes after it ends.
- ffmpeg's output is relayed as it comes, 64 KiB at a time at most, and flushed after every write. ffmpeg is killed with SIGKILL when the stream ends for any reason.
- On shutdown the server kills every child before it stops taking requests, which ends the streams they fed, each with its connection reset.

**How a stream ends.** Only the file's end is a clean end: the response's body ends, and a player that reads it to its end has played the file. Every other end resets the client's connection, after what was sent, so that the player sees an error and asks again (`04-api.md`, section 7.3). Why the stream ended is kept with its session, and shown to admins as `transcode_ended` (`04-api.md`, section 8.7), until the session's next transcode:

| Reason | What happened | The body |
|---|---|---|
| `eof` | ffmpeg exited with status 0 and everything it wrote was sent. | Ends cleanly. |
| `client` | The client went, or a write to it failed, as it does when the client left what it was sent unacknowledged for 30 seconds (below). | No one is reading. |
| `failed` | ffmpeg exited with an error, or was killed by something other than the server, such as a crash, or the kernel when memory runs out (4.4). What it said, or what killed it, is logged. | Reset. |
| `memory` | ffmpeg went past its memory limit (4.4). | Reset. |
| `stopped` | An admin stopped the session (`DELETE /admin/sessions/{session}`). | Reset. |
| `replaced` | The device's own next request, a seek or a change of track, took its slot. | Reset. |
| `evicted` | Its client had taken no byte for 60 seconds, and another device's request found every slot taken, or the machine full for want of what this stream held, and took its place (4.4). | Reset. |
| `shutdown` | The server is stopping. | Reset. |

- The first reason given stands. Each is recorded before ffmpeg is killed for it, so the request that sees ffmpeg gone finds why; a stream an admin stops is `stopped`, not `failed`, though its ffmpeg dies of SIGKILL.
- A clean end needs ffmpeg's status as well as the end of its output: ffmpeg killed mid-write closes its pipe as an exit does, and only the status tells them apart.
- A stop resets the connection at once, also while a write waits on a client that reads slowly, as a player that is ahead does. A deadline on that write would not do: net/http then closes the connection in the ordinary way, which curl and ffmpeg read as the end in a development sandbox.
- A stop that comes after the request has finished its response leaves the connection alone: by then it may carry the client's next request.
- A stream that ends before its first media sent nothing, and is not here: it is a failed rung (4.3), answered with an error.
- A stream whose ffmpeg failed or was killed gives its slot up at once, also while a write waits on a paused player, which reads to where it stops when it plays on. One whose ffmpeg ended well keeps its slot until its player has read the rest, or gives way as a stalled stream does (below) (`TestAStreamWhoseFFmpegFailedHoldsNoSlot`).

**A stalled stream.** The server marks the time each write to the client begins, and clears it once the write and its flush are done. A stream whose write has waited 60 seconds is stalled: the player has stopped reading, and the system's buffers between them are full. A stream that waits on ffmpeg is not. The time is the server's own clock, which the tests move by hand: a paused client keeps its slot through an hour with nobody waiting, and gives it up at 60 seconds to a request from another device, whose client sees its connection reset; asking again from where it was, it is told who holds the slot now (`internal/api/slots_test.go`).

**A client that is gone, and one that is paused.** A player that is gone without closing, as a TV stick that loses its power, sends no reset, and a write to it waits on acknowledgements that never come. Left to the system that lasts many minutes. So a transcode's connection has a limit of 30 seconds on what is left unacknowledged (`TCP_USER_TIMEOUT`), after which the system gives the connection up and the write fails. But Linux counts against the same limit the time a client keeps its receive window shut, as a paused player does once its buffers are full, though its system still answers every probe sent into that window: with the limit alone, a paused client was cut once its window had been shut for the limit (checked on Linux 6.18 in a development sandbox, and in the repository's tests on whatever kernel runs them, `internal/api/peer_linux_test.go`). So every 5 seconds the server reads the connection's state (`TCP_INFO`). While the client has nothing unacknowledged and fewer than two probes in a row unanswered, it is paused and answering, and the limit is lifted. Once data is unacknowledged again, because the client reads or because it went while data was in flight, or once two probes in a row go unanswered, because it went while paused, the limit is put back. Then a client that is gone is cut once the limit has passed: for one that went while paused, the time since its window shut is already past it, and the next probe ends it. The system spaces its probes further apart the longer a window stays shut, so for a client that went after a long pause that takes a few minutes. Measured in a development sandbox on 4 December 2026 (Linux 6.18, a built server and a client on the loopback address, the client made gone by dropping its packets): the probes into a shut window went about 1, 1.5, 3, 7, 13, 27, 53 and 106 seconds apart, then 120; a client gone while it read was given up 30 seconds later; one gone 20 seconds into a pause, 90 seconds later; one gone 150 seconds into a pause, 310 seconds later; and a paused client that answered kept its stream through pauses of 90 and 200 seconds and read on. Over a real network, and with other systems as the client: untested. Someone who asks for the slot meanwhile does not wait for any of this: a client that is gone takes no byte, and its stream is stalled after 60 seconds (above). When the stream ends, the limit is taken off, since the connection may carry the client's next request. Where the system has no such option, as on other systems than Linux, nothing is set.

## 6. Warm-up

Measured with a slow encoder (1.7× real time), 4 MiB held:

| When the client asks | First video packet | mpv playing |
|---|---|---|
| ffmpeg starts on request | 528–555 ms | 569–621 ms |
| 0.25 s after the warm-up began | 272–295 ms | 247–401 ms |
| 1 s after | 176–188 ms | 131–156 ms |
| 3 s after | 85–86 ms | 128–194 ms |

How it works:

1. `prepare` starts the same ffmpeg command a transcode request would.
2. A goroutine reads its output into a bounded buffer. When the buffer is full the goroutine stops reading, the pipe fills, and ffmpeg blocks.
3. The transcode request that carries the ticket is handed the buffer, then the live output. A read under way when it comes finishes first.

Rules:

- **4 MiB at most, and no fonts.** A warm-up is made with `fonts=false`, whatever its `prepare` asked, and its buffer holds 4 MiB at most, whatever the file (D67). ffmpeg then writes video from its first packet, and what the server holds does not grow with a file's attachments: a warm-up of a file with 30 MB of fonts holds 4 MiB (`internal/api/extracts_test.go`). A warmed start is for a client that has the file's fonts (section 10): its ticket is claimed by a request with `fonts=false`, and one with `fonts=true` starts fresh. Before, the buffer was `attachments_bytes` plus 4 MiB, since one smaller than the attachments blocks ffmpeg before it has written any video (with a 742 KiB font and a 512 KiB buffer the gain shrank from about 350 ms to about 120 ms), and with 30 MB of fonts the server reached 50 MiB in the sandbox, the one known exception to stage 3's memory criterion. That exception is gone (`02-architecture.md`, section 8).
- **The buffer is the server's own memory.** It is kept as the pieces ffmpeg wrote, so that nothing is copied as it grows, and handed back when the warm-up ends, claimed or not.
- **A waiting ffmpeg keeps its memory.** 372–376 MB in the software 1080p test. That is why one warm-up is held at a time and for 30 seconds at most.
- **One whose ffmpeg has exited gives its slot up.** It wrote all there was, or it failed or was killed, and nothing of it runs. What it wrote stays to be claimed, for as long as the warm-up is held (`internal/play/warm_test.go`).
- **A warm-up is listed before its ffmpeg starts.** A start takes the slot first and then waits for ffmpeg's first output, half a second or more. A playback that needs the slot in that time finds the warm-up, ends its start, and is served; the `prepare` answers `503 busy`. Listed only once it had started, a warm-up that was starting could not be found, and the playback was refused `503 busy`, as when someone moves from one poster to the next and presses Play (`internal/api/warmup_test.go`).
- **With no number set, a warm-up is let in as a stream is** (D76; section 4.4), and refused with the same reasons. While it is held it keeps a stream's share of the processors, since it streams once claimed. Its claim is not judged again: the warm-up was, at most 30 seconds before, and once claimed it is a stream that has just started, so the next transcode is `starting` for 10 seconds. Nor is its own token's next warm-up, which takes its place, or its own device's request for the file without the ticket, which puts it aside and takes its place.
- **Only its own token's next `prepare` replaces a warm-up.** Another device's is answered `503 busy` while one is held. With a newer `prepare` from anyone replacing it, two people who browse at once would cancel each other's warm-ups and neither would gain.
- **One transcode's warm-up a token every 3 seconds.** A TV asks for a warm-up after half a second of focus, so someone who moves through a row would start and kill an ffmpeg, with a hardware encoder's set-up, at each item. A `prepare` that comes sooner is answered `429 too_many` with `Retry-After`, starts nothing and leaves the token's warm-up as it was. One refused for want of a slot started nothing, and does not count. Ten `prepare`s within a second start one ffmpeg (`internal/api/warmup_test.go`). A direct play's `prepare` reads two pieces of the file and is not limited.
- **The gate for 5 seconds.** A `prepare` holds the playback gate until its file's playback starts, the token's next `prepare` replaces it, or 5 seconds pass, and the warm-up waits for its ticket after that. While the gate is held only work that uses the CPU or the disks waits; fetching from the metadata provider goes on (`02-architecture.md`, section 5; D72, with what it costs a start). Someone who browses keeps the gate held while they browse, and it opens 5 seconds after the last item they stopped on.
- **Matching is exact.** The ticket is tied to the file and the normalised parameters. A request that differs starts fresh.
- **No time limits.** The warm-up is held back by its full pipe. Rule 7.
- **It needs about a second of dwell** to pay off in full with a hardware encoder, which can take most of a second to produce its first output. That figure is to be measured (section 12).

## 7. Seeking, resuming and switching audio

| Action | Direct play | Transcode |
|---|---|---|
| Resume | The player seeks to the keyframe at or before the saved position. | `start_ms` with `seek=key`. |
| Seek inside the player's buffer | The player's own seek. | The player's own seek. The buffer is small, so this covers short hops. |
| Seek elsewhere | The player's own seek, by range request. | A new request with a new `start_ms`. `seek=key` for chapter jumps and long skips, `seek=exact` when the picture must land where asked. |
| Switch audio or subtitles | The player switches. 47 ms. | With the sidecar: the player switches, 16–113 ms. Without: a new request at the current position with `seek=exact`, and the new track chosen as the stream loads. |

An exact seek costs decode time in proportion to the distance from the previous keyframe. With hardware decoding that is a fraction of a second for a 10-second keyframe interval, which is why the restart can afford it. That figure is an estimate until measured.

## 8. What the server can encode

At start, before the server listens, and when an admin asks (`POST /admin/encoders/check`, `04-api.md`, section 8.7), the server finds out what works here and reports it in `GET /server`. `runnel doctor` runs the same check and prints it:

1. Does the configured ffmpeg list `hevc_vaapi`, `h264_vaapi`, `vp9_vaapi`, `av1_vaapi`, `libx264`, `libvpx-vp9` and `libsvtav1`?
2. Does a one-second encode of a test pattern succeed for each of twelve targets (D77), in this order: HEVC 10-bit, HEVC 8-bit and H.264 on the GPU; H.264 in software; then VP9 and AV1, each on the GPU at 10 bits and at 8, and in software at 10 bits and at 8? Each encode uses the encoder arguments of section 4.2, from the same code as a transcode's, and has 3 seconds. An encode that takes the 3 seconds keeps the others of its encoder from being tried, and the GPU's others too when it was a GPU's: each says that the test encode took too long, with no encode of its own. An encode whose ffmpeg the system killed, as when memory runs out (4.4), is made once more, since that says nothing of the encoder; killed again, the target does not work, and says so. So a check waits for four encodes that hang at most, and takes 52 seconds at the very most, where each encode just ends in time, or 100 where each was killed first just before its time. The call has four minutes (`02-architecture.md`, section 9). The server answers nothing until the check at start is done, so on a machine that is only slow it is that much later to answer. In a development sandbox with 4 vCPUs (1 January 2027, software encoders, ffmpeg 6.1.1) a start took 1.3 s, and 9.4 to 10.8 s with 72 other processes spinning.

   ```
   ffmpeg -hide_banner -loglevel error -nostdin -vaapi_device /dev/dri/renderD128 \
     -f lavfi -i testsrc2=size=1280x720:rate=24 -t 1 \
     -vf format=p010,hwupload -c:v hevc_vaapi -profile:v main10 -rc_mode CQP -qp 24 -bf 0 -f null -
   ```

3. Hardware decoding is not probed. It is discovered per file through the fallback ladder.

The result is cached in memory, with the time of the check. A check on request also clears the rungs that failed lately (section 4.3). A target that does not work says why: ffmpeg's first line of error, an encoder this ffmpeg lacks, a render device that is not there or that the server cannot open, or `RUNNEL_HWACCEL=none`, which skips the GPU and offers software H.264, VP9 and AV1 only (D77). `auto` and `vaapi` differ only in the log: with `vaapi`, a GPU that encodes nothing is a warning. A check on request is refused while a transcode runs, and one that is cut short keeps the result before it. `runnel doctor` asks no running server, and also says whether its user can open the render device.

On Intel GPUs both VAAPI and QSV are available. Jellyfin's guide prefers QSV on recent generations. One FFmpeg bug report measured QSV holding more than twice the GPU memory of VAAPI for the same 4K transcode. Run by hand on real hardware, QSV was the slower of the two and held more memory (section 12). The server uses VAAPI, and QSV is not built (D50).

## 9. The sidecar

`ffmpeg -i INPUT.mkv -map 0 -map -0:v -c copy sidecar.mkv`: the original minus its video. Its sound and subtitles need the rules of section 4.1, since the same codecs stop a copy here.

- It is a real file with its own index, so the player can seek in it. That is what makes local track switching work during a transcode. A stream remuxed on the fly would fail the way rule 8 describes.
- Building reads the whole original once. In the test that took 3–4 ms per second of video.
- Built by a background task: when a transcode starts for a file, for that file and for the next episode. Not built for files that are only ever played directly.
- Stored under the data directory as `sidecar/<file id>-<fingerprint>.mkv`. A cache with a size cap, oldest use first out. A changed file has a new fingerprint and so a new sidecar.
- With the sidecar in use the transcode is asked for `audio=none&subs=none&fonts=false`, and the player adds the sidecar as an external audio and subtitle source.
- A browser does not use it. It has an audio stream of its own, which does the same job without a file built in advance (section 13).

Confirmed on desktop: one sidecar with audio, subtitles and a font worked, the first subtitle appeared at 60.02 s against 60.00 s in the script, and audio stayed in sync at four positions.

## 10. Subtitles and fonts

- Subtitles are never burned in.
- In direct play the player reads subtitles and fonts from the file.
- In a piped transcode they are copied in, with rule 6, and the fonts only with `fonts=true`, the default. Subtitles are mapped by codec: MP4's timed text is converted to SubRip, and a codec that Matroska cannot hold is left out (section 4.1). Attachments are written before the first video packet, so the player downloads every font before the first frame. Harmless for one small font, costly for a release with tens of megabytes of them. Measured in stage 3's check, on the same machine as the player, so that no network carried the fonts: a file with 30 MB of fonts gave its first byte after 0.27 to 0.38 s and mpv its first frame after 0.45 to 0.63 s, against 0.11 to 0.21 s and 0.20 to 0.35 s without them. Over a network the fonts come first: at 100 Mbit/s, 30 MB takes about 2.4 s, and a seek outside the buffer or a change of audio track is a new request that carries them again (section 7).
- **So a client fetches a file's fonts once, as files, and asks for `fonts=false`** (D67). `GET /files/{id}/attachments/{idx}` gives one attachment byte for byte, under an address that carries the file's fingerprint, so that a client keeps it for as long as the file is the same (`04-api.md`, section 7.9). An app fetches a file's fonts when its page opens, keeps them for that file, gives them to its player, and asks for every transcode of it with `fonts=false` (`10-clients.md`, section 3). `fonts=true` stays the default, for a player that is given an address and nothing else. A warm-up never carries fonts (section 6). The sidecar (section 9), and a font cache shared between files and keyed by a font's hash, come later.
- A file's text subtitle tracks are given as files the same way, as ASS: `GET /files/{id}/subs/{idx}.ass`. A page draws them (section 13). A track in ASS is copied as it is. SSA, SubRip, WebVTT, MP4's `mov_text` and plain text are converted by ffmpeg.
- Image-based subtitles (PGS, VobSub, DVB) are copied into a transcode the same way. A generated PGS track was copied into a transcode in a development sandbox, and started within the limits of section 14 (stage 3's check, 27 November 2026). VobSub, and DVB's pictures from a transport stream, were copied into Matroska with `-c copy`, as the command copies them, by ffmpeg 6.1.1 and 8.0.1 in a development sandbox (section 4.1). How a TV's player draws any of them is untested. They are not given as files in version 1, and a page does not show them (section 13).

### 10.1 Extracting them

The server copies them out of the file with ffmpeg, in two passes over a file, each run once, into a cache in its data directory, `subs/<file id>-<fingerprint>/` (`02-architecture.md`, section 7). The first request for one of a file's attachments makes the first pass, which writes all of them:

```
ffmpeg -hide_banner -loglevel error -nostdin \
  -dump_attachment:4 DIR/a4 -dump_attachment:5 DIR/a5 \
  -i INPUT.mkv -map 0:0 -c copy -frames 1 -f null -
```

`-dump_attachment` writes an attachment as ffmpeg opens the file. The output, one packet of the video copied to nowhere, is there because ffmpeg wants one: without an output it writes the attachments and then exits with an error. With `-map 0:t` in place of the video, ffmpeg 8.0.1 read the whole file to its end, and 6.1.1 did not; with one packet both read the header and the attachments and stop. An attachment that is not the size its probe found is an error, and nothing of that pass is kept.

The first request for one of its text tracks makes the second pass, which reads the whole file once and writes every text track:

```
ffmpeg -hide_banner -loglevel error -nostdin -copyts -start_at_zero -i INPUT.mkv \
  -map 0:2 -c copy -f ass DIR/2.ass \
  -map 0:3 -c ass -f ass DIR/3.ass
```

`-copyts -start_at_zero` gives the events the times a transcode's stream has (section 4.1): the file's own, less its start time, so that a line drawn from the file meets its picture in the stream. In a camera's MP4 that starts at 10 s, a line 2 s into its picture came out at 2.02 s, and was at 2.024 s in the stream; with `-copyts` alone, as the pass was before, at 12.00 s. A Matroska file that starts 23 ms before zero, as one with AAC often does, has its events 23 ms later than with `-copyts` alone, as its stream does. A track with no events gives a file with its header and no events.

Each was run in a development sandbox on 5 December 2026, with ffmpeg 6.1.1 and 8.0.1, on generated files held in memory: a 238 MB Matroska file of two minutes of 720p H.264 with AAC, an ASS track, a SubRip track and three attachments of 10 MB each; and smaller ones with WebVTT, SSA (which Matroska holds as ASS), an MP4 with `mov_text`, and plain text in NUT, whose file held no durations, so that its events came out ending where they start. On the large file the fonts took 0.17 to 0.27 s and the tracks 0.21 to 0.29 s. Through the server, the first request for a font was answered after 0.22 to 0.29 s, and the first for a track after 0.25 to 0.29 s, in three runs; the next ones after 2 to 11 ms. ffmpeg held 184 to 211 MiB at its peak for either pass, since it holds a file's attachments as it opens it, and 55 to 57 MiB over the same file without them. From a disk, the tracks take as long as reading the whole file, and the fonts as long as reading the header and the fonts: untested.

Rules:

- **A pass is background work.** It waits while a playback starts, at the playback gate (`02-architecture.md`, section 5; D72), and two run at once on the server. A request whose pass has waited 15 seconds for those is answered `503 busy`. So a client asks for a file's fonts when its page opens, and has them before Play is pressed. A pass is not a row in the queue: it runs because a client asked, and the request waits for it.
- **Requests that come together wait for one pass.** A request that goes leaves its pass to finish, so that the next finds its files.
- **A file that changed is not extracted.** The pass reads the file's fingerprint first. One that is not the scan's is answered `404`, and the next scan reads the file again.
- **The cache has a cap**, `RUNNEL_SIDECAR_CACHE_MB`, shared with the sidecars of section 9. The folder used longest ago goes first. A pass cut short leaves a folder that the server removes when it starts.
- Every number here is a constant, not a setting: two at once, 15 seconds' wait, 2 minutes for the fonts pass and 30 for the tracks pass, after which ffmpeg is killed.

## 11. Player settings

For an mpv-based client, which every Runnel app is.

| Setting | Direct play | Piped transcode | Why |
|---|---|---|---|
| `hr-seek` | `no` for the load that resumes | not used | Rule 3. mpv's default for a start position is an exact seek. |
| `cache-pause-initial` | `no` | `no` | Waiting for an initial buffer suits live TV. For a library file that wait is start-up delay, and a transcode at 3.7× needs 0.8 s to produce 3 s of video. |
| `demuxer-readahead-secs` | 10 or more | 3 to 5 | Rule 9. |
| `rebase-start-time` | default | `no` | The stream keeps the file's timestamps, counted from its start (section 4.1). Without this mpv reports the position from zero. |
| `demuxer-max-back-bytes` | default | 32 MiB or more | Lets short backward seeks stay inside the buffer. |
| Duration | from the file | from `files[].duration_ms` | A piped Matroska stream may carry the source's whole duration and may carry none (`04-api.md`, section 7.3), so it is never read from the stream. |
| Second source | none | `audio-add <sidecar url>` and subtitles from the same file, when ready | Section 9. |
| Decoding | hardware where the device has a decoder, software for what it has none for, where the device's setting allows that (D37) | hardware | When hardware decoding draws straight to the surface there is no software fallback, so a codec without a hardware decoder must be opened in software directly. |

## 12. To check on real hardware

In this order, before building on any number in this document:

1. **The hardware command by hand.** Run the HEVC 10-bit form of section 4 on one AV1 file. Does it run? Time to the first megabyte: `time (ffmpeg … pipe:1 2>/dev/null | head -c 1000000 >/dev/null)`. The `speed=` it reaches. Its memory: `ps -o rss,args -C ffmpeg`, and the drop in `available` from `free -m`.
2. **Variants**, one change at a time: without `-bf 0`; with `-async_depth 1`; QSV in place of VAAPI; 8-bit output. Keep what lowers time to first output without costing memory.
3. **The output on the TV.** HEVC Main 10 in Matroska over HTTP, in an mpv-based player on a TV, with hardware decoding.
4. **Warm-up on the real network.** Claim after 0.25 s, 1 s and 3 s.
5. **Audio switch by restart.** From track change to sound.
6. **Sidecar in libmpv on a TV.** Load a video-only stream with `rebase-start-time=no`, run `audio-add <sidecar url> select`, switch `aid` after ten seconds. A healthy switch logs "starting audio playback" within a fraction of a second. A broken one logs "delaying audio start".
7. **Subtitles.** ASS with fonts, copied into the stream and from the sidecar.
8. **Disconnect.** Stop the player mid-stream. ffmpeg must be gone within a second.
9. **Rules 6, 7 and 12 on the ffmpeg version the server will use.** They were found on 6.1.
10. **Browsers.** The tests of section 13.4 in Safari on a Mac and on an iPhone, and in Firefox and Chrome with real files and with the devices' hardware decoders (in a sandbox Firefox ran on 24 December 2026). Whether Safari starts by itself after Play is pressed, or wants a second press. What Safari says about Opus in MP4.
11. **A turned picture and an interlaced one on the GPU** (4.1). A phone's portrait video, and a broadcast's interlaced recording, each through a transcode that runs on the first rung: `X-Runnel-Encoder` names a VAAPI encoder, the phone's picture is upright and taller than it is wide, and ffprobe finds no display matrix in the stream; the recording's is progressive, at the file's frame rate. A driver that cannot turn or deinterlace fails the first rung before any output, the second rung plays, and `GET /admin/encoders` remembers the first for that codec.

12. **Transcodes at once** (D76). With no number set, start transcodes from devices one after another, each some 15 seconds after the last, on the GPU's first rung and then on the software rung (`RUNNEL_HWACCEL=none`), until one is refused. On the software rung, also start a second one 11 seconds after the first: it is refused `starting` until the first has been measured, so if it is let in, the log has an `a transcode was let in` line for it, with what the first takes. Note its `reason`, the server's log of what the processors had, `speed` and `behind` in `GET /admin/sessions`, and whether every player that was let in played on without a stall. Whether the GPU's encoder refuses a session past some count, and how: a hardware rung that fails while another runs is not blamed (4.3). Whether `MemAvailable` falls as streams are added on an integrated GPU. Then the same with `RUNNEL_TRANSCODE_SLOTS=2`.

13. **VP9 and AV1 on the GPU and in software** (D77). `runnel doctor` says which of the twelve rows work. For each that does, a transcode from the AV1 10-bit file: `X-Runnel-Encoder` names the encoder, `ffprobe` reads the stream back as the profile and pixel format asked for, and the speed it reaches, the time to its first output and the child's memory are noted, on the GPU's first and second rungs and in software. What a real player makes of each: mpv with its hardware decoder, and a browser. Whether the quantizer index of 128 and the CRF values give a picture that is worth the bitrate, judged by eye against HEVC and H.264.

**Items 1, 2 and 9 ran on 27 November 2026**, by hand on real hardware: VAAPI on an Intel GPU, ffmpeg 8.1, an AV1 10-bit file. Their figures are kept outside the repository (D28). What they settled:

- Item 1: the HEVC 10-bit form of section 4 runs as written, decoding and encoding on the GPU.
- Item 2: without `-bf 0`, and with `-async_depth 1`, the first output came no sooner, so the form stays as it is. QSV was slower and held more memory (D50). 8-bit output runs. The second rung of the ladder (4.3) ran too.
- Item 9: rules 6 and 12 still hold on ffmpeg 8.1. Rule 7's failure did not show there. The rule stays, since keeping it costs nothing.
- `speed=` printed N/A for every form on that ffmpeg, so a check counts frames instead.

## 13. In a browser

A page cannot use the paths above as they are. Most browsers do not open Matroska, none draws ASS subtitles, and a `<video>` element cannot seek in a piped stream. D39 and D40 give browsers a delivery of their own. The calls are in `04-api.md`, section 7.9.

### 13.1 The shape

- **The page decides** (rule 2). It asks the browser whether it can decode the video and the chosen audio stream, by the names in `mp4_codecs`, and asks the server to copy or to re-encode each.
- **Two streams, two requests.** Video only, and one audio track only, each as fragmented MP4 from its own ffmpeg child, relayed as it is produced. The page appends them to two source buffers of one `MediaSource`.
- **Copy whenever the browser can decode it.** A copy uses no transcode slot. Its child held 56 to 58 MB and copied a 150-second file in a quarter of a second of processor time.
- **An audio switch replaces the audio stream only.** The video stream keeps running, copied or re-encoded. This does for a browser what the sidecar does for mpv, with no file built in advance.
- **A seek outside the buffer** is two new requests. Copied video starts at the keyframe at or before the position.
- **Subtitles are drawn by the page**, by libass compiled to WebAssembly, on a canvas over the video. The server reads through a file once, on the first request, and keeps every text track and attachment beside the sidecars. Later requests are files from disk.

### 13.2 The commands

Video, copied:

```
ffmpeg -hide_banner -loglevel error -nostdin \
  -ss 512 -noaccurate_seek -i INPUT.mkv -map 0:0 -c copy \
  -copyts -start_at_zero -avoid_negative_ts disabled -output_ts_offset 10.000 \
  -map_chapters -1 -map_metadata -1 \
  -movflags +frag_keyframe+delay_moov+default_base_moof+frag_discont -use_editlist 0 \
  -frag_duration 500000 -f mp4 -flush_packets 1 pipe:1
```

HEVC is tagged `hvc1` (`-tag:v hvc1`), with its parameter sets in the header, which Safari asks for. Audio is the same command with `-map 0:<idx>` for the one track. A track that the browser cannot decode is encoded again: `-c:a aac -b:a <96,000 for each channel> -af aformat=channel_layouts=mono|stereo|5.1`, in place of `-c copy`. Copied AAC from a transport stream takes `-bsf:a aac_adtstoasc`. A re-encode of the video takes its encoder arguments and its fallback ladder from section 4, with `-frag_duration 200000` and this output in place of Matroska.

What each part is for, each tried with ffmpeg 6.1.1 in a development sandbox on 24 December 2026, on generated files (`internal/play/mp4_test.go` holds some of them):

- **The file's times.** `-copyts -start_at_zero` counts from the file's start, as a transcode's stream does (4.1), so that a position is one everywhere. A transport stream and a camera's file that starts late need no more.
- **`-output_ts_offset 10`.** A video with B-frames decodes its first frame before it shows it, at the file's start at a time below 0, which a fragment's header cannot say. ffmpeg then moved the picture alone by the encoder's delay, 83 ms in the file tried, and the sound ran ahead. Offset by 10 s, both keep their times, and the page takes the 10 s off (`timestampOffset`).
- **`-movflags delay_moov` and `-use_editlist 0`.** With `empty_moov`, or without `frag_discont`, the video was moved by that delay all the same, or the stream's clock started at 0. An edit list would say the same another way, and browsers read one differently. `delay_moov` also writes the header only once the first packets say what it needs, as E-AC-3 does.
- **`-map_chapters -1`.** ffmpeg writes a file's chapters as a second, text track, which a browser's source buffer does not take.
- **AAC and its layouts.** 5.1 with side channels, as AC-3 has it, was written with a layout Chrome refused; `aformat` gives it one it takes, and mixes more channels down to 5.1.
- **A transport stream has no index**, and ffmpeg's seek in one lands after the time asked as often as before. A stream for a page starts 5 s before the position in one (a proposal).
- **A fragment** leaves ffmpeg only when it is complete: half a second for a copy, which reads fast, and a fifth of a second for a re-encode (P8).
- Rule 7 holds here as well.

### 13.3 What a browser can decode

For planning. The page always asks the browser at run time.

| | Chrome, Edge | Firefox | Safari |
|---|---|---|---|
| H.264, AAC | yes | yes | yes |
| AV1 | yes, in software too | yes | only on devices with a hardware AV1 decoder |
| HEVC | where the system has a hardware decoder | the same, since Firefox 137 | yes |
| Opus in MP4 | yes | yes | reports disagree. Ask with both `opus` and `Opus`, and fall back to AAC. |
| Media Source Extensions | yes | yes | yes. On an iPhone it is `ManagedMediaSource`, from iOS 17.1, and needs `disableRemotePlayback` set on the video element. |

Checked on 20 November 2026 against: WebKit's post on Safari 17.1 (`webkit.org/blog/14735`); Mozilla's HEVC bug 1842838 and its staff's answers on `connect.mozilla.org`; the Chromium HEVC guide at `github.com/StaZhu/enable-chromium-hevc-hardware-decoding`; Bitmovin's account of Apple's AV1 support. The Chrome column was also measured (13.4). Safari's own `<video>` needs byte ranges from the server (Apple, "Creating Video"), which is one reason a piped stream is not given to it as a plain `src`.

`mp4_codecs` is built from what the probe stores: codec, profile, level and bit depth (`internal/play/mp4.go`). For example `av01.0.08M.10` for AV1 Main, level 4.0, 10-bit, `avc1.640028` for H.264 High at level 4.0, `opus`, `mp4a.40.2`. A level the probe does not know, as ffprobe's VP9 often is, is taken from the picture's size. It is null for what a page cannot be given as it is: MPEG-2, DTS, TrueHD, PCM, Vorbis, AAC in LATM, MPEG audio layer 2 and a profile with no name here. The probe stores `level` from stage 1, so no file needs probing twice.

### 13.4 Tests

20 November 2026. Chrome for Testing 153, headless, decoding in software, on the 2-vCPU sandbox, with ffmpeg 6.1.1 and the synthetic files of the earlier tests: AV1 with a keyframe every 10 seconds, at 360p and at 1080p 10-bit, three Opus tracks, one ASS track, one attached font. A page fed by a small test server. Times are on the page's clock, from the start of a test to the event.

| Test | Result |
|---|---|
| Video and audio copied, as one stream, from the start | First frame after 144 ms at 1080p, 215 ms at 360p. The server's first byte after 50 to 70 ms. |
| The same as two streams | First frame after 324 ms. |
| Video re-encoded to H.264 (`veryfast`, 1080p), two streams | First frame after 540 to 605 ms. |
| Starting in the middle, copied, landing on the exact position | The browser decodes every frame since the keyframe before it shows the one asked for, so the wait grows with the distance from the keyframe. Measured again on 5 December 2026 in a development sandbox (4 vCPUs, shared with other work), with Chrome for Testing 158, headless, decoding in software: a seek in a generated 1080p file with a keyframe every 12 seconds, served as a plain file with byte ranges, not as the piped stream. Two runs of seven, each run's median. AV1 10-bit: 1.0 s when the position is 5 s after its keyframe, 1.8 to 1.9 s at 10 s after. H.264: 0.5 to 0.6 s and 1.0 to 1.1 s. The seek counted 244 frames at 10 s after (`getVideoPlaybackQuality()`), which is about 130 frames a second for AV1 and about 220 to 240 for H.264. |
| Seek by new requests, copied, landing exactly | 0.46 s at 360p (9.8 s after its keyframe), 2.1 s at 1080p (6.9 s after). |
| Audio switch by restarting one combined stream | 1.9 s copied, 1.6 s re-encoded with an exact seek on the server. |
| Audio switch with two streams | The new track was buffered after 88 ms with the video copied, and after 171 ms with the video being re-encoded. The picture did not stop. With the audio re-encoded to AAC: 462 ms, and one stall of 193 ms. |
| Memory of a child that copies | 56 to 58 MB at its peak, for video, audio or both. |
| Memory of the H.264 child | 310 MB with `veryfast`, 186 MB with `ultrafast` at 720p. |
| A piped stream as a plain `src`, without Media Source Extensions | Plays in Chrome. Cannot be sought, and has no duration. |
| The original Matroska file as a plain `src` | Chrome plays it by range requests: first frame after 44 to 58 ms, and it can seek. It offers the page no way to choose an audio track. Not used in version 1. |
| ASS with an attached font, drawn by `libass-wasm` 4.1.0 | On a plain-HTTP page: ready after 97 ms, the line drawn 59 ms after the time changed, nothing drawn outside the line's time. Its files come to 2.8 MB before compression. |
| What a plain-HTTP page has | Media Source Extensions, IndexedDB, workers. Not the camera, the clipboard API, service workers, `crypto.subtle` or `crypto.randomUUID` (D45). |

Not shown by these tests: Firefox, Safari on a Mac or an iPhone, any hardware decoder or encoder, real files, a real network. Section 12, item 10.

**24 December 2026, the player as built.** The server and the browser on one development sandbox (4 vCPUs, software decoding and encoding, ffmpeg 6.1.1), the page on a plain-HTTP address that is not loopback with its policy in force (`02-architecture.md`, section 10): Chrome for Testing 159 and Firefox 162, headless, and WebKitGTK 2.52 under a virtual X server. Generated files of 360p: H.264, HEVC and AV1 video, Opus, AAC and AC-3 audio, ASS with an attached font, SRT beside the file, a transport stream; one of ten minutes.

| Test | Result |
|---|---|
| Play, seek inside and outside the buffer, switch audio, styled and plain subtitles, stats, the next episode | Each worked in all three. WebKitGTK needed two things of rules 7 and 8. |
| HEVC | Re-encoded to H.264 by Chrome's choice, which cannot decode it here; copied in Firefox and WebKitGTK. |
| Play pressed to first frame | Video copied: 284 ms in Chrome, 253 in Firefox, 337 in WebKitGTK. HEVC: 450 ms re-encoded in Chrome, 367 and 316 ms copied in the other two. |
| A seek past the buffer to the end of the ten-minute file, copied | 37 ms in Chrome, 130 in Firefox, 110 in WebKitGTK, to a picture that plays. |
| An audio switch | 75 to 84 ms in Chrome, 65 in Firefox, 281 to 302 ms in WebKitGTK, to the picture going on with the new track. |
| Paused for ten minutes, then played on | Chrome played on, with no new request. |
| Behind nginx 1.24 with its default settings | nginx closed the stream after 60 s of the pause. Chrome played what it had and asked again from there, with nothing shown. No setting of the proxy is needed. |
| The server's memory | 17.3 MiB at rest, 25.8 MiB at its peak while three files were played in turn, 22.7 MiB 90 s after; the ffmpeg children not counted (13.4, above). |

The times are from a click on an item's page or a key press to the event, on the page's clock, one run each. Untested: Safari, a phone, hardware decoding and encoding, real files and a real network. Section 12, item 10.

### 13.5 Rules for the page

1. Resume and long seeks play from the keyframe the stream starts at. Short hops land exactly. This is rule 3 again: landing exactly costs the decode of everything since the keyframe.
2. Keep about 30 seconds buffered ahead, then stop reading. The pipe fills and ffmpeg waits (rule 9).
3. On an iPhone use `ManagedMediaSource`, and set `disableRemotePlayback` on the video element.
4. Load the subtitle renderer only when a styled track is shown.
5. Hold the last frame through a seek, with the control that was used still visible (`10-clients.md`, section 2).
6. Need nothing that a plain-HTTP page lacks (D45).
7. Where `SourceBuffer.changeType` is missing, as in WebKitGTK 2.52, an audio track of another codec starts the media source again, from where it was.
8. A media element that stays seeking with the place buffered gets the place set again. WebKitGTK 2.52 was seen to, after a seek made as the first media arrived.
9. A stream that ends before the end of the file is asked for again from where it got to, once; a proxy that closed a paused connection ends it so.
10. A browser that refuses to start by itself is left paused with the controls showing.

## 14. Targets

Measured on real hardware, from `play_log`:

| | Target |
|---|---|
| Direct play, Play pressed to first frame | 0.5 s |
| Transcode, request to first byte sent | 0.8 s cold |
| Transcode, Play pressed to first frame | 1.5 s cold, 0.5 s after a warm-up |
| Audio switch during a transcode | 1.5 s by restart, 0.15 s with the sidecar |
| In a browser, Play pressed to first frame | 0.5 s with the video copied, 1.5 s re-encoded |
| In a browser, audio switch | 0.5 s |
| ffmpeg left running after a client disconnects | none after 1 s |
