<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- One of the design system's icons, in the colour of the text around it.
     Without a label it is decoration, and hidden from screen readers. -->
<script lang="ts">
  import type { Shape } from '../lib/icons.ts'

  let { shape, size = 24, label }: { shape: Shape; size?: number; label?: string } = $props()
</script>

<svg
  viewBox="0 0 24 24"
  width={size}
  height={size}
  fill="none"
  stroke="currentColor"
  stroke-width="2"
  stroke-linecap="round"
  stroke-linejoin="round"
  focusable="false"
  role={label ? 'img' : undefined}
  aria-label={label}
  aria-hidden={label ? undefined : 'true'}
>
  {#each shape as [tag, attrs], i (i)}
    <svelte:element this={tag} xmlns="http://www.w3.org/2000/svg" {...attrs} />
  {/each}
</svg>

<style>
  svg {
    display: block;
    flex: none;
  }
</style>
