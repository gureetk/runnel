<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Who's watching: when this browser holds two or more people (DS1). -->
<script lang="ts">
  import Avatar from '../components/Avatar.svelte'
  import Icon from '../components/Icon.svelte'
  import { plus } from '../lib/icons.ts'
  import { session } from '../lib/session.svelte.ts'
  import { here } from '../lib/location.svelte.ts'
  import { after } from '../lib/router.ts'
  import { theme } from '../lib/theme.svelte.ts'
  import lockupLagoon from '../brand/runnel-lockup-lagoon.svg'
  import lockupPaper from '../brand/runnel-lockup-paper.svg'

  function pick(id: number) {
    session.choose(id)
    here.go(after(here.query.get('next')), { replace: true })
  }
</script>

<main class="page">
  <img class="lockup" src={theme.current === 'paper' ? lockupPaper : lockupLagoon} alt="Runnel" height="40" />
  <h1 class="t-headline" tabindex="-1">Who's watching?</h1>
  <ul class="people">
    {#each session.people as p (p.id)}
      <li>
        <button type="button" class="who" onclick={() => pick(p.id)}>
          <span class="ring"><Avatar id={p.id} name={p.name} size={120} /></span>
          <span class="t-title-s name">{p.name}</span>
        </button>
      </li>
    {/each}
    <li>
      <a class="who" href="/sign-in?add=1">
        <span class="ring add"><Icon shape={plus} size={40} /></span>
        <span class="t-title-s name">Add person</span>
      </a>
    </li>
  </ul>
  <p class="t-body-m ink2">Each person signs out from their own menu.</p>
</main>

<style>
  .page {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-8);
    min-height: 100vh;
    padding: 160px var(--space-4) var(--space-8);
    text-align: center;
  }
  .lockup {
    position: absolute;
    left: var(--space-8);
    top: var(--space-8);
    height: 40px;
    width: auto;
  }
  h1 {
    outline: none;
  }
  .people {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: 48px;
  }
  .who {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-4);
    width: 140px;
    padding: 0;
    border: 0;
    background: transparent;
    color: var(--ink);
    text-decoration: none;
    cursor: pointer;
  }
  .who:focus-visible {
    outline: none;
  }
  .ring {
    display: flex;
    border-radius: 50%;
  }
  .who:focus-visible .ring {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: 4px;
  }
  .who:hover .ring {
    opacity: 0.88;
  }
  .add {
    align-items: center;
    justify-content: center;
    width: 120px;
    height: 120px;
    background: var(--surface-3);
  }
  .name {
    max-width: 140px;
    overflow-wrap: anywhere;
  }
  @media (max-width: 599px) {
    .page {
      padding-top: 120px;
    }
    .lockup {
      left: var(--space-4);
      top: var(--space-4);
    }
    .people {
      gap: var(--space-6);
    }
  }
</style>
