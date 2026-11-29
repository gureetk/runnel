<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- How far something has got: a bar, with its words for screen readers. -->
<script lang="ts">
  let { value, max, label }: { value: number; max: number; label: string } = $props()
  const share = $derived(max > 0 ? Math.min(100, (value / max) * 100) : 0)
</script>

<span class="bar" role="progressbar" aria-label={label} aria-valuemin="0" aria-valuemax={max} aria-valuenow={value}>
  <i style:width="{share}%"></i>
</span>

<style>
  .bar {
    display: block;
    width: 100%;
    max-width: 520px;
    height: 4px;
    border-radius: var(--radius-full);
    background: var(--outline-2);
    overflow: hidden;
  }
  i {
    display: block;
    height: 100%;
    background: var(--primary);
    border-radius: inherit;
    transition: width var(--dur-medium);
  }
</style>
