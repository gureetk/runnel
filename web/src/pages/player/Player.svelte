<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The player, /play/{item} (docs/18-web-interface.md, section 5, The
     player): the picture over the whole window, one bar of controls at the
     bottom, the subtitles, and what goes with them: the track menus, the
     stats, the next episode, and what went wrong. It plays through the
     server's streams for a page (docs/05-playback.md, section 13), in the
     dark colourway whatever the rest of the interface has. -->
<script lang="ts">
  import { onMount } from 'svelte'
  import SeekBar from './SeekBar.svelte'
  import Subtitles from './Subtitles.svelte'
  import TrackMenu, { type Choice } from './TrackMenu.svelte'
  import Icon from '../../components/Icon.svelte'
  import { api, ApiError, media, type Detail, type MediaFile, type Prefs } from '../../lib/api.ts'
  import { episodeCode } from '../../lib/cards.ts'
  import { newDeviceID } from '../../lib/device.ts'
  import { channels, clockTime, codec, language, type Version } from '../../lib/facts.ts'
  import { audio as audioIcon, back, forward, fullscreen, fullscreenExit, mute, next as nextIcon, pause, play as playIcon, rewind, stats as statsIcon, subtitles as subsIcon, volume as volumeIcon, warning } from '../../lib/icons.ts'
  import { here } from '../../lib/location.svelte.ts'
  import { load as loadSettings } from '../../lib/player/appearance.ts'
  import { Engine, mediaSource, type Failure, type Kind, type Source } from '../../lib/player/engine.ts'
  import { pressed, play as playItem } from '../../lib/player/go.ts'
  import { audible, drawable, levelsOf, noPrefs, partStart, pickAudio, pickSubtitle, startAt, subKind, withAudio, withSubtitle, locate, type AudioTrack, type SubTrack } from '../../lib/player/pick.ts'
  import { audioPlan, videoPlan, type AudioPlan, type VideoPlan } from '../../lib/player/plan.ts'
  import { Reporter } from '../../lib/player/report.ts'
  import { server } from '../../lib/server.svelte.ts'
  import { session } from '../../lib/session.svelte.ts'
  import { pageName } from '../../lib/title.svelte.ts'
  import { lasting } from '../../lib/storage.ts'
  import { rememberedFor } from '../../lib/settings.ts'

  let { id }: { id: number } = $props()

  // Who plays is who opened the player: the page is left when that changes.
  const who = session.current!
  const token = who.token
  const settings = loadSettings(who.id)
  const source = mediaSource()
  const pressedAt = pressed()
  const playback = newDeviceID()

  let root = $state<HTMLElement>()
  let video = $state<HTMLVideoElement>()
  let hold = $state<HTMLCanvasElement>()

  let detail = $state.raw<Detail | null>(null)
  let version = $state.raw<Version | null>(null)
  let part = $state(0)
  let file = $state.raw<MediaFile | null>(null)
  let choice: Prefs = noPrefs
  let audioTrack = $state.raw<AudioTrack | null>(null)
  let subTrack = $state.raw<SubTrack | null>(null)
  let videoChoice = $state.raw<VideoPlan | null>(null)
  let audioChoice = $state<AudioPlan | null>(null)
  let engine: Engine | null = null
  let bannedVideo = new Set<VideoPlan['v']>()
  let bannedAudio = new Set<AudioPlan>()

  let time = $state(0) // seconds, from the start of the item
  let held = $state(0)
  let duration = $state(0)
  let paused = $state(true)
  let wanted = true // whether the person wants it playing
  let loading = $state(true)
  let holding = $state(false)
  let waiting = $state(false)
  let message = $state('')
  let error = $state<{ text: string; code: string } | null>(null)
  let controls = $state(true)
  let menu = $state<'audio' | 'subtitles' | null>(null)
  let statsOpen = $state(false)
  let stats = $state<[string, string][]>([])
  let full = $state(false)
  let volume = $state(Number(lasting.getItem('runnel.volume') ?? 1) || 0)
  let muted = $state(false)
  let upNext = $state<{ id: number; title: string; image: string | null } | null>(null)
  let nextHidden = $state(false)
  let notice = $state('')
  let warmed = false
  let encoder = $state('')
  let startedIn = $state<number | null>(null)
  let loadedIn: number | null = null
  let reporter: Reporter | null = null
  // lastAt is the last place in the part that the element was seen at, which
  // a failed media element no longer says.
  let lastAt = 0

  const audioName = (a: AudioTrack) =>
    [language(a.lang) ?? 'Unknown language', a.title, channels(a.channels, a.layout), a.comment ? 'Commentary' : null, a.default ? 'Default' : null].filter(Boolean).join(' · ')
  const subName = (s: SubTrack) =>
    [language(s.lang) ?? 'Unknown language', s.title, s.forced ? 'Forced' : null, s.hearing_impaired ? 'SDH' : null, s.comment ? 'Commentary' : null].filter(Boolean).join(' · ')

  const heading = $derived(detail?.type === 'episode' ? (detail.series_title ?? detail.title) : (detail?.title ?? ''))
  const subheading = $derived(detail?.type === 'episode' ? [episodeCode(detail), detail.title].filter(Boolean).join(' · ') : '')
  const chapters = $derived.by(() => {
    if (!file || !version) return []
    const from = partStart(version, part)
    return (file.chapters ?? []).map((c) => ({ start_ms: c.start_ms + from, title: c.title }))
  })
  const busyWord = $derived(loading && duration > 0 ? message || 'Loading…' : waiting && !paused ? 'Buffering…' : '')

  function newReporter() {
    reporter = new Reporter(
      playback + (Math.random() * 1e6).toFixed(0),
      () => ({
        item_id: id,
        file_id: file!.id,
        position_ms: now() * 1000,
        mode: videoChoice && videoChoice.v !== 'copy' ? 'transcode' : 'remux',
        audio_idx: audioTrack?.idx ?? null,
        sub_idx: subTrack?.idx ?? null,
        dropped_frames: video?.getVideoPlaybackQuality?.().droppedVideoFrames,
        warmed,
      }),
      (r, keepalive) => api.progress(token, r, keepalive),
    )
  }

  // now is the place in the item, in seconds: where the element is, in the
  // part that plays.
  function now(): number {
    if (!version) return 0
    return partStart(version, part) / 1000 + (video?.currentTime ?? 0)
  }

  const itemPage = () => (detail?.type === 'episode' && detail.series_id ? `/item/${detail.series_id}` : `/item/${id}`)
  function leave() {
    if (here.moved) here.back()
    else here.go(itemPage(), { replace: true })
  }

  // capture keeps the picture on screen while new streams are asked for.
  function capture() {
    if (!video || !hold || video.readyState < 2 || !video.videoWidth || holding) return
    hold.width = video.videoWidth
    hold.height = video.videoHeight
    hold.getContext('2d')?.drawImage(video, 0, 0)
    holding = true
  }

  // release lets the held picture go once the new one is there.
  function release() {
    if (!video || !holding) return
    const off = () => (holding = false)
    if (video.requestVideoFrameCallback && !video.paused) video.requestVideoFrameCallback(off)
    else if (video.seeking) video.addEventListener('seeked', off, { once: true })
    else off()
  }

  function sources(f: MediaFile): Source[] | null {
    const out: Source[] = []
    if (f.video) {
      videoChoice = videoPlan(f.video, source!.can, server.info?.transcode?.video ?? [], bannedVideo)
      if (!videoChoice) return null
      const p = videoChoice
      out.push({
        kind: 'video',
        open: (start_ms, signal) => media(token, `/files/${f.id}/video.mp4`, { v: p.v, depth: p.depth, max_h: p.max_h, start_ms, session: playback }, signal),
      })
    } else videoChoice = null
    if (audioTrack) {
      const s = audioSource(f, audioTrack)
      if (!s) return null
      out.push(s)
    }
    return out
  }

  function audioSource(f: MediaFile, track: AudioTrack): Source | null {
    const a = audioPlan(track, source!.can, bannedAudio)
    audioChoice = a
    if (!a) return null
    return { kind: 'audio', open: (start_ms, signal) => media(token, `/files/${f.id}/audio.mp4`, { track: track.idx, a, start_ms, session: playback }, signal) }
  }

  const unplayable = "This browser can't play this video, and the server can't convert it."

  // open starts one part of the version from a place in it, in seconds; exact
  // lands on the place itself.
  function open(i: number, at: number, exact = false) {
    capture()
    engine?.destroy()
    engine = null
    part = i
    lastAt = at
    file = version!.files[i]
    error = null
    loading = true
    waiting = false
    encoder = ''
    const s = sources(file)
    if (!s || !s.length) {
      loading = false
      error = { text: unplayable, code: 'unsupported' }
      return
    }
    engine = new Engine(video!, file.duration_ms ?? duration * 1000, s, {
      ready,
      loading: (on) => {
        if (on) capture()
        loading = on
        if (!on) {
          message = ''
          release()
        }
      },
      fail,
      header: (track, h) => {
        if (track !== 'video') return
        warmed = h.get('X-Runnel-Warmed') === 'true'
        encoder = h.get('X-Runnel-Encoder') ?? ''
      },
    })
    video!.volume = volume
    video!.muted = muted
    engine.start(at, exact)
  }

  function ready() {
    loadedIn ??= performance.now() - pressedAt
    if (!wanted) return
    video!.play().catch(() => {
      // The browser wants a press on the page first.
      wanted = false
      paused = true
      controls = true
    })
  }

  // fail answers a playback that could not go on. What the browser could not
  // take is asked for another way, from where it was.
  function fail(f: Failure) {
    const at = lastAt
    if (f.why === 'remake') {
      open(part, at, true)
      return
    }
    if (f.why === 'decode') {
      // With no track said, the audio is tried first: it costs least.
      const track: Kind | null = f.track ?? (audioChoice === 'copy' ? 'audio' : videoChoice ? 'video' : 'audio')
      if (track === 'audio' && audioChoice) bannedAudio.add(audioChoice)
      else if (videoChoice) bannedVideo.add(videoChoice.v)
      open(part, at, true)
      return
    }
    error = { text: said(f.error), code: f.error.code }
  }

  // said puts a stream's failure into words.
  function said(e: ApiError): string {
    if (e.code === 'busy') {
      const who = (e.busy?.holders ?? []).map((h) => (h.user && h.device ? `${h.user} is watching on ${h.device}` : h.user ? `${h.user} is watching` : h.device ? `${h.device} is in use` : null)).filter(Boolean)
      const why = ['memory', 'behind', 'cpu'].includes(e.busy?.reason ?? '') ? 'The server has no room to convert another video now.' : 'The server is busy converting another video.'
      return who.length ? `${why} ${who.join('. ')}.` : why
    }
    if (e.code === 'unavailable') return 'The disk holding this file is away.'
    if (e.code === 'not_found') return 'This file is no longer on the server.'
    if (e.reason === 'dolby_vision') return "This browser can't play this video as it is, and the server can't convert it: it is in a kind of Dolby Vision with colours of its own."
    if (e.code === 'unsupported') return "The server can't convert this video for this browser."
    if (e.code === 'encode_failed') return "The server couldn't convert this video."
    if (e.code === 'unreachable') return "Can't reach the server."
    return 'Something went wrong while playing.'
  }

  function retry() {
    bannedVideo = new Set()
    bannedAudio = new Set()
    const at = video?.currentTime ?? 0
    wanted = true
    open(part, at)
  }

  async function begin() {
    const fileId = Number(here.query.get('file')) || undefined
    const fromStart = here.query.get('from') === 'start'
    try {
      if (!source) {
        error = { text: "This browser can't play video here: it has no Media Source Extensions.", code: 'unsupported' }
        return
      }
      const d = await api.item(token, id)
      detail = d
      pageName.text = d.type === 'episode' ? [d.series_title, episodeCode(d)].filter(Boolean).join(' ') : d.title
      const start = startAt(d, { fileId, fromStart })
      if (!start) {
        error = { text: d.type === 'series' || d.type === 'season' || d.type === 'collection' ? 'There is nothing to play here.' : 'This item has no file to play.', code: 'not_found' }
        return
      }
      version = start.version
      duration = version.files.reduce((n, f) => n + (f.duration_ms ?? 0), 0) / 1000
      choice = d.prefs ?? noPrefs
      const f = version.files[start.part]
      const levels = levelsOf(d)
      audioTrack = pickAudio(f, levels)
      subTrack = pickSubtitle(f, levels, audioTrack)
      time = (partStart(version, start.part) + start.atMs) / 1000
      newReporter()
      open(start.part, start.atMs / 1000)
      offerSession()
    } catch (e) {
      loading = false
      error = { text: said(e instanceof ApiError ? e : new ApiError(0, 'unreachable', '')), code: e instanceof ApiError ? e.code : 'unreachable' }
    }
  }

  function togglePlay() {
    if (!video || error) return
    if (video.paused) {
      wanted = true
      video.play().catch(() => (wanted = false))
    } else {
      wanted = false
      video.pause()
    }
  }

  // seek goes to a place in the item, in seconds.
  function seek(to: number) {
    if (!engine || !version) return
    const t = Math.max(0, Math.min(to, duration - 0.5))
    const where = locate(version, t * 1000)
    time = t
    message = ''
    if (where.part !== part) {
      reporter?.change(!wanted)
      open(where.part, where.atMs / 1000)
    } else {
      lastAt = where.atMs / 1000
      engine.seek(lastAt)
    }
  }
  const skip = (by: number) => seek(now() + by)

  function setAudio(a: AudioTrack) {
    menu = null
    if (!engine || !file || a.idx === audioTrack?.idx) return
    audioTrack = a
    message = `Switching to ${[language(a.lang) ?? 'the other track', channels(a.channels, a.layout)].filter(Boolean).join(' ')}…`
    const s = audioSource(file, a)
    if (s) engine.setAudio(s)
    remember(withAudio(choice, a))
  }

  function setSubtitle(pick: SubTrack | 'off' | 'forced') {
    menu = null
    notice = ''
    if (!file) return
    const prefs = withSubtitle(choice, pick, file)
    if (pick === 'off') subTrack = null
    else if (pick === 'forced') subTrack = prefs && pickSubtitle(file, [prefs], audioTrack)
    else subTrack = pick
    remember(prefs)
  }

  // A season keeps the choice made while watching it, and so does its series
  // (section 7.8). A server from before the levels knows only series.
  function remember(prefs: Prefs | null) {
    if (!prefs) return
    choice = prefs
    if (detail?.type !== 'episode') return
    const where = detail.prefs_fallback ? detail.season_id : detail.series_id
    if (where) api.setItemPrefs(token, where, prefs).catch(() => {})
  }

  const audioChoices = $derived.by<Choice[]>(() =>
    file ? audible(file).map((a) => ({ key: String(a.idx), label: audioName(a), on: a.idx === audioTrack?.idx, pick: () => setAudio(a) })) : [],
  )
  const subChoices = $derived.by<Choice[]>(() => {
    if (!file) return []
    const tracks = drawable(file)
    const out: Choice[] = [{ key: 'off', label: 'Off', on: !subTrack, pick: () => setSubtitle('off') }]
    for (const s of tracks) out.push({ key: s.idx !== null ? String(s.idx) : s.external_id!, label: subName(s), on: s === subTrack, pick: () => setSubtitle(s) })
    if (tracks.some((t) => t.forced)) out.push({ key: 'forced', label: 'Forced only', on: false, pick: () => setSubtitle('forced') })
    return out
  })
  const pictures = $derived(!!file && file.subtitles.some((s) => subKind(s) === 'picture'))
  const keptNote = $derived(detail?.type === 'episode' ? rememberedFor(detail) : '')
  const subNote = $derived(
    [keptNote, pictures ? "Picture subtitles can't be shown in the browser yet." : '']
      .filter(Boolean)
      .join(' '),
  )

  function cycleSubtitles() {
    if (!file) return
    const tracks = drawable(file)
    const i = subTrack ? tracks.indexOf(subTrack) : -1
    const n = i + 1 < tracks.length ? tracks[i + 1] : 'off'
    setSubtitle(n)
  }

  function playNext(replace = true) {
    if (!detail?.next) return
    reporter?.stop()
    playItem(detail.next.id, {}, replace)
  }

  function ended() {
    if (!version || !file) return
    if (part + 1 < version.files.length) {
      open(part + 1, 0)
      return
    }
    reporter?.stop()
    if (detail?.next && settings.next && !nextHidden) playNext()
    else leave()
  }

  // The card for the next episode shows over the last 30 seconds.
  async function offerNext() {
    const n = detail?.next
    if (!n || upNext || nextHidden || duration < 60 || duration - time > 30) return
    upNext = { id: n.id, title: [episodeCode({ season: n.season, episode: n.episode }), n.title].filter(Boolean).join(' · '), image: null }
    try {
      const d = await api.item(token, n.id)
      const image = d.images?.thumb
      if (image && upNext?.id === n.id) upNext.image = `/api/v1/img/${image.key}/${image.w[0]}`
    } catch {
      // the card does without a picture
    }
  }

  // The browser's own controls, such as a headset's button or the lock
  // screen's, go the same way as the page's.
  function offerSession() {
    const m = navigator.mediaSession
    if (!m || !detail) return
    m.metadata = new MediaMetadata({ title: subheading || heading, artist: subheading ? heading : '' })
    const act: [MediaSessionAction, (() => void) | null][] = [
      ['play', () => togglePlay()],
      ['pause', () => togglePlay()],
      ['seekbackward', () => skip(-10)],
      ['seekforward', () => skip(30)],
      ['nexttrack', detail.next ? () => playNext() : null],
    ]
    for (const [a, f] of act) {
      try {
        m.setActionHandler(a, f)
      } catch {
        // an action this browser does not have
      }
    }
  }

  let idle: ReturnType<typeof setTimeout> | undefined
  // wake shows the controls, and hides them again after 3 seconds of rest
  // while it plays.
  function wake() {
    controls = true
    clearTimeout(idle)
    idle = setTimeout(() => {
      if (!paused && !menu && !error && !root?.querySelector('.bar:hover, .bar :focus-visible, .top :focus-visible')) controls = false
      else wake()
    }, 3000)
  }

  function toggleFull() {
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {})
    else root?.requestFullscreen?.().catch(() => {})
  }
  const canFull = typeof document !== 'undefined' && !!document.documentElement.requestFullscreen

  function setVolume(v: number) {
    volume = v
    muted = v === 0
    if (video) {
      video.volume = v
      video.muted = muted
    }
    lasting.setItem('runnel.volume', String(v))
  }
  function toggleMute() {
    muted = !muted
    if (video) video.muted = muted
  }

  function keys(e: KeyboardEvent) {
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey) return
    const t = e.target as HTMLElement | null
    const onControl = !!t?.closest('button, input, select, a, [role="slider"], [role="menu"]')
    wake()
    const k = e.key.toLowerCase()
    if (k === ' ' || k === 'k') {
      if (onControl && k === ' ') return
      e.preventDefault()
      togglePlay()
    } else if (k === 'arrowleft' || k === 'arrowright') {
      if (t?.closest('[role="slider"], input, [role="menu"]')) return
      e.preventDefault()
      skip(k === 'arrowleft' ? -10 : 10)
    } else if (k === 'arrowup' || k === 'arrowdown') {
      if (t?.closest('[role="slider"], input, [role="menu"]')) return
      e.preventDefault()
      setVolume(Math.round(Math.min(1, Math.max(0, volume + (k === 'arrowup' ? 0.05 : -0.05))) * 100) / 100)
    } else if (k === 'f') toggleFull()
    else if (k === 'm') toggleMute()
    else if (k === 'c') cycleSubtitles()
    else if (k === 'n') playNext(true)
    else if (k === 'i') statsOpen = !statsOpen
    else if (k === 'escape') {
      if (menu) menu = null
      else if (statsOpen) statsOpen = false
      else if (!document.fullscreenElement) leave()
    }
  }

  // On a touch screen a tap shows or hides the controls, and two taps on a
  // side skip. With a pointer a click plays or pauses, and two go full
  // screen.
  let tapped = 0
  function press(e: PointerEvent) {
    if (menu) {
      menu = null
      return
    }
    if (e.pointerType === 'mouse') {
      if (e.button === 0) togglePlay()
      return
    }
    const nowAt = performance.now()
    const x = e.clientX / window.innerWidth
    if (nowAt - tapped < 300 && (x < 1 / 3 || x > 2 / 3)) {
      skip(x < 1 / 3 ? -10 : 30)
      wake()
    } else if (controls) controls = false
    else wake()
    tapped = nowAt
  }

  // Once a second: the reports, the next episode's card and the stats.
  function tick() {
    if (!video || !version) return
    reporter?.tick(video.paused)
    offerNext()
    if (statsOpen) readStats()
  }

  function readStats() {
    if (!video || !file) return
    const v = videoChoice
    const converted = v && v.v !== 'copy'
    const ten = converted && !v.depth && (file.video?.bit_depth ?? 8) > 8 && v.v !== 'h264'
    const playing = converted ? `Re-encoded to ${codec(v.v)}${ten ? ' 10-bit' : ''}` : audioChoice === 'aac' ? 'Audio re-encoded to AAC' : 'As it is'
    const q = video.getVideoPlaybackQuality?.()
    const rows: [string, string][] = [['Playing', playing]]
    if (converted && encoder) rows.push(['Encoder', encoder])
    if (video.videoWidth) rows.push(['Resolution', `${video.videoWidth} × ${video.videoHeight}`])
    if (q) rows.push(['Dropped frames', `${q.droppedVideoFrames} of ${q.totalVideoFrames}`])
    if (startedIn !== null) rows.push(['Started in', `${Math.round(startedIn)} ms`])
    if (converted) rows.push(['Warmed up', warmed ? 'Yes' : 'No'])
    if (!converted && file.bit_rate) rows.push(['Bit rate', `${(file.bit_rate / 1e6).toFixed(1)} Mb/s`])
    stats = rows
  }

  $effect(() => {
    if (statsOpen) readStats()
  })

  $effect(() => {
    if (nextHidden) upNext = null
  })

  onMount(() => {
    void begin()
    wake()
    const second = setInterval(tick, 1000)
    const full_ = () => (full = !!document.fullscreenElement)
    const gone = () => reporter?.stop(true)
    // A page brought back from the browser's cache is a new playback.
    const back_ = (e: PageTransitionEvent) => {
      if (e.persisted && version && file) newReporter()
    }
    document.addEventListener('fullscreenchange', full_)
    addEventListener('pagehide', gone)
    addEventListener('pageshow', back_)
    return () => {
      clearInterval(second)
      clearTimeout(idle)
      document.removeEventListener('fullscreenchange', full_)
      removeEventListener('pagehide', gone)
      removeEventListener('pageshow', back_)
      reporter?.stop(true)
      engine?.destroy()
      if (document.fullscreenElement) document.exitFullscreen().catch(() => {})
      if (navigator.mediaSession) navigator.mediaSession.metadata = null
    }
  })
</script>

<svelte:window onkeydown={keys} />

<main class="player paper" bind:this={root} class:idle={!controls} onpointermove={(e) => e.pointerType === 'mouse' && wake()}>
  <h1 class="visually-hidden" tabindex="-1">{pageName.text || 'Player'}</h1>
  <!-- The captions are drawn by the page: see Subtitles. -->
  <!-- svelte-ignore a11y_media_has_caption -->
  <video
    bind:this={video}
    playsinline
    onpointerup={press}
    ondblclick={(e) => e.detail > 1 && toggleFull()}
    onplay={() => {
      paused = false
      wake()
      if (!loading) reporter?.change(false)
    }}
    onpause={() => {
      paused = true
      controls = true
      if (!loading && !video!.ended) reporter?.change(true)
    }}
    onplaying={() => {
      waiting = false
      startedIn ??= performance.now() - pressedAt
      reporter?.begin({ pressed_to_loaded_ms: Math.round(loadedIn ?? startedIn), pressed_to_playing_ms: Math.round(startedIn) })
    }}
    onwaiting={() => (waiting = true)}
    onseeked={() => reporter?.change(video!.paused)}
    ontimeupdate={() => {
      if (!loading && !video!.seeking) {
        time = now()
        lastAt = video!.currentTime
      }
      const b = video!.buffered
      const end = b.length ? b.end(b.length - 1) : 0
      held = version ? partStart(version, part) / 1000 + end : end
    }}
    onended={ended}
  ></video>
  <canvas bind:this={hold} class="hold" class:on={holding} aria-hidden="true"></canvas>
  {#if video && file && subTrack}
    {#key `${file.id}:${subTrack.idx}:${subTrack.external_id}`}
      <Subtitles {video} {file} track={subTrack} {token} {settings} raised={controls ? 112 : 0} onfail={() => (notice = "The subtitles couldn't be loaded.")} />
    {/key}
  {/if}

  <div class="top" class:hidden={!controls}>
    <button type="button" class="ibtn" aria-label="Back" title="Back" onclick={leave}><Icon shape={back} /></button>
    <div class="names">
      <p class="t-title-l">{heading}</p>
      {#if subheading}<p class="t-body-m ink2">{subheading}</p>{/if}
    </div>
  </div>

  {#if busyWord && !error}
    <div class="pill t-body-l" role="status"><span class="ring"></span>{busyWord}</div>
  {:else if notice}
    <div class="pill t-body-l" role="status">{notice}</div>
  {/if}

  {#if statsOpen && !error}
    <dl class="stats t-body-m tnum">
      {#each stats as [k, v] (k)}
        <dt class="ink2">{k}</dt>
        <dd>{v}</dd>
      {/each}
    </dl>
  {/if}

  {#if upNext && !error}
    <aside class="next" aria-label="Up next">
      {#if upNext.image}<img src={upNext.image} alt="" />{/if}
      <div>
        <p class="t-label-m ink2">Up next</p>
        <p class="t-title-s">{upNext.title}</p>
        {#if settings.next}<p class="t-body-m ink2 tnum">Starts in {Math.max(0, Math.ceil(duration - time))} s</p>{/if}
        <p class="actions">
          <button type="button" class="pbtn primary t-label-l" onclick={() => playNext(true)}>Play now</button>
          <button type="button" class="pbtn t-label-l" onclick={() => (nextHidden = true)}>Hide</button>
        </p>
      </div>
    </aside>
  {/if}

  {#if error}
    <div class="failed">
      <div class="panel" role="alert">
        <Icon shape={warning} size={32} />
        <p class="t-body-l">{error.text}</p>
        <p class="actions">
          <button type="button" class="pbtn primary t-label-l" onclick={detail && version ? retry : () => location.reload()}>Try again</button>
          <button type="button" class="pbtn t-label-l" onclick={leave}>Back</button>
        </p>
        <p class="t-body-m ink2">{error.code}</p>
      </div>
    </div>
  {/if}

  <div class="bar" class:hidden={!controls || !!error}>
    {#if menu === 'audio'}
      <TrackMenu title="Audio" choices={audioChoices} note={keptNote} onclose={() => (menu = null)} />
    {:else if menu === 'subtitles'}
      <TrackMenu
        title="Subtitles"
        choices={subChoices}
        note={subNote}
        more={{ label: 'Subtitle appearance', run: () => here.go('/settings/subtitles') }}
        onclose={() => (menu = null)}
      />
    {/if}
    <SeekBar position={time} {duration} {held} {chapters} onseek={seek} />
    <div class="row">
      <button type="button" class="ibtn main" aria-label={paused ? 'Play' : 'Pause'} title={paused ? 'Play (Space)' : 'Pause (Space)'} onclick={togglePlay}
        ><Icon shape={paused ? playIcon : pause} size={28} /></button
      >
      <button type="button" class="ibtn" aria-label="Back 10 seconds" title="Back 10 seconds (←)" onclick={() => skip(-10)}><Icon shape={rewind} /></button>
      <button type="button" class="ibtn" aria-label="Forward 30 seconds" title="Forward 30 seconds" onclick={() => skip(30)}><Icon shape={forward} /></button>
      <button type="button" class="ibtn sound" aria-label={muted ? 'Unmute' : 'Mute'} title="Mute (M)" onclick={toggleMute}><Icon shape={muted || volume === 0 ? mute : volumeIcon} /></button>
      <input
        class="volume"
        type="range"
        min="0"
        max="1"
        step="0.05"
        aria-label="Volume"
        value={muted ? 0 : volume}
        oninput={(e) => setVolume(Number(e.currentTarget.value))}
      />
      <span class="time t-body-m tnum">{clockTime(time * 1000)} / {clockTime(duration * 1000)}</span>
      <span class="space"></span>
      {#if audioChoices.length > 1}
        <button type="button" class="ibtn" aria-label="Audio" title="Audio" aria-haspopup="menu" aria-expanded={menu === 'audio'} onclick={() => (menu = menu === 'audio' ? null : 'audio')}
          ><Icon shape={audioIcon} /></button
        >
      {/if}
      {#if file?.subtitles.length}
        <button type="button" class="ibtn" aria-label="Subtitles" title="Subtitles (C)" aria-haspopup="menu" aria-expanded={menu === 'subtitles'} onclick={() => (menu = menu === 'subtitles' ? null : 'subtitles')}
          ><Icon shape={subsIcon} /></button
        >
      {/if}
      {#if detail?.next}
        <button type="button" class="ibtn" aria-label="Next episode" title="Next episode (N)" onclick={() => playNext(true)}><Icon shape={nextIcon} /></button>
      {/if}
      <button type="button" class="ibtn" aria-label="Playback stats" title="Playback stats (I)" aria-pressed={statsOpen} onclick={() => (statsOpen = !statsOpen)}><Icon shape={statsIcon} /></button>
      {#if canFull}
        <button type="button" class="ibtn" aria-label={full ? 'Exit full screen' : 'Full screen'} title="Full screen (F)" onclick={toggleFull}><Icon shape={full ? fullscreenExit : fullscreen} /></button>
      {/if}
    </div>
  </div>
</main>

<style>
  .player {
    position: fixed;
    inset: 0;
    z-index: 20;
    overflow: hidden;
    background: #000;
    color: var(--ink);
    user-select: none;
    -webkit-user-select: none;
  }
  .player.idle {
    cursor: none;
  }
  video,
  .hold {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: contain;
  }
  .hold {
    display: none;
    pointer-events: none;
  }
  .hold.on {
    display: block;
  }
  p {
    margin: 0;
  }
  .top,
  .bar {
    position: absolute;
    left: 0;
    right: 0;
    transition:
      opacity var(--dur-medium),
      visibility var(--dur-medium);
  }
  .hidden {
    opacity: 0;
    visibility: hidden;
  }
  .top {
    top: 0;
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: max(12px, env(safe-area-inset-top)) 16px 48px;
    background: linear-gradient(#000000b3, #00000000);
    color: var(--on-image);
    pointer-events: none;
  }
  .top button {
    pointer-events: auto;
  }
  .names {
    min-width: 0;
  }
  .names p {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .top .ink2 {
    color: var(--on-image-2);
  }
  .bar {
    bottom: 0;
    padding: 32px 16px max(12px, env(safe-area-inset-bottom));
    background: linear-gradient(#00000000, #000000c7);
    color: var(--on-image);
  }
  .row {
    display: flex;
    align-items: center;
    gap: var(--space-1);
  }
  .space {
    flex: 1;
  }
  .time {
    padding: 0 var(--space-3);
    white-space: nowrap;
  }
  .ibtn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: var(--ibtn-web);
    height: var(--ibtn-web);
    flex: none;
    border: 0;
    border-radius: 50%;
    padding: 0;
    background: transparent;
    color: var(--on-image);
    cursor: pointer;
  }
  .ibtn.main {
    width: 48px;
    height: 48px;
  }
  .ibtn:hover {
    background: #ffffff1f;
  }
  .ibtn[aria-expanded='true'],
  .ibtn[aria-pressed='true'] {
    background: #ffffff33;
  }
  .volume {
    width: 96px;
    accent-color: var(--progress);
  }
  .pill {
    position: absolute;
    left: 50%;
    bottom: 128px;
    transform: translateX(-50%);
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: 8px 16px;
    border-radius: var(--radius-full);
    background: var(--surface-0);
    white-space: nowrap;
    pointer-events: none;
  }
  .ring {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    border: 2px solid var(--outline-2);
    border-top-color: var(--primary);
    animation: turn 900ms linear infinite;
  }
  @keyframes turn {
    to {
      transform: rotate(1turn);
    }
  }
  .stats {
    position: absolute;
    top: 72px;
    right: 16px;
    display: grid;
    grid-template-columns: auto auto;
    gap: 2px 16px;
    margin: 0;
    padding: 12px 16px;
    border-radius: var(--radius-m);
    background: color-mix(in srgb, var(--surface-1) 94%, transparent);
  }
  .stats dd {
    margin: 0;
  }
  .next {
    position: absolute;
    right: 16px;
    bottom: 128px;
    display: flex;
    gap: var(--space-4);
    max-width: min(420px, calc(100vw - 32px));
    padding: 12px;
    border-radius: var(--radius-m);
    background: var(--surface-0);
  }
  .next img {
    width: 144px;
    aspect-ratio: 16 / 9;
    object-fit: cover;
    border-radius: var(--radius-s);
    align-self: flex-start;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-top: var(--space-2);
  }
  .pbtn {
    min-height: var(--btn-h-web);
    padding: 0 var(--space-5);
    border: 0;
    border-radius: var(--radius-full);
    background: var(--surface-3);
    color: var(--ink);
    cursor: pointer;
  }
  .pbtn.primary {
    background: var(--primary);
    color: var(--on-primary);
  }
  .failed {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 16px;
    background: var(--scrim);
  }
  .panel {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-3);
    max-width: 440px;
    padding: var(--space-6);
    border-radius: var(--radius-l);
    background: var(--surface-1);
    text-align: center;
  }
  @media (max-width: 599px), (pointer: coarse) {
    .volume {
      display: none;
    }
    .ibtn {
      width: 44px;
      height: 44px;
    }
  }
  @media (max-width: 599px) {
    /* A phone has its own volume buttons, and one line for the rest. */
    .row {
      flex-wrap: wrap;
      gap: 0;
    }
    .sound {
      display: none;
    }
    .ibtn:not(.main) {
      width: 40px;
    }
    .time {
      order: -1;
      flex-basis: 100%;
      padding: 0 var(--space-1) var(--space-1);
    }
    .space {
      flex: 1;
    }
    .next {
      left: 16px;
    }
    .next img {
      width: 96px;
    }
  }
</style>
