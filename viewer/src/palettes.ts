export const palettes = {
  leaf: 'Leaf',
  github: 'GitHub',
  one: 'One Light / Dark',
  nord: 'Nord',
  solarized: 'Solarized',
} as const

export type Palette = keyof typeof palettes
export type Theme = 'system' | 'light' | 'dark'

export function parsePalette(value: string | undefined): Palette {
  return value && Object.hasOwn(palettes, value) ? value as Palette : 'leaf'
}
