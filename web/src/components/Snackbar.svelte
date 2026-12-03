<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The snackbar at the foot of the page, bottom centre, above the bottom
     bar under 600 px. A screen reader reads it as it appears. -->
<script lang="ts">
  import { snack } from '../lib/snack.svelte.ts'

  function act() {
    const a = snack.current?.action
    snack.hide()
    a?.run()
  }
</script>

<div class="place" role="status" aria-live="polite">
  {#if snack.current}
    <!-- Holding the pointer over it keeps it on screen; it is not a control. -->
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div
      class="snack"
      onpointerenter={() => snack.hold()}
      onpointerleave={() => snack.wait()}
      onfocusin={() => snack.hold()}
      onfocusout={() => snack.wait()}
    >
      <span class="t-body-m">{snack.current?.text}</span>
      {#if snack.current?.action}
        <button type="button" class="act" onclick={act}>{snack.current?.action?.label}</button>
      {/if}
    </div>
  {/if}
</div>

<style>
  .place {
    position: fixed;
    left: var(--web-rail);
    right: 0;
    bottom: var(--space-6);
    z-index: 40;
    display: flex;
    justify-content: center;
    pointer-events: none;
  }
  .snack {
    display: inline-flex;
    align-items: center;
    gap: var(--space-4);
    min-height: 48px;
    max-width: calc(100vw - 32px);
    padding: 12px 8px 12px 16px;
    border-radius: var(--radius-s);
    background: var(--inverse);
    color: var(--on-inverse);
    pointer-events: auto;
  }
  .act {
    height: 36px;
    padding: 0 12px;
    border: 0;
    border-radius: var(--radius-full);
    background: transparent;
    color: var(--inverse-primary);
    font: inherit;
    font-weight: 600;
    cursor: pointer;
  }
  .act:hover {
    background: color-mix(in srgb, var(--inverse-primary) 12%, transparent);
  }
  @media (max-width: 599px) {
    .place {
      left: 0;
      bottom: calc(80px + var(--space-2));
    }
  }
</style>
