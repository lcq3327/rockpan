const HTML_ESCAPE_MAP: Record<string, string> = {
  '&': '&amp;',
  '<': '&lt;',
  '>': '&gt;',
  '"': '&quot;',
  "'": '&#39;'
}

/** 对任意输入字符串执行完整 HTML 实体转义，阻断脚本与标签注入。 */
export function escapeHTML(raw: string): string {
  return raw.replace(/[&<>"']/g, (ch) => HTML_ESCAPE_MAP[ch] ?? ch)
}

/** 仅允许显式 http:// 或 https:// 协议的链接，其余（javascript:/data:/vbscript:/file: 等）全部拦截。 */
export function sanitizeMarkdownHref(rawHref: string): string | null {
  const trimmed = rawHref.trim()
  if (!trimmed) return null
  // 去掉外层尖括号 <https://...>
  const unwrapped =
    trimmed.startsWith('<') && trimmed.endsWith('>') ? trimmed.slice(1, -1).trim() : trimmed
  if (!unwrapped) return null
  // 拒绝含控制字符或换行符的畸形 URL
  for (let i = 0; i < unwrapped.length; i += 1) {
    const code = unwrapped.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f) return null
  }
  const lower = unwrapped.toLowerCase()
  if (!lower.startsWith('https://') && !lower.startsWith('http://')) {
    return null
  }
  return escapeHTML(unwrapped)
}

function sanitizeCodeLang(rawLang: string): string {
  const trimmed = rawLang.trim()
  const match = /^([a-zA-Z0-9_+-]{1,32})/.exec(trimmed)
  return match ? match[1] : ''
}

function renderInlineSegment(segment: string): string {
  let out = escapeHTML(segment)

  // 图片语法 ![alt](url) -> 输出安全文本或可信外链，不自动拉取第三方外链图像
  out = out.replace(/!\[([^\]]*)\]\(([^)\s]+(?:\s+&quot;[^&]*&quot;)?)\)/g, (_m, alt: string, hrefPart: string) => {
    const rawUrl = decodeEscapedEntities(hrefPart.split(/\s+/)[0] ?? '')
    const safeHref = sanitizeMarkdownHref(rawUrl)
    const label = alt.trim() || '图片'
    if (safeHref) {
      return `<a class="rp-md__link" href="${safeHref}" target="_blank" rel="noopener noreferrer">[图片: ${label}]</a>`
    }
    return `<span class="rp-md__blocked-link">[图片: ${label}]</span>`
  })

  // 普通链接语法 [text](url)
  out = out.replace(/\[([^\]]+)\]\(([^)\s]+(?:\s+&quot;[^&]*&quot;)?)\)/g, (_m, text: string, hrefPart: string) => {
    const rawUrl = decodeEscapedEntities(hrefPart.split(/\s+/)[0] ?? '')
    const safeHref = sanitizeMarkdownHref(rawUrl)
    if (safeHref) {
      return `<a class="rp-md__link" href="${safeHref}" target="_blank" rel="noopener noreferrer">${text}</a>`
    }
    return `<span class="rp-md__blocked-link">${text}（已拦截非安全协议链接）</span>`
  })

  // 加粗与斜体、删除线（先匹配双星号再单星号，避免局部错位）
  out = out.replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>')
  out = out.replace(/__([^_\n]+)__/g, '<strong>$1</strong>')
  out = out.replace(/~~([^~\n]+)~~/g, '<del>$1</del>')
  out = out.replace(/(^|[^\w*])\*([^*\n]+)\*(?!\*)/g, '$1<em>$2</em>')
  out = out.replace(/(^|[^\w_])_([^_\n]+)_(?!_)/g, '$1<em>$2</em>')

  return out
}

function decodeEscapedEntities(escaped: string): string {
  return escaped
    .replace(/&amp;/g, '&')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
}

/** 渲染行内 Markdown：先切分反引号行内代码片段，避免代码内部触发 emphasis 或链接替换。 */
export function renderInlineMarkdown(line: string): string {
  const parts = line.split(/(`[^`\n]+`)/g)
  return parts
    .map((part) => {
      if (part.length >= 2 && part.startsWith('`') && part.endsWith('`')) {
        return `<code class="rp-md__inline-code">${escapeHTML(part.slice(1, -1))}</code>`
      }
      return renderInlineSegment(part)
    })
    .join('')
}

function parseTableCells(row: string): string[] {
  const trimmed = row.trim().replace(/^\|/, '').replace(/\|$/, '')
  return trimmed.split('|').map((cell) => cell.trim())
}

function isTableDelimiterLine(line: string): boolean {
  const trimmed = line.trim()
  if (!trimmed.includes('|')) return false
  const cells = parseTableCells(trimmed)
  if (cells.length === 0) return false
  return cells.every((cell) => /^:?-{3,}:?$/.test(cell))
}

function isHorizontalRule(line: string): boolean {
  return /^(?:-{3,}|\*{3,}|_{3,})$/.test(line.trim())
}

/** 零外部依赖的安全 Markdown -> HTML 渲染器。所有非白名单链接及原始 HTML 均会被转义或拦截。 */
export function renderSafeMarkdown(markdown: string): string {
  const normalized = markdown.replace(/\0/g, '').replace(/\r\n?/g, '\n')
  if (!normalized.trim()) {
    return '<p class="rp-md__empty">（空 Markdown 文档）</p>'
  }

  const lines = normalized.split('\n')
  const blocks: string[] = []
  let paraLines: string[] = []
  let i = 0

  const flushParagraph = () => {
    if (paraLines.length === 0) return
    const html = paraLines.map((l) => renderInlineMarkdown(l)).join('<br />')
    blocks.push(`<p class="rp-md__p">${html}</p>`)
    paraLines = []
  }

  while (i < lines.length) {
    const line = lines[i]
    const trimmed = line.trim()

    // 空行结束当前段落
    if (!trimmed) {
      flushParagraph()
      i += 1
      continue
    }

    // 围栏代码块 ``` 或 ~~~
    const fenceMatch = /^(```+|~~~+)(.*)$/.exec(trimmed)
    if (fenceMatch) {
      flushParagraph()
      const fence = fenceMatch[1]
      const fenceChar = fence[0]
      const fenceLen = fence.length
      const lang = sanitizeCodeLang(fenceMatch[2])
      const codeLines: string[] = []
      i += 1
      while (i < lines.length) {
        const closeLine = lines[i].trim()
        if (
          closeLine.startsWith(fenceChar.repeat(fenceLen)) &&
          closeLine.replace(new RegExp(`^${fenceChar}+`), '').trim() === ''
        ) {
          i += 1
          break
        }
        codeLines.push(lines[i])
        i += 1
      }
      const langAttr = lang ? ` data-lang="${lang}"` : ''
      const langBadge = lang ? `<div class="rp-md__code-lang">${lang}</div>` : ''
      blocks.push(
        `<div class="rp-md__code-block">${langBadge}<pre class="rp-md__pre"><code class="rp-md__code"${langAttr}>${escapeHTML(codeLines.join('\n'))}</code></pre></div>`
      )
      continue
    }

    // 标题 # ~ ######
    const headingMatch = /^(#{1,6})\s+(.+)$/.exec(trimmed)
    if (headingMatch) {
      flushParagraph()
      const level = headingMatch[1].length
      blocks.push(`<h${level} class="rp-md__h${level}">${renderInlineMarkdown(headingMatch[2].trim())}</h${level}>`)
      i += 1
      continue
    }

    // 分隔线
    if (isHorizontalRule(trimmed)) {
      flushParagraph()
      blocks.push('<hr class="rp-md__hr" />')
      i += 1
      continue
    }

    // GFM 表格
    if (trimmed.includes('|') && i + 1 < lines.length && isTableDelimiterLine(lines[i + 1])) {
      flushParagraph()
      const headers = parseTableCells(trimmed)
      i += 2
      const rows: string[][] = []
      while (i < lines.length && lines[i].trim().includes('|') && lines[i].trim() !== '') {
        rows.push(parseTableCells(lines[i]))
        i += 1
      }
      const thHtml = headers.map((h) => `<th>${renderInlineMarkdown(h)}</th>`).join('')
      const bodyHtml = rows
        .map((r) => {
          const cells = headers.map((_, idx) => `<td>${renderInlineMarkdown(r[idx] ?? '')}</td>`).join('')
          return `<tr>${cells}</tr>`
        })
        .join('')
      blocks.push(
        `<div class="rp-md__table-wrap"><table class="rp-md__table"><thead><tr>${thHtml}</tr></thead><tbody>${bodyHtml}</tbody></table></div>`
      )
      continue
    }

    // 引用块 >
    if (/^>\s?/.test(trimmed)) {
      flushParagraph()
      const quoteLines: string[] = []
      while (i < lines.length && /^>\s?/.test(lines[i].trim())) {
        quoteLines.push(lines[i].trim().replace(/^>\s?/, ''))
        i += 1
      }
      const quoteHtml = quoteLines.map((q) => renderInlineMarkdown(q)).join('<br />')
      blocks.push(`<blockquote class="rp-md__blockquote">${quoteHtml}</blockquote>`)
      continue
    }

    // 无序列表 / 有序列表
    const ulMatch = /^[-*+]\s+(.+)$/.exec(trimmed)
    const olMatch = /^\d+\.\s+(.+)$/.exec(trimmed)
    if (ulMatch || olMatch) {
      flushParagraph()
      const isOrdered = Boolean(olMatch)
      const tag = isOrdered ? 'ol' : 'ul'
      const itemPattern = isOrdered ? /^\d+\.\s+(.+)$/ : /^[-*+]\s+(.+)$/
      const items: string[] = []
      while (i < lines.length) {
        const m = itemPattern.exec(lines[i].trim())
        if (!m) break
        items.push(`<li class="rp-md__li">${renderInlineMarkdown(m[1])}</li>`)
        i += 1
      }
      blocks.push(`<${tag} class="rp-md__list rp-md__list--${tag}">${items.join('')}</${tag}>`)
      continue
    }

    paraLines.push(line)
    i += 1
  }

  flushParagraph()
  return blocks.join('\n')
}
