<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- What a card's picture carries: the played mark or a count of what is new,
     whether its file is away, and how far it has been played. -->
<script lang="ts">
  import Icon from './Icon.svelte'
  import { check, diskOff } from '../lib/icons.ts'

  let { played = false, fresh = 0, away = false, progress = null }: { played?: boolean; fresh?: number; away?: boolean; progress?: number | null } = $props()
</script>

{#if away}
  <span class="badge away" title="Its file is away"><Icon shape={diskOff} size={16} /></span>
{:else if played}
  <span class="badge icon" title="Played"><Icon shape={check} size={16} /></span>
{:else if fresh}
  <span class="badge">{fresh} new</span>
{/if}
{#if progress !== null}
  <span class="progress"><i style:width="{progress * 100}%"></i></span>
{/if}

<style>
  .badge {
    position: absolute;
    z-index: 2;
    top: 8px;
    right: 8px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 24px;
    height: 24px;
    padding: 0 8px;
    border-radius: var(--radius-full);
    background: var(--primary);
    color: var(--on-primary);
    font-size: 12px;
    line-height: 16px;
    font-weight: 600;
  }
  .badge.icon,
  .badge.away {
    width: 24px;
    padding: 0;
  }
  .badge.icon :global(svg) {
    stroke-width: 2.5;
  }
  .badge.away {
    background: var(--surface-4);
    color: var(--ink);
  }
  .progress {
    position: absolute;
    z-index: 2;
    left: 8px;
    right: 8px;
    bottom: 8px;
    height: 4px;
    border-radius: var(--radius-full);
    background: var(--progress-track);
    overflow: hidden;
  }
  .progress i {
    display: block;
    height: 100%;
    background: var(--progress);
    border-radius: inherit;
  }
</style>
