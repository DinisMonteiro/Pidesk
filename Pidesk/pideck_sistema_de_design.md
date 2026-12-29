---
name: "PiDeck Sysadmin Dark"
description: "Minimalist, technical dark-mode design system for managing a Raspberry Pi 3 Model B+ home server and Docker workloads in European Portuguese."
---

## Overview

PiDeck is a utilitarian, sysadmin-focused dark-mode interface designed for monitoring and operating a Raspberry Pi 3 Model B+ home server and its containerized web services. Inspired by classic developer consoles and terminal-first tooling, it prioritizes scan speed, numerical precision, and zero visual noise. There are no neon glows, no decorative gradients, and no glassmorphism—only high-contrast typography, subtle hairline borders, and restrained Raspberry Pi crimson accents for primary actions and active navigation.

## Colors

The palette anchors on deep charcoal-slate surfaces (`#0d1117` canvas and `#161b22` cards) separated by crisp `1px` `#30363d` borders. A sober Raspberry Pi crimson (`#c51a4a`, with `#e11d48` for hover/emphasis) is reserved strictly for the primary CTA, active sidebar navigation item, and brand mark. Status indicators use muted, legible tones: soft green for online/running states, amber for warnings, and neutral gray for stopped containers.

```yaml
colors:
  primary: "#c51a4a"
  primary-hover: "#e11d48"
  on-primary: "#ffffff"
  primary-container: "#2d121c"
  on-primary-container: "#ffb2ba"
  surface: "#0d1117"
  surface-card: "#161b22"
  surface-elevated: "#1c2128"
  surface-hover: "#21262d"
  on-surface: "#e6edf3"
  on-surface-muted: "#8b949e"
  on-surface-subtle: "#6e7681"
  outline: "#30363d"
  outline-subtle: "#21262d"
  success: "#3fb950"
  success-container: "#12261e"
  on-success-container: "#56d364"
  warning: "#d29922"
  warning-container: "#2b2111"
  on-warning-container: "#e3b341"
  stopped: "#8b949e"
  stopped-container: "#21262d"
  on-stopped-container: "#8b949e"
  error: "#f85149"
  chart-cpu: "#58a6ff"
  chart-temp: "#e11d48"
  chart-upload: "#388bfd"
```

## Typography

A dual-font technical pairing: **Inter** handles all interface labels, headings, and navigation in clean sans-serif, while **JetBrains Mono** with `tabular-nums` renders IP addresses, ports, temperatures, CPU loads, memory figures, and timestamps for vertical alignment and instant scanning.

```yaml
typography:
  headline-lg:
    fontFamily: "Inter"
    fontSize: 22px
    fontWeight: 600
    lineHeight: 28px
    letterSpacing: -0.3px
  headline-md:
    fontFamily: "Inter"
    fontSize: 16px
    fontWeight: 600
    lineHeight: 22px
    letterSpacing: -0.15px
  title-sm:
    fontFamily: "Inter"
    fontSize: 14px
    fontWeight: 600
    lineHeight: 20px
    letterSpacing: 0px
  body-md:
    fontFamily: "Inter"
    fontSize: 13px
    fontWeight: 400
    lineHeight: 20px
    letterSpacing: 0px
  body-sm:
    fontFamily: "Inter"
    fontSize: 12px
    fontWeight: 400
    lineHeight: 18px
    letterSpacing: 0px
  label-lg:
    fontFamily: "Inter"
    fontSize: 13px
    fontWeight: 500
    lineHeight: 18px
    letterSpacing: 0px
  label-md:
    fontFamily: "Inter"
    fontSize: 12px
    fontWeight: 500
    lineHeight: 16px
    letterSpacing: 0px
  label-sm:
    fontFamily: "Inter"
    fontSize: 12px
    fontWeight: 600
    lineHeight: 14px
    letterSpacing: 0.6px
  mono-lg:
    fontFamily: "JetBrains Mono"
    fontSize: 20px
    fontWeight: 600
    lineHeight: 26px
    letterSpacing: -0.3px
  mono-md:
    fontFamily: "JetBrains Mono"
    fontSize: 13px
    fontWeight: 500
    lineHeight: 18px
    letterSpacing: 0px
  mono-sm:
    fontFamily: "JetBrains Mono"
    fontSize: 12px
    fontWeight: 400
    lineHeight: 16px
    letterSpacing: 0px
```

## Layout & Spacing

Desktop-first fluid dashboard grid paired with a fixed-width `240px` left sidebar (`<aside>`). Main content uses a 12-column CSS Grid with `16px` (`gutter-md`) gaps between cards and `24px` (`page-margin`) outer padding. Every spacing value adheres to a `4px` base unit.

```yaml
spacing:
  gutter-xs: 4px
  gutter-sm: 8px
  gutter-md: 16px
  gutter-lg: 24px
  gutter-xl: 32px
  page-margin: 24px
```

## Elevation & Depth

Flat structural hierarchy with **zero drop shadows**, **zero neon glows**, and **zero backdrop blur**. Depth is communicated strictly through surface value shifts (`#0d1117` canvas → `#161b22` cards → `#1c2128` elevated table headers or hover states) bounded by `1px` solid `#30363d` hairline borders.

## Shapes

Crisp, technical corner radii that feel engineered rather than soft. Buttons, inputs, and badges use `6px` (`DEFAULT`); cards and tables use `8px` (`md`); status dots and pill tags use `9999px` (`full`).

```yaml
rounded:
  sm: 4px
  DEFAULT: 6px
  md: 8px
  lg: 12px
  full: 9999px
```

## Motion & Micro-interaction

Fast, deterministic transitions (`100ms` ease-out) for hover states on sidebar links, table rows, and action buttons. No pulsing status dots, no decorative loops, and no layout-shifting animations.

```yaml
motion:
  state-change:
    duration: 100ms
    delay: 0ms
    timingFunction: ease-out
  surface-enter:
    duration: 150ms
    delay: 0ms
    timingFunction: cubic-bezier(0.2, 0, 0, 1)
```

## Voice & Content Strategy

All interface copy is strictly in **European Portuguese (Português de Portugal)**: direct, technical, and free of marketing buzzwords.
- **Terminology:** "Painel Geral", "Websites e Docker", "A correr", "Parado", "Reiniciar", "Parar", "Logs", "Armazenamento", "Ligação", "Definições".
- **Action Labels:** Concise verb or "+ Object" phrases ("+ Novo Website", "+ Novo Deploy", "Reiniciar", "Parar").
- **Numbers & Units:** Monospace `tabular-nums` with standard technical units (`°C`, `Mbps`, `MB/s`, `KB/s`, `MB`, `GB`, `%`).

## Components

Component implementations live as individual HTML sticker sheet files in
`components/`. Each file contains the canonical, styled HTML components with
`<!-- COMPONENT: name -->` comment markers. Read each file before use.

- **Badge** → `@components/badge.html` — `badge-numeric`, `badge-dot`
- **Button** → `@components/button.html` — `button-primary`, `button-icon`, `button-with-icon`
- **Card** → `@components/card.html` — `card-elevated`, `card-action`, `card-interactive`, `card-interactive-2`
- **Table** → `@components/table.html` — `table-standard`, `table-interactive`, `table-selectable`

## Do's and Don'ts

- **Do:** Keep `#c51a4a` / `#e11d48` strictly for the primary CTA button, active sidebar item, and brand logo icon.
- **Do:** Render all IPs, ports, temperatures, memory/storage sizes, and percentages in `font-mono` with `tabular-nums`.
- **Don't:** Add neon glows, drop shadows, gradient text, or decorative pulsing dots.
- **Don't:** Use Brazilian Portuguese phrasing (use "A correr" instead of "Rodando", "Definições" instead of "Configurações", "Ficheiros" instead of "Arquivos").
