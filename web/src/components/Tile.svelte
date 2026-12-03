<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A place to go as a tile: an icon, a name, how much it holds, and a
     chevron. A library on Home, or a folder of home videos (A3). -->
<script lang="ts">
  import Icon from './Icon.svelte'
  import { chevR, type Shape } from '../lib/icons.ts'

  let { href, icon, name, line }: { href: string; icon: Shape; name: string; line: string } = $props()
</script>

<a class="tile" {href}>
  <Icon shape={icon} />
  <span class="text">
    <span class="t-title-s name">{name}</span>
    <span class="t-body-m ink2">{line}</span>
  </span>
  <Icon shape={chevR} size={20} />
</a>

<style>
  .tile {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-4);
    width: 300px;
    max-width: 100%;
    height: 72px;
    padding: 0 var(--space-4);
    border-radius: var(--radius-m);
    background: var(--surface-1);
    color: var(--ink);
    text-decoration: none;
  }
  .tile:hover {
    background: var(--surface-2);
  }
  .text {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
  }
  .name {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
</style>
