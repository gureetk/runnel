<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- An outlined text field with its label in the border, and a line under it
     for help or for what is wrong. -->
<script lang="ts">
  let {
    label,
    value = $bindable(''),
    type = 'text',
    autocomplete,
    help = '',
    error = '',
    required = false,
    disabled = false,
    width = '100%',
    input = $bindable(),
    onchange,
    onpaste,
  }: {
    label: string
    value?: string
    type?: 'text' | 'password' | 'url' | 'search'
    autocomplete?: HTMLInputElement['autocomplete']
    help?: string
    error?: string
    required?: boolean
    disabled?: boolean
    width?: string
    input?: HTMLInputElement
    onchange?: (e: Event) => void
    onpaste?: (e: ClipboardEvent) => void
  } = $props()

  const id = $props.id()
  let note = $derived(error || help)
</script>

<div class="field" class:error={!!error} class:disabled style:width>
  <label class="box" for="{id}-input">
    <input
      id="{id}-input"
      bind:this={input}
      bind:value
      {type}
      {autocomplete}
      {required}
      {disabled}
      aria-invalid={error ? 'true' : undefined}
      aria-describedby={note ? `${id}-note` : undefined}
      spellcheck="false"
      {onchange}
      {onpaste}
    />
    <span class="label">{label}</span>
  </label>
  {#if note}<span class="note t-body-m" id="{id}-note">{note}</span>{/if}
</div>

<style>
  .field {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    max-width: 100%;
  }
  .box {
    position: relative;
    display: flex;
    align-items: center;
    height: 48px;
    padding: 0 16px;
    border: var(--hairline) solid var(--outline);
    border-radius: var(--radius-s);
    color: var(--ink);
    cursor: text;
  }
  .box:hover {
    border-color: var(--ink);
  }
  .label {
    position: absolute;
    top: -9px;
    left: 12px;
    padding: 0 4px;
    background: var(--bg);
    color: var(--ink-2);
    font-size: 12px;
    line-height: 16px;
  }
  input {
    flex: 1;
    min-width: 0;
    height: 100%;
    border: 0;
    padding: 0;
    background: transparent;
    font-size: 16px;
    line-height: 24px;
    outline: none;
    caret-color: var(--primary);
  }
  .box:focus-within {
    border: 2px solid var(--primary);
    padding: 0 15px;
  }
  .box:focus-within .label {
    color: var(--primary);
  }
  .note {
    color: var(--ink-2);
    padding: 0 16px;
  }
  .error .box {
    border: 2px solid var(--error);
    padding: 0 15px;
  }
  .error .label,
  .error .note {
    color: var(--error);
  }
  .disabled {
    opacity: var(--state-disabled);
  }
</style>
