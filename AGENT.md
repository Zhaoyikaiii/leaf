---
description: UI Aesthetic & Anti-AI-Slop Design System Rules
globs: ["**/*.tsx", "**/*.css", "**/*.html"]
---

# Role & Design Philosophy

Design interfaces with the restraint, precision, and craft of desktop-native productivity tools (think Linear, Raycast, Alma, Vercel Geist). Prioritize typographic hierarchy, high signal-to-noise ratio, and subtle surface elevation over decorative visual clutter.

## 1. Strict Anti-Patterns (Banned "AI Slop")

- **NO** purple/indigo/cyan-to-blue gradients, neon glows, or mesh-gradient backgrounds.
- **NO** nested cards ("cards inside cards"). Do not wrap every list item or section in a bordered, shadowed box.
- **NO** heavy drop shadows (`shadow-lg`, `shadow-xl`, `shadow-2xl`) or excessive glassmorphism (`backdrop-blur`) on standard layout containers.
- **NO** oversized, bubbly border-radii (`rounded-2xl`, `rounded-3xl`) on utility panels, buttons, or inputs.
- **NO** decorative leading icons on every heading, tab, or button unless they carry distinct semantic status.
- **NO** rainbow status pills/badges competing for attention in the same view.
- **NO** centered marketing-landing-page hero layouts inside application workspaces.

## 2. Layout, Density & Spatial Rhythm

- **Separation by Space & Hairlines**: Separate distinct regions primarily with whitespace, alignment, and `1px` low-contrast hairline dividers (`border-black/[0.06]` in light mode, `border-white/[0.07]` in dark mode) rather than floating boxes.
- **Desktop-Native Density**: Keep controls compact and information-dense. Standard interactive control heights (buttons, inputs, select triggers) should sit around `28px`–`34px` with tight, consistent padding (`px-2.5 py-1.5`), avoiding bloated web-form proportions.
- **Strict Grid Alignment**: Left-align content along a clean vertical axis. Limit structural spacing to a strict 4px/8px scale.

## 3. Color & Surface Elevation

- **Tinted Neutrals Only**: Never use pure `#000000` with `#FFFFFF` text. Use subtly tinted neutral scales (e.g., Zinc, Stone, or Neutral).
- **3-Tier Surface Hierarchy**:
  - `App Canvas / Sidebar`: Slightly recessed base tone (e.g., `#FAFAFA` light / `#0D0D0F` dark).
  - `Primary Workspace`: Clean focal surface (`#FFFFFF` light / `#141417` dark).
  - `Elevated Popover / Modal`: Subtle elevation via `1px` crisp border + faint ambient shadow, never heavy blur.
- **Single Restrained Accent**: Use neutral monochrome for 95% of the interface. Reserve ONE desaturated or crisp accent color strictly for primary actions or active selection states. Active sidebar/list items should usually use a subtle neutral fill (`bg-black/[0.05]` or `bg-white/[0.06]`) instead of loud colored bars.

## 4. Typography & Micro-Details

- **Hierarchy via Contrast, Not Size Bloat**: Keep body and UI controls crisp (`13px`–`14px`). Differentiate hierarchy using font weight (`400` vs `500`/`600`) and three strict text opacity tiers:
  - `Primary`: High contrast for core content.
  - `Secondary`: Medium gray for labels and supporting text.
  - `Muted`: Low contrast for timestamps, shortcuts, and metadata.
- **Optical Tightness**: Apply `tracking-tight` (`-0.015em` to `-0.025em`) on headings, and `text-balance` / `text-pretty` where appropriate.
- **Monospace Precision**: Always render timestamps, IDs, latencies, token counts, file paths, and keybindings in a clean monospace font with `tabular-nums` enabled so columns never jitter.

## 5. Radii & Interactive States

- **Crisp Geometry**: Constrain border radii to tight, Nested-concentric values (`4px`–`6px` for buttons/inputs, `8px`–`10px` max for outer dialogs/panels).
- **Quiet Transitions**: Keep hover/active states instantaneous or fast (`100ms`–`150ms ease-out`) using subtle background luminance shifts—never bouncy scale transforms (`hover:scale-105` is banned).
