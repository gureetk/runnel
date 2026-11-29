<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Rows of the same things on surface-1, a column each. Under 600 px each
     row is a block, every cell with its column's name before it. -->
<script lang="ts" generics="T">
  import type { Snippet } from 'svelte'

  let {
    label,
    columns,
    rows,
    cell,
  }: {
    label: string
    columns: readonly { key: string; label: string; num?: boolean }[]
    rows: readonly T[]
    cell: Snippet<[T, string]>
  } = $props()
</script>

<div class="wrap">
  <table aria-label={label}>
    <thead>
      <tr>
        {#each columns as c (c.key)}<th scope="col" class:num={c.num}>{c.label}</th>{/each}
      </tr>
    </thead>
    <tbody>
      {#each rows as r, i (i)}
        <tr>
          {#each columns as c (c.key)}<td class:num={c.num} data-label={c.label}><div>{@render cell(r, c.key)}</div></td>{/each}
        </tr>
      {/each}
    </tbody>
  </table>
</div>

<style>
  .wrap {
    border-radius: var(--radius-m);
    background: var(--surface-1);
    overflow: hidden;
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th {
    font-size: 12px;
    line-height: 16px;
    font-weight: 600;
    letter-spacing: 0.02em;
    color: var(--ink-2);
    text-align: left;
    padding: 12px 16px;
    border-bottom: var(--hairline) solid var(--outline-2);
    white-space: nowrap;
  }
  td {
    font-size: 14px;
    line-height: 20px;
    padding: 12px 16px;
    border-bottom: var(--hairline) solid var(--outline-2);
    vertical-align: middle;
  }
  tr:last-child td {
    border-bottom: 0;
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  @media (max-width: 599px) {
    thead {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip: rect(0 0 0 0);
    }
    tr {
      display: block;
      padding: 8px 0;
      border-bottom: var(--hairline) solid var(--outline-2);
    }
    tr:last-child {
      border-bottom: 0;
    }
    td {
      display: grid;
      grid-template-columns: 112px minmax(0, 1fr);
      gap: 12px;
      padding: 4px 16px;
      border: 0;
    }
    td::before {
      content: attr(data-label);
      color: var(--ink-2);
      font-size: 12px;
      font-weight: 600;
    }
    .num {
      text-align: left;
    }
  }
</style>
