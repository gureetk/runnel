<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A state in a pill, as text: works, a warning, an error, busy, or plain. -->
<script lang="ts">
  import type { Snippet } from 'svelte'

  let { kind = 'plain', children }: { kind?: 'ok' | 'warn' | 'error' | 'busy' | 'plain'; children: Snippet } = $props()
</script>

<span class="status {kind}">{@render children()}</span>

<style>
  .status {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 24px;
    padding: 0 10px;
    border-radius: var(--radius-full);
    font-size: 12px;
    line-height: 16px;
    font-weight: 600;
    white-space: nowrap;
    background: var(--surface-3);
    color: var(--ink-2);
  }
  .status::before {
    content: '';
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: currentColor;
  }
  .ok {
    background: var(--primary-c);
    color: var(--on-primary-c);
  }
  .warn {
    background: var(--warn-c);
    color: var(--on-warn-c);
  }
  .error {
    background: var(--error-c);
    color: var(--on-error-c);
  }
  .busy::before {
    width: 10px;
    height: 10px;
    background: none;
    border: 2px solid currentColor;
    border-right-color: transparent;
    animation: spin 0.8s linear infinite;
  }
</style>
