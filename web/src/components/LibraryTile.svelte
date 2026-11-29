<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A library as a tile: its icon, its name, how much it holds. -->
<script lang="ts">
  import Icon from './Icon.svelte'
  import { chevR } from '../lib/icons.ts'
  import { kindIcon, libraryCount } from '../lib/words.ts'
  import type { Library } from '../lib/api.ts'

  let { library }: { library: Library } = $props()
</script>

<a class="tile" href="/library/{library.id}">
  <Icon shape={kindIcon(library.kind)} />
  <span class="text">
    <span class="t-title-s name">{library.name}</span>
    <span class="t-body-m ink2">{libraryCount(library)}</span>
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
