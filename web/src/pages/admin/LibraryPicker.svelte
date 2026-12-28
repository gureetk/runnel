<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Which libraries a person may see: an "All libraries" switch (which
     includes libraries added later), and a checkbox for each library under
     it. Shared by Add a person and Libraries… on People and devices
     (docs/18-web-interface.md, section 5). -->
<script lang="ts">
  import Switch from '../../components/Switch.svelte'
  import type { AdminLibrary } from '../../lib/api.ts'
  import { kindName } from '../../lib/libraryadmin.ts'

  let {
    libraries,
    all = $bindable(true),
    chosen = $bindable<number[]>([]),
  }: {
    libraries: Pick<AdminLibrary, 'id' | 'name' | 'kind'>[]
    all?: boolean
    chosen?: number[]
  } = $props()

  function toggle(id: number) {
    if (chosen.includes(id)) chosen = chosen.filter((x) => x !== id)
    else chosen = [...chosen, id]
  }
</script>

<div class="picker">
  <Switch label="All libraries" flush bind:on={all}>Includes libraries added later.</Switch>
  {#if libraries.length}
    <fieldset class="list" disabled={all}>
      <legend class="visually-hidden">Libraries</legend>
      {#each libraries as l (l.id)}
        <label class="row" class:disabled={all}>
          <input type="checkbox" checked={all || chosen.includes(l.id)} disabled={all} onchange={() => toggle(l.id)} />
          <span class="text">
            <span class="t-body-l name">{l.name}</span>
            <span class="t-body-s ink2">{kindName(l.kind)}</span>
          </span>
        </label>
      {/each}
    </fieldset>
  {:else}
    <p class="t-body-m ink2">There are no libraries yet.</p>
  {/if}
</div>

<style>
  .picker {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .list {
    border: 0;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .row {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 44px;
    padding: var(--space-2) var(--space-3);
    border-radius: var(--radius-s);
    cursor: pointer;
  }
  .row::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: currentColor;
    opacity: 0;
    transition: opacity var(--dur-short);
    pointer-events: none;
  }
  .row:hover:not(.disabled)::before {
    opacity: var(--state-hover);
  }
  .row.disabled {
    opacity: var(--state-disabled);
    cursor: default;
  }
  input[type='checkbox'] {
    position: relative;
    flex: none;
    width: 18px;
    height: 18px;
    margin: 0;
    accent-color: var(--primary);
    cursor: inherit;
  }
  .text {
    position: relative;
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .name {
    overflow-wrap: anywhere;
  }
  p {
    margin: 0;
  }
</style>
