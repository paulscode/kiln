<script lang="ts">
  import CopyButton from './CopyButton.svelte'

  let { code, label = 'Copy', wrap = true, prompt = false }: { code: string; label?: string; wrap?: boolean; prompt?: boolean } = $props()
</script>

<div class="code" class:prompt>
  <!-- Focusable so a long line can be scrolled from the keyboard. -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <pre class:wrap tabindex="0"><code>{code}</code></pre>
  <div class="copy"><CopyButton text={code} {label} /></div>
</div>

<style>
  .code {
    position: relative;
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    background: #0d0a09;
  }
  pre {
    margin: 0;
    padding: 0.8rem 5.5rem 0.8rem 0.9rem;
    overflow-x: auto;
    font-size: var(--fs-sm);
    line-height: 1.65;
    color: #f0e4da;
    border-radius: var(--r-md);
  }
  .prompt pre {
    padding-left: 2rem;
  }
  .prompt::before {
    content: '$';
    position: absolute;
    left: 0.9rem;
    top: 0.8rem;
    font-family: var(--font-mono);
    font-size: var(--fs-sm);
    line-height: 1.65;
    color: var(--ember-400);
    user-select: none;
    pointer-events: none;
  }
  pre.wrap {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .copy {
    position: absolute;
    top: 0.45rem;
    right: 0.45rem;
  }
</style>
