<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The first run's frame: the lockup, the steps, and the step. From 960 px
     the steps stand on the left; below, in a line above the step, and under
     600 px as numbers with only the current step named. -->
<script lang="ts">
  import type { Snippet } from 'svelte'
  import Icon from '../../components/Icon.svelte'
  import { check } from '../../lib/icons.ts'
  import { setup, steps } from '../../lib/setup.svelte.ts'
  import type { SetupStep } from '../../lib/router.ts'
  import { server } from '../../lib/server.svelte.ts'
  import { theme } from '../../lib/theme.svelte.ts'
  import lockupLagoon from '../../brand/runnel-lockup-lagoon.svg'
  import lockupPaper from '../../brand/runnel-lockup-paper.svg'

  let { step, children }: { step: SetupStep; children: Snippet } = $props()

  // Before the first person exists no other step can be opened, and once
  // they do, the first cannot be opened again.
  const open = (s: SetupStep) => s !== step && (s === '' ? false : !!server.info?.setup_done)
</script>

<a class="skip" href="#content">Skip to content</a>

<div class="frame">
  <header>
    <img class="lockup" src={theme.current === 'paper' ? lockupPaper : lockupLagoon} alt="Runnel" height="32" />
  </header>
  <nav aria-label="Steps of setting up">
    <ol class="steps">
      {#each steps as s, i (s.step)}
        {@const done = setup.done(s.step)}
        <li>
          <svelte:element
            this={open(s.step) ? 'a' : 'span'}
            class="step"
            class:current={s.step === step}
            class:done={done && s.step !== step}
            href={open(s.step) ? s.href : undefined}
            aria-current={s.step === step ? 'step' : undefined}
          >
            <span class="n">
              {#if done && s.step !== step}<Icon shape={check} size={16} />{:else}{i + 1}{/if}
            </span>
            <span class="label">{s.label}{#if done && s.step !== step}<span class="visually-hidden">, done</span>{/if}</span>
          </svelte:element>
        </li>
      {/each}
    </ol>
  </nav>
  <main id="content">
    {@render children()}
  </main>
</div>

<style>
  .skip {
    position: absolute;
    left: var(--space-2);
    top: -100px;
    z-index: 50;
    padding: 8px 16px;
    border-radius: var(--radius-full);
    background: var(--primary);
    color: var(--on-primary);
    font-weight: 600;
    text-decoration: none;
  }
  .skip:focus {
    top: var(--space-2);
  }
  .frame {
    display: grid;
    grid-template-columns: 240px minmax(0, 720px);
    grid-template-areas: 'head head' 'steps main';
    column-gap: 112px;
    row-gap: var(--space-12);
    padding: 40px 48px var(--space-16);
  }
  header {
    grid-area: head;
  }
  .lockup {
    height: 32px;
    width: auto;
  }
  nav {
    grid-area: steps;
  }
  main {
    grid-area: main;
    display: flex;
    flex-direction: column;
    gap: var(--space-5);
    min-width: 0;
  }
  main :global(h1) {
    outline: none;
  }
  .steps {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .step {
    position: relative;
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 48px;
    padding: 8px 12px;
    border-radius: var(--radius-s);
    color: var(--ink-2);
    font-size: 14px;
    line-height: 20px;
    font-weight: 500;
    text-decoration: none;
  }
  a.step:hover {
    background: var(--surface-2);
  }
  .n {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 28px;
    height: 28px;
    flex: none;
    border-radius: 50%;
    box-shadow: inset 0 0 0 2px var(--outline);
    font-size: 13px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
  .n :global(svg) {
    stroke-width: 3;
  }
  .current {
    background: var(--surface-2);
    color: var(--ink);
    font-weight: 600;
  }
  .current .n {
    background: var(--primary);
    color: var(--on-primary);
    box-shadow: none;
  }
  .done {
    color: var(--ink);
  }
  .done .n {
    background: var(--primary-c);
    color: var(--on-primary-c);
    box-shadow: none;
  }
  @media (max-width: 959px) {
    .frame {
      grid-template-columns: minmax(0, 720px);
      grid-template-areas: 'head' 'steps' 'main';
      row-gap: var(--space-8);
      padding: var(--space-8) var(--space-6) var(--space-16);
    }
    .steps {
      flex-direction: row;
      flex-wrap: wrap;
      gap: var(--space-2);
    }
    .step {
      min-height: 40px;
      padding: 6px 10px;
    }
  }
  @media (max-width: 599px) {
    .frame {
      padding: var(--space-6) var(--space-4) var(--space-12);
    }
    .steps {
      flex-wrap: nowrap;
      gap: var(--space-1);
    }
    .step:not(.current) .label {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip: rect(0 0 0 0);
      white-space: nowrap;
    }
    .step {
      padding: 6px;
    }
  }
</style>
