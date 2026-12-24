<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The player's seek bar: what is played, what is held, the chapter marks,
     and a bubble with the time and the chapter's title while it is pointed
     at or dragged. A slider for the keyboard: the arrows move 10 seconds,
     Home and End go to the ends. A drag seeks when it is let go. -->
<script lang="ts">
  import { clockTime } from '../../lib/facts.ts'

  let {
    position,
    duration,
    held,
    chapters = [],
    onseek,
  }: {
    position: number // seconds
    duration: number
    held: number // to which second what follows the position is held
    chapters?: { start_ms: number; title: string | null }[]
    onseek: (to: number) => void
  } = $props()

  let bar = $state<HTMLDivElement>()
  let drag = $state<number | null>(null)
  let point = $state<number | null>(null)

  const share = (t: number) => (duration > 0 ? Math.min(100, Math.max(0, (t / duration) * 100)) : 0)
  const shown = $derived(drag ?? position)
  const bubble = $derived(drag ?? point)
  const chapter = $derived(bubble === null ? null : (chapters.filter((c) => c.start_ms / 1000 <= bubble).at(-1)?.title ?? null))

  function at(e: PointerEvent) {
    const r = bar!.getBoundingClientRect()
    return Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)) * duration
  }

  function down(e: PointerEvent) {
    if (e.button !== 0) return
    bar!.setPointerCapture(e.pointerId)
    drag = at(e)
  }
  function move(e: PointerEvent) {
    const t = at(e)
    if (drag !== null) drag = t
    point = t
  }
  function up() {
    if (drag !== null) onseek(drag)
    drag = null
  }

  function keys(e: KeyboardEvent) {
    const to =
      e.key === 'ArrowLeft' || e.key === 'ArrowDown' ? position - 10
      : e.key === 'ArrowRight' || e.key === 'ArrowUp' ? position + 10
      : e.key === 'Home' ? 0
      : e.key === 'End' ? duration - 5
      : null
    if (to === null) return
    e.preventDefault()
    e.stopPropagation()
    onseek(to)
  }
</script>

<div
  class="seek"
  class:dragging={drag !== null}
  bind:this={bar}
  role="slider"
  tabindex="0"
  aria-label="Position"
  aria-valuemin="0"
  aria-valuemax={Math.round(duration)}
  aria-valuenow={Math.round(shown)}
  aria-valuetext="{clockTime(shown * 1000)} of {clockTime(duration * 1000)}"
  onpointerdown={down}
  onpointermove={move}
  onpointerup={up}
  onpointercancel={() => (drag = null)}
  onpointerleave={() => (point = null)}
  onkeydown={keys}
>
  <div class="track">
    <div class="held" style:width="{share(Math.max(held, shown))}%"></div>
    <div class="played" style:width="{share(shown)}%"></div>
    {#each chapters as c, i (i)}
      {#if c.start_ms > 0}<div class="mark" style:left="{share(c.start_ms / 1000)}%"></div>{/if}
    {/each}
  </div>
  <div class="thumb" style:left="{share(shown)}%"></div>
  {#if bubble !== null}
    <div class="bubble t-body-m tnum" style:left="clamp(60px, {share(bubble)}%, calc(100% - 60px))">
      {clockTime(bubble * 1000)}{#if chapter}<span class="ink2">{chapter}</span>{/if}
    </div>
  {/if}
</div>

<style>
  .seek {
    position: relative;
    display: flex;
    align-items: center;
    height: 24px;
    cursor: pointer;
    touch-action: none;
  }
  .seek:focus-visible {
    outline: none;
  }
  .track {
    position: relative;
    width: 100%;
    height: 4px;
    border-radius: var(--radius-full);
    background: color-mix(in srgb, var(--on-image) 30%, transparent);
    overflow: hidden;
  }
  .held,
  .played {
    position: absolute;
    top: 0;
    bottom: 0;
    left: 0;
  }
  .held {
    background: color-mix(in srgb, var(--on-image) 50%, transparent);
  }
  .played {
    background: var(--progress);
  }
  .mark {
    position: absolute;
    top: 0;
    bottom: 0;
    width: 2px;
    margin-left: -1px;
    background: #000000b3;
  }
  .thumb {
    position: absolute;
    top: 50%;
    width: 12px;
    height: 12px;
    border-radius: 50%;
    background: var(--progress);
    transform: translate(-50%, -50%);
    pointer-events: none;
  }
  .seek:hover .track,
  .seek:focus-visible .track,
  .dragging .track {
    height: 6px;
  }
  .seek:focus-visible .thumb,
  .dragging .thumb {
    width: 20px;
    height: 20px;
    box-shadow: 0 0 0 3px var(--focus);
  }
  .bubble {
    position: absolute;
    bottom: 26px;
    transform: translateX(-50%);
    display: flex;
    flex-direction: column;
    align-items: center;
    max-width: 260px;
    padding: 6px 10px;
    border-radius: var(--radius-s);
    background: var(--surface-0);
    color: var(--ink);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    pointer-events: none;
  }
</style>
