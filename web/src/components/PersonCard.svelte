<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A person in Cast and crew: a 3:4 photo, the name, and the character or
     the job. A link to the person's page. -->
<script lang="ts">
  import Icon from './Icon.svelte'
  import { img, srcset, type CreditEntry } from '../lib/api.ts'
  import { person } from '../lib/icons.ts'
  import { role } from '../lib/item.ts'

  let { credit }: { credit: CreditEntry } = $props()
  let failed = $state(false)
  const line = $derived(role(credit))
</script>

<a class="card" href="/person/{credit.person_id}" data-card aria-label="{credit.name}, {line}">
  <span class="art" style:--ph={credit.image?.color ?? undefined}>
    {#if credit.image && !failed}
      <img src={img(credit.image, 240)} srcset={srcset(credit.image)} sizes="120px" alt="" loading="lazy" decoding="async" onerror={() => (failed = true)} />
    {:else}
      <span class="none"><Icon shape={person} size={48} /></span>
    {/if}
  </span>
  <span class="name t-body-m">{credit.name}</span>
  <span class="role t-body-m">{line}</span>
</a>

<style>
  .card {
    display: flex;
    flex-direction: column;
    gap: 2px;
    width: 120px;
    color: var(--ink);
    text-decoration: none;
  }
  .card:focus-visible {
    outline: none;
  }
  .card:focus-visible .art {
    outline: var(--focus-web) solid var(--focus);
    outline-offset: 2px;
  }
  .art {
    position: relative;
    display: block;
    aspect-ratio: 3 / 4;
    margin-bottom: 6px;
    border-radius: var(--radius-s);
    background: var(--ph, var(--surface-3));
    overflow: hidden;
  }
  .art::before {
    content: '';
    position: absolute;
    inset: 0;
    background: #000;
    opacity: 0;
    transition: opacity var(--dur-short);
  }
  .card:hover .art::before {
    opacity: var(--state-pressed);
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .none {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--surface-3);
    color: var(--ink-2);
  }
  .name,
  .role {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .name {
    font-weight: 500;
  }
  .role {
    color: var(--ink-2);
  }
</style>
