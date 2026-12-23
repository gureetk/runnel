<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- How an admin updates this server, as it was installed and as the
     version it runs needs, with each command kept on one line. -->
<script lang="ts">
  import type { UpdateState } from '../../lib/api.ts'
  import { howToUpdate } from '../../lib/serveradmin.ts'

  let { install, current, newest }: { install: UpdateState['install']; current: string; newest: string | null } = $props()
</script>

{#each howToUpdate(install, current, newest ?? '') as part, i (i)}{#if 'code' in part}<code>{part.code}</code>{:else}{part.text}{/if}{/each}

<style>
  code {
    font-family: ui-monospace, 'SF Mono', Menlo, Consolas, monospace;
    font-size: 0.92em;
    white-space: nowrap;
  }
</style>
