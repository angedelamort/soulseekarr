<script lang="ts">
  import { tick, type Snippet } from 'svelte'

  let { children }: { children: Snippet } = $props()
  let panel: HTMLDivElement

  export async function open(event: MouseEvent) {
    await tick()
    panel.showPopover()
    const { width, height } = panel.getBoundingClientRect()
    panel.style.left = Math.max(0, Math.min(event.clientX, window.innerWidth - width)) + 'px'
    panel.style.top = Math.max(0, Math.min(event.clientY, window.innerHeight - height)) + 'px'
    panel.querySelector<HTMLButtonElement>('button:enabled')?.focus({ preventScroll: true })
  }

  function dismiss() {
    panel.hidePopover()
  }
</script>

<svelte:window onresize={dismiss} oncontextmenucapture={dismiss} />
<div class="popover context-menu" popover="auto" bind:this={panel} onclickcapture={dismiss}>
  {@render children()}
</div>

<style>
  .context-menu {
    margin: 0;
    padding: 4px;
    box-shadow: 0 8px 24px #0006;
    max-height: 100dvh;
  }
  .context-menu :global(button) {
    display: block;
    width: 100%;
    text-align: left;
    border: none;
    background: transparent;
  }
  .context-menu :global(button:hover) {
    background: var(--raised);
    color: var(--amber);
  }
</style>
