<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The letter column beside a grid sorted by title: a letter jumps to where
     its titles begin; a letter without titles is dimmed. One stop for Tab;
     Up and Down move between letters, Enter jumps. -->
<script lang="ts">
  import type { Letters } from '../lib/api.ts'

  let { letters, current, onjump }: { letters: Letters['letters']; current: string | null; onjump: (offset: number, letter: string) => void } = $props()

  const all = $derived(['#', ...'ABCDEFGHIJKLMNOPQRSTUVWXYZ', ...(letters.some((l) => l.letter === '~') ? ['~'] : [])])
  const at = $derived(new Map(letters.map((l) => [l.letter, l])))
  let focus = $state<string | null>(null)
  const stop = $derived(focus ?? current ?? letters[0]?.letter ?? '#')
  let box = $state<HTMLElement>()

  function name(l: string): string {
    return l === '#' ? 'Digits and signs' : l === '~' ? 'Other scripts' : l
  }

  function keys(e: KeyboardEvent) {
    const open = all.filter((l) => at.has(l))
    const i = open.indexOf(stop)
    let n = -1
    if (e.key === 'ArrowDown') n = Math.min(open.length - 1, i + 1)
    else if (e.key === 'ArrowUp') n = Math.max(0, i - 1)
    else if (e.key === 'Home') n = 0
    else if (e.key === 'End') n = open.length - 1
    else return
    e.preventDefault()
    focus = open[n]
    box?.querySelector<HTMLElement>(`[data-letter="${CSS.escape(open[n])}"]`)?.focus()
  }
</script>

<div class="alpha" role="toolbar" tabindex="-1" aria-orientation="vertical" aria-label="Jump to a letter" bind:this={box} onkeydown={keys}>
  {#each all as l (l)}
    {@const hit = at.get(l)}
    <button
      type="button"
      class:current={l === current}
      data-letter={l}
      disabled={!hit}
      tabindex={l === stop ? 0 : -1}
      aria-label={hit ? `${name(l)}: ${hit.count}` : name(l)}
      aria-current={l === current ? 'true' : undefined}
      onfocus={() => (focus = l)}
      onclick={() => hit && onjump(hit.offset, l)}>{l === '~' ? '…' : l}</button
    >
  {/each}
</div>

<style>
  .alpha {
    position: sticky;
    top: var(--space-6);
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
    width: 24px;
    flex: none;
  }
  button {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 22px;
    height: 22px;
    padding: 0;
    border: 0;
    border-radius: 50%;
    background: transparent;
    color: var(--ink-2);
    font-size: 12px;
    line-height: 16px;
    font-weight: 600;
    cursor: pointer;
  }
  button:hover:not(:disabled) {
    background: color-mix(in srgb, var(--ink) 8%, transparent);
  }
  .current {
    background: var(--primary-c);
    color: var(--on-primary-c);
  }
  button:disabled {
    opacity: var(--state-disabled);
    cursor: default;
  }
  @media (max-height: 720px) {
    button {
      height: 18px;
    }
  }
</style>
