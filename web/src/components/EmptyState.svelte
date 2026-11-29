<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Nothing to show: the one-colour mark, a title, one sentence, at most one action. -->
<script lang="ts">
  import type { Snippet } from 'svelte'
  import mark from '../brand/runnel-mark-mono.svg'

  let { title, heading = 'h1', children, action }: { title: string; heading?: 'h1' | 'h2'; children?: Snippet; action?: Snippet } = $props()
</script>

<div class="empty">
  <span class="mark" style:--mark="url({mark})" aria-hidden="true"></span>
  <svelte:element this={heading} class="t-title-m" tabindex="-1">{title}</svelte:element>
  {#if children}<p class="t-body-m ink2">{@render children()}</p>{/if}
  {#if action}{@render action()}{/if}
</div>

<style>
  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-3);
    max-width: 420px;
    margin: var(--space-16) auto;
    text-align: center;
  }
  .mark {
    width: 64px;
    height: 64px;
    background: var(--ink-2);
    opacity: 0.5;
    mask: var(--mark) center / contain no-repeat;
    -webkit-mask: var(--mark) center / contain no-repeat;
  }
</style>
