<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The web interface. While stage 5 is being built this holds sign-in only;
     the shell with its pages and addresses replaces it (docs/18-web-interface.md). -->
<script lang="ts">
  import Button from './components/Button.svelte'
  import SignIn from './pages/SignIn.svelte'
  import { api, ApiError, type ServerInfo, type SignedIn } from './lib/api.ts'

  const key = 'runnel.signedIn'

  function kept(): SignedIn | null {
    try {
      const v = JSON.parse(localStorage.getItem(key) ?? 'null')
      return v && typeof v.token === 'string' ? v : null
    } catch {
      return null
    }
  }

  let server = $state<ServerInfo | null>(null)
  let failed = $state('')
  let signed = $state<SignedIn | null>(kept())

  api
    .server()
    .then((s) => {
      server = s
      document.title = s.name ? `Runnel · ${s.name}` : 'Runnel'
    })
    .catch((e) => (failed = e instanceof ApiError ? e.message : String(e)))

  function signedIn(s: SignedIn) {
    localStorage.setItem(key, JSON.stringify(s))
    signed = s
  }

  async function signOut() {
    const s = signed
    localStorage.removeItem(key)
    signed = null
    if (s) await api.logout(s.token).catch(() => {})
  }
</script>

{#if failed}
  <main class="center"><p class="t-body-l">{failed}</p></main>
{:else if !server}
  <main class="center" aria-busy="true"></main>
{:else if signed}
  <main class="center">
    <h1 class="t-headline">Signed in as {signed.user.name}</h1>
    <p class="t-body-l ink2">The rest of the web interface is being built.</p>
    <Button onclick={signOut}>Sign out</Button>
  </main>
{:else}
  <SignIn {server} onsignedin={signedIn} />
{/if}

<style>
  .center {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--space-4);
    min-height: 100vh;
    padding: var(--space-4);
    text-align: center;
  }
</style>
