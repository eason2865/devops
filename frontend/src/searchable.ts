import { h, render, type ObjectDirective } from 'vue'
import type { RemoteOptions } from './useChoicePages'
import SearchOptions from './SearchOptions.vue'

const bindings = new WeakMap<HTMLSelectElement, () => void>()
let active: (() => void) | undefined

// Keep the native select as the form control and source of truth. The overlay
// only handles choosing a value, so Vue model modifiers and typed values survive.
export const searchable: ObjectDirective<HTMLSelectElement, RemoteOptions | undefined> = {
  mounted(select, binding) {
    let host: HTMLElement | undefined
    function close(restore = false) {
      if (!host) return
      const node = host
      host = undefined
      active = undefined
      select.removeAttribute('aria-expanded')
      render(null, node)
      node.remove()
      if (restore && select.isConnected) select.focus({ preventScroll: true })
    }
    function open(event: Event, initial = '') {
      if (select.multiple || select.size > 1 || select.matches(':disabled')) return
      event.preventDefault()
      if (host) return
      active?.()
      active = close
      select.setAttribute('aria-expanded', 'true')
      host = document.createElement('div')
      // A modal makes everything outside its own DOM subtree inert.
      const parent = select.closest('dialog, [popover]') || document.body
      parent.append(host)
      render(h(SearchOptions, { select, initial, remote: binding.value, onClose: close }), host)
    }
    function click(event: MouseEvent) {
      if (event.button === 0) open(event)
    }
    function keyboard(event: KeyboardEvent) {
      if (event.ctrlKey || event.metaKey || event.isComposing) return
      if (['ArrowUp', 'ArrowDown', 'Enter', ' ', 'F4', 'Home', 'End'].includes(event.key))
        open(event)
      else if (event.key.length === 1 && !event.altKey) open(event, event.key)
    }
    select.addEventListener('mousedown', click)
    select.addEventListener('click', click)
    select.addEventListener('keydown', keyboard)
    bindings.set(select, () => {
      close()
      select.removeEventListener('mousedown', click)
      select.removeEventListener('click', click)
      select.removeEventListener('keydown', keyboard)
    })
  },
  beforeUnmount(select) {
    bindings.get(select)?.()
    bindings.delete(select)
  },
}
