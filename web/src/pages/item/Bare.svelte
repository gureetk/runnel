<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The top of a film or a series without details yet: Back, a plain tile
     where its poster would be, and beside it what the page gives. -->
<script lang="ts">
  import type { Snippet } from 'svelte'
  import Art from '../../components/Art.svelte'
  import IconButton from '../../components/IconButton.svelte'
  import { back } from '../../lib/icons.ts'
  import { here } from '../../lib/location.svelte.ts'

  let { away, children }: { away: boolean; children: Snippet } = $props()
</script>

<div class="bar"><IconButton icon={back} label="Back" onclick={() => here.back()} /></div>
<div class="bare">
  <span class="tile"><Art image={undefined} ratio="2 / 3" sizes="200px" title="" {away} /></span>
  {@render children()}
</div>

<style>
  .bar {
    margin: -8px 0 var(--space-4) -8px;
  }
  .bare {
    display: flex;
    gap: 40px;
    align-items: flex-start;
  }
  .tile {
    width: 200px;
    flex: none;
  }
  @media (max-width: 599px) {
    .bare {
      flex-direction: column;
      gap: var(--space-4);
    }
    .tile {
      width: 120px;
    }
  }
</style>
