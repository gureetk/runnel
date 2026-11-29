<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Something wrong right now: a warning or an error, with at most one action. -->
<script lang="ts">
  import type { Snippet } from 'svelte'
  import Icon from './Icon.svelte'
  import { cloudOff, warning } from '../lib/icons.ts'

  let {
    kind = 'warning',
    away = false,
    action,
    onaction,
    children,
  }: { kind?: 'warning' | 'error'; away?: boolean; action?: string; onaction?: () => void; children: Snippet } = $props()
</script>

<div class="banner {kind}" role={kind === 'error' ? 'alert' : 'status'}>
  <Icon shape={away ? cloudOff : warning} size={20} />
  <p class="text t-body-m">{@render children()}</p>
  {#if action}<button type="button" class="act t-label-l" onclick={onaction}>{action}</button>{/if}
</div>

<style>
  .banner {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: 12px 16px;
    border-radius: var(--radius-s);
    background: var(--warn-c);
    color: var(--on-warn-c);
  }
  .error {
    background: var(--error-c);
    color: var(--on-error-c);
  }
  .text {
    flex: 1;
    min-width: 0;
  }
  .act {
    height: 32px;
    padding: 0 12px;
    border: 0;
    border-radius: var(--radius-full);
    background: transparent;
    color: inherit;
    cursor: pointer;
  }
  .act:hover {
    background: color-mix(in srgb, currentColor 8%, transparent);
  }
</style>
