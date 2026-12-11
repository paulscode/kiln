/** Cross-cutting UI switches: things more than one component can open. */
class Ui {
  palette = $state(false)
  pause = $state(false)
}

export const ui = new Ui()
