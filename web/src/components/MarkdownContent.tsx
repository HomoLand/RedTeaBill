import React from 'react'

interface MarkdownContentProps {
  content: string
  className?: string
  streaming?: boolean
}

type Align = 'left' | 'center' | 'right'

const STREAM_CURSOR = (
  <span
    aria-hidden="true"
    className="inline-block w-1.5 h-3.5 ml-0.5 align-middle bg-[var(--accent)] animate-pulse"
  />
)

function isSafeHttpURL(raw: string): boolean {
  const s = raw.trim()
  if (!/^https?:\/\//i.test(s)) return false
  if (/[\s<>\u0000-\u001f\u007f]/.test(s)) return false
  try {
    const parsed = new URL(s)
    return (parsed.protocol === 'http:' || parsed.protocol === 'https:') && Boolean(parsed.hostname)
  } catch {
    return false
  }
}

function splitTableRow(line: string): string[] {
  let s = line.trim()
  if (s.startsWith('|')) s = s.slice(1)
  if (s.endsWith('|') && !s.endsWith('\\|')) s = s.slice(0, -1)
  const cells: string[] = []
  let cur = ''
  let inCode = false
  for (let i = 0; i < s.length; i++) {
    if (s[i] === '\\' && i + 1 < s.length && (s[i + 1] === '|' || s[i + 1] === '`')) {
      cur += s[i + 1]
      i++
      continue
    }
    if (s[i] === '`') {
      inCode = !inCode
      cur += s[i]
      continue
    }
    if (!inCode && s[i] === '|') {
      cells.push(cur.trim())
      cur = ''
      continue
    }
    cur += s[i]
  }
  cells.push(cur.trim())
  return cells
}

function isTableSeparator(line: string): boolean {
  const trimmed = line.trim()
  if (!trimmed.includes('-')) return false
  return (
    /^\|?\s*:?-{1,}:?\s*(\|\s*:?-{1,}:?\s*)+\|?$/.test(trimmed) ||
    /^\|\s*:?-{1,}:?\s*\|$/.test(trimmed)
  )
}

function parseAlignments(sepLine: string): Align[] {
  return splitTableRow(sepLine).map((cell) => {
    const c = cell.trim()
    const left = c.startsWith(':')
    const right = c.endsWith(':')
    if (left && right) return 'center'
    if (right) return 'right'
    return 'left'
  })
}

function alignClass(align: Align | undefined): string {
  if (align === 'right') return 'text-right'
  if (align === 'center') return 'text-center'
  return 'text-left'
}

function isHorizontalRule(line: string): boolean {
  return /^\s*(?:---+|\*\*\*+|___+)\s*$/.test(line)
}

function matchUnorderedList(line: string): string | null {
  const m = line.match(/^\s*(?:[-*•])\s+(.*)$/)
  return m ? m[1] : null
}

function matchOrderedList(line: string): { num: number; text: string } | null {
  const m = line.match(/^\s*(\d+)[.)]\s+(.*)$/)
  return m ? { num: parseInt(m[1], 10), text: m[2] } : null
}

function isBlockStart(lines: string[], idx: number): boolean {
  const line = lines[idx]
  if (!line || line.trim() === '') return true
  if (/^\s*```/.test(line)) return true
  if (/^\s*#{1,4}\s+/.test(line)) return true
  if (isHorizontalRule(line)) return true
  if (/^\s*>/.test(line)) return true
  if (matchUnorderedList(line) !== null) return true
  if (matchOrderedList(line) !== null) return true
  if (idx + 1 < lines.length && line.includes('|') && isTableSeparator(lines[idx + 1])) return true
  return false
}

function renderInline(text: string, keyPrefix: string, depth = 0): React.ReactNode[] {
  if (!text) return []
  if (depth >= 4) return [text]

  const out: React.ReactNode[] = []
  let plain = ''
  let i = 0
  let k = 0

  const flushPlain = () => {
    if (plain) {
      out.push(plain)
      plain = ''
    }
  }

  while (i < text.length) {
    const ch = text[i]

    // Inline code `...`
    if (ch === '`') {
      const end = text.indexOf('`', i + 1)
      if (end > i + 1) {
        flushPlain()
        out.push(
          <code
            key={`${keyPrefix}-c-${k++}`}
            className="px-1 py-0.5 rounded bg-[var(--surface-2)] border border-[var(--border)]/70 font-mono text-[11px] text-[var(--text)]"
          >
            {text.slice(i + 1, end)}
          </code>
        )
        i = end + 1
        continue
      }
    }

    // Safe link [label](url)
    if (ch === '[') {
      const closeBracket = text.indexOf(']', i + 1)
      if (closeBracket > i + 1 && text[closeBracket + 1] === '(') {
        const closeParen = text.indexOf(')', closeBracket + 2)
        if (closeParen > closeBracket + 2) {
          const label = text.slice(i + 1, closeBracket)
          const url = text.slice(closeBracket + 2, closeParen).trim()
          if (isSafeHttpURL(url)) {
            flushPlain()
            out.push(
              <a
                key={`${keyPrefix}-a-${k++}`}
                href={url}
                target="_blank"
                rel="noopener noreferrer"
                className="text-[var(--accent)] underline underline-offset-2 hover:opacity-85 break-all"
              >
                {renderInline(label, `${keyPrefix}-al-${k}`, depth + 1)}
              </a>
            )
            i = closeParen + 1
            continue
          }
        }
      }
    }

    // Bold **...** or __...__
    if (
      (ch === '*' && text[i + 1] === '*') ||
      (ch === '_' && text[i + 1] === '_')
    ) {
      const marker = ch + ch
      const end = text.indexOf(marker, i + 2)
      if (end > i + 2) {
        const inner = text.slice(i + 2, end)
        if (inner.trim() !== '') {
          flushPlain()
          out.push(
            <strong key={`${keyPrefix}-b-${k++}`} className="font-semibold text-[var(--text)]">
              {renderInline(inner, `${keyPrefix}-bi-${k}`, depth + 1)}
            </strong>
          )
          i = end + 2
          continue
        }
      }
    }

    // Strikethrough ~~...~~
    if (ch === '~' && text[i + 1] === '~') {
      const end = text.indexOf('~~', i + 2)
      if (end > i + 2) {
        const inner = text.slice(i + 2, end)
        if (inner.trim() !== '') {
          flushPlain()
          out.push(
            <del key={`${keyPrefix}-s-${k++}`} className="line-through text-[var(--text-muted)]">
              {renderInline(inner, `${keyPrefix}-si-${k}`, depth + 1)}
            </del>
          )
          i = end + 2
          continue
        }
      }
    }

    // Italic *...* (require non-space inner boundaries; never single _ so identifiers stay intact)
    if (ch === '*' && text[i + 1] !== '*' && text[i + 1] && !/\s/.test(text[i + 1])) {
      let end = text.indexOf('*', i + 1)
      while (end !== -1) {
        if (text[end + 1] === '*') {
          end = text.indexOf('*', end + 2)
          continue
        }
        if (end > i + 1 && !/\s/.test(text[end - 1])) {
          break
        }
        end = text.indexOf('*', end + 1)
      }
      if (end > i + 1) {
        const inner = text.slice(i + 1, end)
        flushPlain()
        out.push(
          <em key={`${keyPrefix}-i-${k++}`} className="italic">
            {renderInline(inner, `${keyPrefix}-ii-${k}`, depth + 1)}
          </em>
        )
        i = end + 1
        continue
      }
    }

    plain += ch
    i++
  }

  flushPlain()
  return out
}

function renderTaskOrInline(text: string, keyPrefix: string): React.ReactNode[] {
  const checked = text.match(/^\[[xX]\]\s+(.*)$/)
  if (checked) {
    return [
      <span key={`${keyPrefix}-chk`} className="mr-1 text-emerald-600 dark:text-emerald-400">
        ☑
      </span>,
      ...renderInline(checked[1], `${keyPrefix}-t`),
    ]
  }
  const unchecked = text.match(/^\[\s\]\s+(.*)$/)
  if (unchecked) {
    return [
      <span key={`${keyPrefix}-unchk`} className="mr-1 text-[var(--text-muted)]">
        ☐
      </span>,
      ...renderInline(unchecked[1], `${keyPrefix}-t`),
    ]
  }
  return renderInline(text, keyPrefix)
}

export const MarkdownContent: React.FC<MarkdownContentProps> = React.memo(({
  content,
  className = '',
  streaming = false,
}) => {
  const normalized = (content || '').replace(/\r\n/g, '\n').replace(/\r/g, '\n')
  if (!normalized && !streaming) return null

  const lines = normalized.split('\n')
  const blocks: { node: React.ReactNode; inlineCursorSupported: boolean; makeWithCursor?: () => React.ReactNode }[] = []

  let i = 0
  let bk = 0

  while (i < lines.length) {
    const line = lines[i]

    if (line.trim() === '') {
      i++
      continue
    }

    // 1. Fenced code block
    const fenceMatch = line.match(/^\s*```([\w+-]*)\s*$/)
    if (fenceMatch) {
      const codeLines: string[] = []
      i++
      while (i < lines.length && !/^\s*```\s*$/.test(lines[i])) {
        codeLines.push(lines[i])
        i++
      }
      if (i < lines.length && /^\s*```\s*$/.test(lines[i])) {
        i++
      }
      const key = `code-${bk++}`
      const codeText = codeLines.join('\n')
      blocks.push({
        inlineCursorSupported: false,
        node: (
          <pre
            key={key}
            className="rounded-md border border-[var(--border)] bg-[var(--surface)]/80 px-2.5 py-2 overflow-x-auto text-[11px] font-mono leading-relaxed text-[var(--text)]"
          >
            <code>{codeText}</code>
          </pre>
        ),
      })
      continue
    }

    // 2. GFM Table
    if (i + 1 < lines.length && line.includes('|') && isTableSeparator(lines[i + 1])) {
      const headers = splitTableRow(line)
      const aligns = parseAlignments(lines[i + 1])
      i += 2
      const rows: string[][] = []
      while (i < lines.length && lines[i].trim() !== '' && lines[i].includes('|') && !/^\s*(?:```|>)/.test(lines[i])) {
        rows.push(splitTableRow(lines[i]))
        i++
      }
      const key = `tbl-${bk++}`
      const colCount = Math.max(headers.length, ...rows.map((r) => r.length))
      blocks.push({
        inlineCursorSupported: false,
        node: (
          <div
            key={key}
            className="rounded-lg border border-[var(--border)] bg-[var(--surface)]/70 overflow-hidden"
          >
            <div className="overflow-x-auto">
              <table className="w-full text-[11.5px] border-collapse">
                <thead>
                  <tr className="bg-[var(--surface-2)]/70 text-[var(--text-muted)] border-b border-[var(--border)]">
                    {Array.from({ length: colCount }, (_, ci) => (
                      <th
                        key={ci}
                        className={`px-2.5 py-1.5 font-medium whitespace-nowrap ${alignClass(aligns[ci])}`}
                      >
                        {renderInline(headers[ci] || '', `${key}-h-${ci}`)}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border)]/60">
                  {rows.map((row, ri) => (
                    <tr key={ri} className="hover:bg-[var(--surface-2)]/30">
                      {Array.from({ length: colCount }, (_, ci) => (
                        <td
                          key={ci}
                          className={`px-2.5 py-1.5 tabular-nums whitespace-nowrap ${alignClass(aligns[ci])} ${
                            ci === 0
                              ? 'font-medium text-[var(--text)]'
                              : 'text-[var(--text-secondary)]'
                          }`}
                        >
                          {renderInline(row[ci] || '', `${key}-r-${ri}-c-${ci}`)}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ),
      })
      continue
    }

    // 3. Heading
    const headingMatch = line.match(/^\s*(#{1,4})\s+(.+?)(?:\s+#+)?\s*$/)
    if (headingMatch) {
      const level = headingMatch[1].length
      const title = headingMatch[2]
      const key = `hd-${bk++}`
      const cls =
        level <= 2
          ? 'text-[13px] font-semibold text-[var(--text)] leading-snug pt-0.5'
          : 'text-xs font-semibold text-[var(--text)] leading-snug pt-0.5'
      const build = (withCursor: boolean) =>
        level <= 2 ? (
          <h4 key={key} className={cls}>
            {renderInline(title, key)}
            {withCursor && STREAM_CURSOR}
          </h4>
        ) : (
          <h5 key={key} className={cls}>
            {renderInline(title, key)}
            {withCursor && STREAM_CURSOR}
          </h5>
        )
      blocks.push({
        inlineCursorSupported: true,
        node: build(false),
        makeWithCursor: () => build(true),
      })
      i++
      continue
    }

    // 4. Horizontal rule (must precede unordered list check)
    if (isHorizontalRule(line)) {
      const key = `hr-${bk++}`
      blocks.push({
        inlineCursorSupported: false,
        node: <hr key={key} className="border-0 border-t border-[var(--border)]/80 my-1.5" />,
      })
      i++
      continue
    }

    // 5. Blockquote
    if (/^\s*>/.test(line)) {
      const qLines: string[] = []
      while (i < lines.length && /^\s*>/.test(lines[i])) {
        qLines.push(lines[i].replace(/^\s*>\s?/, ''))
        i++
      }
      const key = `bq-${bk++}`
      const build = (withCursor: boolean) => (
        <blockquote
          key={key}
          className="border-l-2 border-[var(--accent)]/60 pl-2.5 py-0.5 text-[var(--text-muted)] space-y-1"
        >
          {qLines.map((ql, qi) => (
            <p key={qi} className="leading-relaxed break-words">
              {renderInline(ql, `${key}-${qi}`)}
              {withCursor && qi === qLines.length - 1 && STREAM_CURSOR}
            </p>
          ))}
        </blockquote>
      )
      blocks.push({
        inlineCursorSupported: true,
        node: build(false),
        makeWithCursor: () => build(true),
      })
      continue
    }

    // 6. Unordered list
    if (matchUnorderedList(line) !== null) {
      const items: string[] = []
      while (i < lines.length) {
        const item = matchUnorderedList(lines[i])
        if (item === null) break
        items.push(item)
        i++
      }
      const key = `ul-${bk++}`
      const build = (withCursor: boolean) => (
        <ul key={key} className="list-disc pl-4 space-y-0.5 leading-relaxed">
          {items.map((it, ii) => (
            <li key={ii} className="break-words">
              {renderTaskOrInline(it, `${key}-${ii}`)}
              {withCursor && ii === items.length - 1 && STREAM_CURSOR}
            </li>
          ))}
        </ul>
      )
      blocks.push({
        inlineCursorSupported: true,
        node: build(false),
        makeWithCursor: () => build(true),
      })
      continue
    }

    // 7. Ordered list
    const ordFirst = matchOrderedList(line)
    if (ordFirst !== null) {
      const startNum = ordFirst.num
      const items: string[] = []
      while (i < lines.length) {
        const item = matchOrderedList(lines[i])
        if (item === null) break
        items.push(item.text)
        i++
      }
      const key = `ol-${bk++}`
      const build = (withCursor: boolean) => (
        <ol
          key={key}
          start={startNum > 0 ? startNum : 1}
          className="list-decimal pl-4 space-y-0.5 leading-relaxed"
        >
          {items.map((it, ii) => (
            <li key={ii} className="break-words">
              {renderInline(it, `${key}-${ii}`)}
              {withCursor && ii === items.length - 1 && STREAM_CURSOR}
            </li>
          ))}
        </ol>
      )
      blocks.push({
        inlineCursorSupported: true,
        node: build(false),
        makeWithCursor: () => build(true),
      })
      continue
    }

    // 8. Paragraph
    const pLines: string[] = []
    while (i < lines.length && lines[i].trim() !== '' && (pLines.length === 0 || !isBlockStart(lines, i))) {
      pLines.push(lines[i])
      i++
    }
    const key = `p-${bk++}`
    const build = (withCursor: boolean) => (
      <p key={key} className="leading-relaxed break-words">
        {pLines.map((pl, pi) => (
          <React.Fragment key={pi}>
            {pi > 0 && <br />}
            {renderInline(pl, `${key}-${pi}`)}
          </React.Fragment>
        ))}
        {withCursor && STREAM_CURSOR}
      </p>
    )
    blocks.push({
      inlineCursorSupported: true,
      node: build(false),
      makeWithCursor: () => build(true),
    })
  }

  let cursorAttached = false
  const rendered = blocks.map((b, idx) => {
    if (streaming && idx === blocks.length - 1 && b.inlineCursorSupported && b.makeWithCursor) {
      cursorAttached = true
      return b.makeWithCursor()
    }
    return b.node
  })

  return (
    <div className={`space-y-2 ${className}`}>
      {rendered}
      {streaming && !cursorAttached && <div>{STREAM_CURSOR}</div>}
    </div>
  )
})
