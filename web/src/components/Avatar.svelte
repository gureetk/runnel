<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- A person as a circle in their colour with their initial. -->
<script lang="ts">
  import { colour, initial } from '../lib/people.ts'

  let { id, name, size = 40 }: { id: number; name: string; size?: number } = $props()
</script>

<span class="avatar" style:--d="{size}px" style:background={colour(id)} aria-hidden="true">{initial(name)}</span>

<style>
  .avatar {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: var(--d);
    height: var(--d);
    border-radius: 50%;
    color: #fff;
    font-weight: 600;
    font-size: calc(var(--d) * 0.44);
    line-height: 1;
    flex: none;
  }
</style>
