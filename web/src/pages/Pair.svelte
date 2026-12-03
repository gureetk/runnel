<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- /pair: the page a device's QR code opens, usually on a phone, to let the
     device sign in (docs/18-web-interface.md, section 5). Outside the shell;
     someone not signed in signs in here first and comes straight back. -->
<script lang="ts">
  import Pairing from '../components/Pairing.svelte'
  import { here } from '../lib/location.svelte.ts'
  import { theme } from '../lib/theme.svelte.ts'
  import { cleanCode } from '../lib/pairing.ts'
  import lockupLagoon from '../brand/runnel-lockup-lagoon.svg'
  import lockupPaper from '../brand/runnel-lockup-paper.svg'

  const code = cleanCode(here.query.get('code') ?? '')
  let finished = $state(false)
</script>

<main class="page">
  <img class="lockup" src={theme.current === 'paper' ? lockupPaper : lockupLagoon} alt="Runnel" height="32" />
  {#if !finished}
    <h1 class="t-headline" tabindex="-1">Let a device sign in</h1>
    <p class="t-body-m ink2">{code ? 'From the QR code: the code is filled in.' : 'Enter the code shown on the device.'}</p>
  {/if}
  <Pairing initial={code} page oncancel={() => here.go('/', { replace: true })} ondone={() => (finished = true)} />
</main>

<style>
  .page {
    display: flex;
    flex-direction: column;
    gap: var(--space-5);
    width: min(440px, 100%);
    margin: 0 auto;
    padding: var(--space-6) var(--space-5);
  }
  .lockup {
    align-self: flex-start;
    margin-bottom: var(--space-4);
  }
  h1 {
    margin: 0;
    outline: none;
  }
  p {
    margin: 0;
    color: var(--ink-2);
  }
</style>
