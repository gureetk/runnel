<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A row that opens a page: an icon, a line and one under it, a chevron. -->
<script lang="ts">
  import type { Snippet } from 'svelte'
  import Icon from './Icon.svelte'
  import { chevR, type Shape } from '../lib/icons.ts'

  let { href, icon, title, children }: { href: string; icon: Shape; title: string; children?: Snippet } = $props()
</script>

<a class="item" class:two={!!children} {href}>
  <span class="lead"><Icon shape={icon} /></span>
  <span class="text">
    <span class="t-body-l">{title}</span>
    {#if children}<span class="t-body-m sub">{@render children()}</span>{/if}
  </span>
  <span class="trail"><Icon shape={chevR} /></span>
</a>

<style>
  .item {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-4);
    min-height: 48px;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-s);
    color: var(--ink);
    text-decoration: none;
  }
  .two {
    min-height: 64px;
  }
  .item::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: currentColor;
    opacity: 0;
    transition: opacity var(--dur-short);
  }
  .item:hover::before {
    opacity: var(--state-hover);
  }
  .item:active::before {
    opacity: var(--state-pressed);
  }
  .item:focus-visible {
    outline-offset: -3px;
  }
  .lead,
  .trail {
    display: flex;
    flex: none;
    color: var(--ink-2);
  }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .sub {
    color: var(--ink-2);
  }
</style>
