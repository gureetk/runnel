<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A round button with an icon and no words: its label is what a screen
     reader says. Standard has no fill, tonal sits on surface-3. -->
<script lang="ts">
  import Icon from './Icon.svelte'
  import type { Shape } from '../lib/icons.ts'

  let {
    icon,
    label,
    variant = 'standard',
    disabled = false,
    onclick,
  }: { icon: Shape; label: string; variant?: 'standard' | 'tonal'; disabled?: boolean; onclick?: (e: MouseEvent) => void } = $props()
</script>

<button class="ibtn {variant}" type="button" aria-label={label} title={label} {disabled} {onclick}>
  <Icon shape={icon} size={20} />
</button>

<style>
  .ibtn {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: var(--ibtn-web);
    height: var(--ibtn-web);
    flex: none;
    border: 0;
    border-radius: 50%;
    padding: 0;
    background: var(--surface-3);
    color: var(--ink);
    cursor: pointer;
  }
  .standard {
    background: transparent;
  }
  .ibtn::before {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: currentColor;
    opacity: 0;
    transition: opacity var(--dur-short);
  }
  .ibtn:hover:not(:disabled)::before {
    opacity: var(--state-hover);
  }
  .ibtn:active:not(:disabled)::before {
    opacity: var(--state-pressed);
  }
  .ibtn:disabled {
    background: transparent;
    cursor: default;
  }
  .ibtn:disabled :global(svg) {
    opacity: var(--state-disabled);
  }
</style>
