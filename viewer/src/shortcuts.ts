export function shortcutKeys(platform = document.documentElement.dataset.platform, browserPlatform = navigator.platform) {
  const mac = platform === 'darwin'
  const apple = mac || (platform === 'web' && /Mac|iPhone|iPad/.test(browserPlatform))
  const alt = apple ? '⌥' : 'Alt+'
  return {mac, command: apple ? '⌘' : 'Ctrl ', alt, tile: alt + 'T', back: alt + '←', forward: alt + '→'}
}

export function isTileShortcut(e: KeyboardEvent, visibleNotes: number) {
  // Option+T produces “†” on macOS, so match the physical key.
  return visibleNotes > 0 && e.code === 'KeyT' && e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey
}
