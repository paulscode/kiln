<script lang="ts">
  let { checked = $bindable(false), label, disabled = false, onchange }: { checked?: boolean; label: string; disabled?: boolean; onchange?: (v: boolean) => void } = $props()
</script>

<button
  type="button"
  role="switch"
  aria-checked={checked}
  aria-label={label}
  class:on={checked}
  {disabled}
  onclick={() => {
    checked = !checked
    onchange?.(checked)
  }}
>
  <span></span>
</button>

<style>
  button {
    position: relative;
    width: 2.25rem;
    height: 1.25rem;
    padding: 0;
    border: 1px solid var(--border-strong);
    border-radius: 999px;
    background: var(--surface-3);
    transition:
      background 0.15s,
      border-color 0.15s;
    flex: none;
  }
  span {
    position: absolute;
    top: 2px;
    left: 2px;
    width: 0.875rem;
    height: 0.875rem;
    border-radius: 50%;
    background: var(--text-2);
    transition:
      transform 0.16s var(--ease),
      background 0.15s;
  }
  .on {
    background: var(--ember-600);
    border-color: var(--ember-500);
  }
  .on span {
    transform: translateX(1rem);
    background: #fff;
  }
  button:disabled {
    opacity: 0.5;
  }
</style>
