<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The subtitle track shown over the video. A plain one is drawn by the
     page, in the person's size and place, with any script the browser has
     fonts for. A styled one keeps its look and is drawn by libass, which is
     fetched when the first is shown (docs/05-playback.md, section 13). -->
<script lang="ts">
  import CueLines from '../../components/CueLines.svelte'
  import type { MediaFile } from '../../lib/api.ts'
  import { lifts, sizes, type Settings } from '../../lib/player/appearance.ts'
  import { subKind, type SubTrack } from '../../lib/player/pick.ts'
  import { cuesAt, parseCues, restyle, type Cue } from '../../lib/player/subs.ts'
  import { fileFonts, trackText } from '../../lib/player/tracks.ts'

  let {
    video,
    file,
    track,
    token,
    settings,
    raised = 0,
    onfail,
  }: {
    video: HTMLVideoElement
    file: MediaFile
    track: SubTrack
    token: string
    settings: Settings
    raised?: number // pixels the controls take at the bottom
    onfail: () => void
  } = $props()

  let cues = $state.raw<Cue[] | null>(null)
  let shown = $state.raw<Cue[]>([])
  let box = $state({ left: 0, top: 0, width: 0, height: 0 })

  $effect(() => {
    const t = track
    const f = file
    const style = { scale: sizes[settings.size], lift: lifts[settings.position] }
    const control = new AbortController()
    let drawn: { destroy: () => Promise<void> } | null = null
    cues = null
    shown = []
    ;(async () => {
      const text = await trackText(token, f, t, control.signal)
      if (subKind(t) === 'plain') {
        if (!control.signal.aborted) cues = parseCues(text)
        return
      }
      const [styled, fonts] = await Promise.all([import('../../lib/player/styled.ts'), fileFonts(token, f, control.signal)])
      if (!control.signal.aborted) drawn = styled.draw(video, restyle(text, style.scale, style.lift), fonts)
    })().catch(() => {
      if (!control.signal.aborted) onfail()
    })
    return () => {
      control.abort()
      drawn?.destroy().catch(() => {})
    }
  })

  // The picture within the element, which is letterboxed to keep its shape.
  function measure() {
    const { clientWidth: w, clientHeight: h, videoWidth, videoHeight, offsetLeft, offsetTop } = video
    const ratio = videoWidth && videoHeight ? videoWidth / videoHeight : w / h
    const width = Math.min(w, h * ratio)
    const height = width / ratio
    box = { left: offsetLeft + (w - width) / 2, top: offsetTop + (h - height) / 2, width, height }
  }

  $effect(() => {
    if (!cues) return
    measure()
    const seen = new ResizeObserver(measure)
    seen.observe(video)
    video.addEventListener('loadedmetadata', measure)
    let frame = 0
    const look = () => {
      const now = cuesAt(cues!, video.currentTime)
      if (now.length !== shown.length || now.some((c, i) => c !== shown[i])) shown = now
      frame = requestAnimationFrame(look)
    }
    look()
    return () => {
      cancelAnimationFrame(frame)
      seen.disconnect()
      video.removeEventListener('loadedmetadata', measure)
    }
  })

  // Letters follow the picture's height, down to what can still be read on a
  // phone held upright.
  const size = $derived(Math.max(14, box.height * 0.042) * sizes[settings.size])
  const bottom = $derived(Math.max(box.height * (0.05 + lifts[settings.position]), raised - (video.clientHeight - box.top - box.height)))
</script>

{#if cues && shown.length}
  {#each [true, false] as top (top)}
    {@const lines = shown.filter((c) => c.top === top)}
    {#if lines.length}
      <div
        class="place"
        style:left="{box.left}px"
        style:width="{box.width}px"
        style:font-size="{size}px"
        style:top={top ? `${box.top + box.height * 0.05}px` : null}
        style:bottom={top ? null : `${video.clientHeight - box.top - box.height + bottom}px`}
      >
        <CueLines lines={lines.map((c) => c.runs)} box={settings.box} />
      </div>
    {/if}
  {/each}
{/if}

<style>
  .place {
    position: absolute;
    pointer-events: none;
  }
</style>
