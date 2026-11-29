<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A server that no one has set up yet. The first run in the browser replaces
     this page (docs/18-web-interface.md). -->
<script lang="ts">
  import EmptyState from '../components/EmptyState.svelte'
</script>

<main class="page">
  <EmptyState title="This server is not set up yet">
    Make its first person on the server with runnel user add, then sign in here.
  </EmptyState>
</main>

<style>
  .page {
    padding: var(--space-4);
  }
</style>
