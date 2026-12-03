<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A number at a glance: its label, its value with a unit, a meter where it
     has a limit, and a line under it. -->
<script lang="ts">
  let {
    label,
    value,
    unit,
    meter,
    line,
  }: {
    label: string
    value: string
    unit?: string
    meter?: { value: number; max: number; warn: boolean }
    line?: string
  } = $props()
  const share = $derived(meter && meter.max > 0 ? Math.min(100, Math.round((meter.value / meter.max) * 100)) : 0)
</script>

<div class="stat">
  <span class="label">{label}</span>
  <span class="value">{value}{#if unit}<small>{unit}</small>{/if}</span>
  {#if meter}
    <span
      class="meter"
      class:warn={meter.warn}
      role="meter"
      aria-label={label}
      aria-valuemin="0"
      aria-valuemax={meter.max}
      aria-valuenow={meter.value}
      aria-valuetext="{value}{unit ? ' ' + unit : ''}"><i style:width="{share}%"></i></span
    >
  {/if}
  {#if line}<span class="line">{line}</span>{/if}
</div>

<style>
  .stat {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
    padding: 16px 20px;
    border-radius: var(--radius-m);
    background: var(--surface-1);
    color: var(--ink);
  }
  .label {
    font-size: 13px;
    line-height: 18px;
    font-weight: 500;
    color: var(--ink-2);
  }
  .value {
    font-size: 28px;
    line-height: 34px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
  small {
    margin-left: 4px;
    font-size: 14px;
    line-height: 20px;
    font-weight: 500;
    color: var(--ink-2);
  }
  .meter {
    display: block;
    height: 8px;
    border-radius: 4px;
    background: var(--surface-4);
    overflow: hidden;
  }
  .meter i {
    display: block;
    height: 100%;
    border-radius: inherit;
    background: var(--primary);
  }
  .meter.warn i {
    background: var(--warn);
  }
  .line {
    font-size: 13px;
    line-height: 18px;
    color: var(--ink-2);
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }
</style>
