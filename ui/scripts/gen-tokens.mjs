import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = dirname(fileURLToPath(import.meta.url))
const srcPath = resolve(__dirname, '../design/tokens.json')
const outStylesPath = resolve(__dirname, '../src/styles/tokens.css')

const tokens = JSON.parse(readFileSync(srcPath, 'utf8'))

function emitThemeVars(mode) {
  const lines = []
  for (const [k, v] of Object.entries(tokens.color[mode])) {
    lines.push(`  --color-${k}: ${v};`)
  }
  for (const [k, v] of Object.entries(tokens.shadow[mode])) {
    lines.push(`  --shadow-${k}: ${v};`)
  }
  return lines.join('\n')
}

const staticVars = []
for (const [k, v] of Object.entries(tokens.typography)) {
  const prefix = k.startsWith('font-') ? '--' : '--text-'
  staticVars.push(`  ${prefix}${k}: ${v};`)
}
for (const [k, v] of Object.entries(tokens.space)) {
  staticVars.push(`  --space-${k}: ${v};`)
}
for (const [k, v] of Object.entries(tokens.radius)) {
  staticVars.push(`  --radius-${k}: ${v};`)
}
for (const [k, v] of Object.entries(tokens.motion)) {
  staticVars.push(`  --${k}: ${v};`)
}

let mobileSection = ''
if (tokens.mobile) {
  const mobileLightVars = Object.entries(tokens.mobile.color?.light || {}).map(
    ([k, v]) => `    --color-${k}: ${v};`
  )
  const mobileTypeVars = Object.entries(tokens.mobile.typography || {}).map(([k, v]) => {
    const prefix = k.startsWith('font-') ? '--' : '--text-'
    return `    ${prefix}${k}: ${v};`
  })
  const mobileDarkVars = Object.entries(tokens.mobile.color?.dark || {}).map(
    ([k, v]) => `    --color-${k}: ${v};`
  )
  mobileSection = `
@media (max-width: 767px) {
  :root,
  :root[data-theme="light"] {
${[...mobileLightVars, ...mobileTypeVars].join('\n')}
  }

  @media (prefers-color-scheme: dark) {
    :root:not([data-theme="light"]) {
${mobileDarkVars.join('\n')}
    }
  }

  :root[data-theme="dark"] {
${mobileDarkVars.join('\n')}
  }
}
`
}

const css = `/* 由 scripts/gen-tokens.mjs 从 design/tokens.json 自动生成，请勿手工修改 */
:root,
:root[data-theme="light"] {
${emitThemeVars('light')}
${staticVars.join('\n')}
}

@media (prefers-color-scheme: dark) {
  :root:not([data-theme="light"]) {
${emitThemeVars('dark')}
  }
}

:root[data-theme="dark"] {
${emitThemeVars('dark')}
}
${mobileSection}
@media (prefers-reduced-motion: reduce) {
  :root {
    --dur-fast: 0ms;
    --dur-normal: 0ms;
    --dur-sheet: 0ms;
  }
  *,
  *::before,
  *::after {
    animation-duration: 0ms !important;
    transition-duration: 0ms !important;
  }
}
`

mkdirSync(dirname(outStylesPath), { recursive: true })
writeFileSync(outStylesPath, css, 'utf8')
