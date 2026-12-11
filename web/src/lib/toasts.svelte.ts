export interface Toast {
  id: number
  kind: 'info' | 'success' | 'error'
  title: string
  detail?: string
}

class Toasts {
  items = $state<Toast[]>([])
  private seq = 0

  private push(kind: Toast['kind'], title: string, detail?: string, ms = 4500) {
    const id = ++this.seq
    this.items.push({ id, kind, title, detail })
    if (this.items.length > 4) this.items.shift()
    setTimeout(() => this.dismiss(id), ms)
  }

  info = (title: string, detail?: string) => this.push('info', title, detail)
  success = (title: string, detail?: string) => this.push('success', title, detail)
  error = (title: string, detail?: string) => this.push('error', title, detail, 8000)

  dismiss(id: number) {
    const i = this.items.findIndex((t) => t.id === id)
    if (i >= 0) this.items.splice(i, 1)
  }
}

export const toasts = new Toasts()

/** Copy text to the clipboard, including on plain-HTTP LAN origins where the async API is unavailable. */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // fall through to the legacy path
  }
  const ta = document.createElement('textarea')
  ta.value = text
  ta.setAttribute('readonly', '')
  ta.style.cssText = 'position:fixed;top:0;left:0;opacity:0;pointer-events:none'
  document.body.appendChild(ta)
  ta.select()
  let ok = false
  try {
    ok = document.execCommand('copy')
  } catch {
    ok = false
  }
  ta.remove()
  return ok
}

export function download(filename: string, content: string, type = 'text/plain') {
  const blob = new Blob([content], { type })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = filename
  a.dataset.native = ''
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(a.href), 1000)
}
