<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- Let a device sign in: the code on the device's screen, typed or pasted
     here (DS3). A code in the address, as People and devices gives it, is
     filled in. -->
<script lang="ts">
  import Pairing from '../../components/Pairing.svelte'
  import { here } from '../../lib/location.svelte.ts'

  let n = $state(0)
  const code = here.query.get('code') ?? ''
</script>

<p class="t-body-l lead">Enter the code shown on the device. It is looked up as soon as it is whole, so that you see the device before you approve it.</p>
<div class="panel">
  {#key n}
    <Pairing initial={n === 0 ? code : ''} oncancel={() => n++} />
  {/key}
</div>
<p class="t-body-m note">A TV shows its code, and a QR code that opens this page on a phone with the code filled in. The code lasts ten minutes.</p>

<style>
  .lead {
    margin: 0 0 var(--space-4);
  }
  .panel {
    padding: var(--space-6);
    border-radius: var(--radius-m);
    background: var(--surface-1);
  }
  .note {
    margin: var(--space-2) var(--space-4) 0;
    color: var(--ink-2);
  }
</style>
