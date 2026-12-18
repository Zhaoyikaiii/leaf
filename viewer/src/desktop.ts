import {isMyGo, onPreferences, preferences, runtime, type ThemePreferences} from 'mygo-runtime'

export function initDesktopRuntime(root: HTMLElement) {
  if (!isMyGo()) {
    root.dataset.platform = 'web'
    return
  }
  root.dataset.platform = runtime().platform
  const apply = ({reduceTransparency, highContrast}: ThemePreferences) => {
    root.toggleAttribute('data-opaque', reduceTransparency || highContrast)
  }
  apply(preferences())
  return onPreferences(apply)
}
