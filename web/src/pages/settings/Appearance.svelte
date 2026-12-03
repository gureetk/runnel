<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Appearance: the colourway, following the system or chosen (DS6). Kept
     in this browser. -->
<script lang="ts">
  import Block from '../../components/Block.svelte'
  import { theme, type ThemeChoice } from '../../lib/theme.svelte.ts'

  const choices: { value: ThemeChoice; label: string; line: string }[] = [
    { value: 'system', label: 'Follow the system', line: 'Lagoon while the system is light, Paper while it is dark' },
    { value: 'lagoon', label: 'Lagoon', line: 'Light' },
    { value: 'paper', label: 'Paper', line: 'Dark' },
  ]
</script>

<Block title="Colours" note="Kept in this browser, for everyone signed in on it.">
  <div role="radiogroup" aria-label="Colours">
    {#each choices as c (c.value)}
      <label class="li">
        <input type="radio" name="theme" value={c.value} checked={theme.choice === c.value} onchange={() => (theme.choice = c.value)} />
        <span class="radio" aria-hidden="true"></span>
        <span class="text">
          <span class="t-body-l">{c.label}</span>
          <span class="t-body-m ink2">{c.line}</span>
        </span>
      </label>
    {/each}
  </div>
</Block>

<style>
  .li {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-4);
    min-height: 64px;
    padding: var(--space-2) var(--space-4);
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
  .ink2 {
    color: var(--ink-2);
  }
</style>
