<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- File details: everything known about an item's files, by version, in
     a dialog (FactsTable). With several versions, a radio list of them
     comes first and chooses which one the sections describe. -->
<script lang="ts">
  import Banner from './Banner.svelte'
  import Button from './Button.svelte'
  import Dialog from './Dialog.svelte'
  import type { MediaFile } from '../lib/api.ts'
  import { details, versionName, versions } from '../lib/facts.ts'

  let {
    open = $bindable(false),
    files,
    version = $bindable(0),
  }: { open?: boolean; files: MediaFile[] | null; version?: number } = $props()

  const all = $derived(versions(files ?? []))
  const chosen = $derived(all[version] ?? all[0])
  const sections = $derived(chosen ? details(chosen.files[0]) : [])
  const away = $derived(!!chosen && chosen.files.some((f) => !f.available))
  const name = `version-${Math.random().toString(36).slice(2, 8)}`
</script>

<Dialog bind:open title="File details" width={560}>
  {#if !files}
    <p class="t-body-m muted">Reading the file's details…</p>
  {:else if !all.length}
    <p class="t-body-m muted">No file is known for this item.</p>
  {:else}
    {#if away}<Banner>The disk holding this file is away.</Banner>{/if}
    <div class="facts">
      {#if all.length > 1}
        <fieldset class="sec">
          <legend class="h t-title-s">Version</legend>
          {#each all as v, i (i)}
            <label class="li">
              <input type="radio" {name} value={i} bind:group={version} />
              <span class="radio" aria-hidden="true"></span>
              <span class="text">
                <span class="t-body-l">{versionName(v, i)}</span>
                <span class="t-body-m muted">{v.line}</span>
              </span>
            </label>
          {/each}
        </fieldset>
      {/if}
      {#each sections as s (s.heading)}
        <section class="sec">
          <h3 class="h t-title-s">{s.heading}</h3>
          <dl>
            {#each s.rows as [k, v], i (i)}
              <div class="row t-body-m"><dt>{k}</dt><dd>{v}</dd></div>
            {/each}
          </dl>
        </section>
      {/each}
      {#if chosen && chosen.files.length > 1}
        <p class="t-body-m muted">In {chosen.files.length} parts, played one after another. The facts are of the first.</p>
      {/if}
    </div>
  {/if}
  {#snippet actions()}
    <Button variant="text" onclick={() => (open = false)}>Close</Button>
  {/snippet}
</Dialog>

<style>
  .facts {
    display: flex;
    flex-direction: column;
  }
  .sec {
    margin: 0;
    padding: 12px 0;
    border: 0;
    border-top: 1px solid var(--outline-2);
    min-width: 0;
  }
  .sec:first-child {
    border-top: 0;
    padding-top: 0;
  }
  .h {
    margin: 0 0 6px;
    padding: 0;
    color: var(--ink-2);
  }
  dl {
    margin: 0;
  }
  .row {
    display: grid;
    grid-template-columns: 120px 1fr;
    gap: 12px;
    padding: 3px 0;
    font-variant-numeric: tabular-nums;
  }
  dt {
    color: var(--ink-2);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .muted {
    margin: 0;
    color: var(--ink-2);
  }
  .li {
    position: relative;
    display: flex;
    align-items: center;
    gap: 16px;
    min-height: 64px;
    padding: 8px 16px;
    border-radius: var(--radius-s);
    cursor: pointer;
  }
  .li:hover {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
  .li input {
    position: absolute;
    opacity: 0;
    pointer-events: none;
  }
  .li:has(input:focus-visible) {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: -3px;
  }
  .radio {
    position: relative;
    width: 20px;
    height: 20px;
    flex: none;
    border-radius: 50%;
    border: 2px solid var(--outline);
  }
  .li:has(input:checked) .radio {
    border-color: var(--primary);
  }
  .li:has(input:checked) .radio::after {
    content: '';
    position: absolute;
    inset: 3px;
    border-radius: 50%;
    background: var(--primary);
  }
  .text {
    display: flex;
    flex-direction: column;
  }
</style>
