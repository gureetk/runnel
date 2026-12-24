<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The lines of plain subtitles, as the page draws them: white with a black
     edge, or on a dark box. Its parent places it and sets its size of
     letters: over the video, and in the preview in Settings. -->
<script lang="ts">
  import type { Run } from '../lib/player/subs.ts'

  let { lines, box }: { lines: Run[][]; box: boolean } = $props()
</script>

<div class="cues" class:box>
  {#each lines as runs, i (i)}
    <p><span>{#each runs as r, j (j)}{#if r.italic}<i>{r.text}</i>{:else}{r.text}{/if}{/each}</span></p>
  {/each}
</div>

<style>
  .cues {
    display: flex;
    flex-direction: column;
    align-items: center;
    padding: 0 4%;
    font-family: var(--font-sans);
    font-weight: 600;
    line-height: 1.2;
    text-align: center;
    color: #ffffff;
    text-shadow:
      -0.08em 0 #000,
      0.08em 0 #000,
      0 -0.08em #000,
      0 0.08em #000,
      -0.06em -0.06em #000,
      0.06em -0.06em #000,
      -0.06em 0.06em #000,
      0.06em 0.06em #000;
  }
  p {
    margin: 0;
  }
  span {
    white-space: pre-line;
  }
  .box {
    text-shadow: none;
  }
  .box span {
    padding: 0 0.3em;
    background: #000000bf;
    box-decoration-break: clone;
    -webkit-box-decoration-break: clone;
  }
</style>
