<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A library as a tile: its icon, its name, how much it holds. -->
<script lang="ts">
  import Tile from './Tile.svelte'
  import { kindIcon, libraryCount } from '../lib/words.ts'
  import type { Library } from '../lib/api.ts'

  let { library }: { library: Library } = $props()
</script>

<Tile href="/library/{library.id}" icon={kindIcon(library.kind)} name={library.name} line={libraryCount(library)} />
