/** Promise-based confirm dialog: `if (await confirm({...})) …`. Rendered by ConfirmHost. */

export interface ConfirmOptions {
  title: string
  message: string
  confirmLabel?: string
  cancelLabel?: string
  danger?: boolean
  /** When set, the user must type this text to enable the confirm button. */
  typeToConfirm?: string
}

class ConfirmState {
  current = $state<(ConfirmOptions & { resolve: (ok: boolean) => void }) | null>(null)

  ask(o: ConfirmOptions): Promise<boolean> {
    this.current?.resolve(false)
    return new Promise((resolve) => {
      this.current = { ...o, resolve }
    })
  }

  answer(ok: boolean) {
    this.current?.resolve(ok)
    this.current = null
  }
}

export const confirmState = new ConfirmState()
export const confirm = (o: ConfirmOptions) => confirmState.ask(o)
