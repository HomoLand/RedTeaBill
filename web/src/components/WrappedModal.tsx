import React, { useEffect, useMemo, useRef, useState } from 'react'
import { Download, Loader2, Sparkles, ShieldCheck, Coffee, Zap, Award, Moon } from 'lucide-react'
import {
  api,
  apiStream,
  fmtMoney,
  fmtRedTeaCompound,
  getRedTeaUnitScale,
  isAbortError,
  resolveRedTeaUnit,
} from '../lib/api'
import { Lang, createTranslator } from '../i18n'
import { Modal } from './Modal'
import { FluentBadge, FluentSelect, FluentToggle, type ToastFn } from './FluentUI'
import { AIStreamStatus } from './AIStreamStatus'
import { SegmentedControl } from './PagePrimitives'

interface WrappedNameValue {
  name: string
  redacted_name?: string
  value: number
}

interface WrappedNodeHighlight {
  name: string
  redacted_name: string
  util_pct: number
  monthly_cost: number
}

interface WrappedReport {
  period: string
  mode: 'year' | 'month' | string
  currency: string
  total_paid: number
  total_rtb: number
  total_cases: number
  discount_saved: number
  bill_count: number
  active_subs_count: number
  domains_count: number
  power_kwh: number
  power_cost: number
  power_rtb: number
  peak_month?: string
  peak_month_amount?: number
  top_categories: WrappedNameValue[]
  top_vendors: WrappedNameValue[]
  best_value_node?: WrappedNodeHighlight
  idlest_node?: WrappedNodeHighlight
  persona_title: string
  persona_tagline: string
  highlights: string[]
}

interface WrappedCommentary {
  persona_title: string
  persona_tagline: string
  roasts: string[]
  model: string
}

interface WrappedModalProps {
  lang: Lang
  open: boolean
  aiEnabled?: boolean
  initialYear?: number
  initialMonth?: number
  onClose: () => void
  onToast?: ToastFn
}

function drawRoundedRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number
) {
  const rad = Math.min(r, w / 2, h / 2)
  ctx.beginPath()
  ctx.moveTo(x + rad, y)
  ctx.arcTo(x + w, y, x + w, y + h, rad)
  ctx.arcTo(x + w, y + h, x, y + h, rad)
  ctx.arcTo(x, y + h, x, y, rad)
  ctx.arcTo(x, y, x + w, y, rad)
  ctx.closePath()
}

function fitCanvasText(
  ctx: CanvasRenderingContext2D,
  text: string,
  maxWidth: number
): string {
  const clean = text.trim()
  if (!clean || maxWidth <= 0) return ''
  if (ctx.measureText(clean).width <= maxWidth) return clean
  const ellipsis = '…'
  const ellW = ctx.measureText(ellipsis).width
  if (ellW >= maxWidth) return ellipsis
  let out = ''
  for (const ch of clean) {
    if (ctx.measureText(out + ch).width + ellW > maxWidth) break
    out += ch
  }
  return out.trimEnd() + ellipsis
}

function wrapCanvasText(
  ctx: CanvasRenderingContext2D,
  text: string,
  maxWidth: number,
  maxLines = 2
): string[] {
  const clean = text.trim()
  if (!clean || maxWidth <= 0 || maxLines <= 0) return []
  const lines: string[] = []
  let line = ''
  const chars = Array.from(clean)
  for (let i = 0; i < chars.length; i++) {
    const ch = chars[i]
    const test = line + ch
    if (ctx.measureText(test).width > maxWidth && line) {
      if (lines.length + 1 >= maxLines) {
        const rest = (line + chars.slice(i).join('')).trim()
        lines.push(fitCanvasText(ctx, rest, maxWidth))
        return lines
      }
      // Prefer breaking on whitespace for Latin text when available near line end
      const lastSpace = line.lastIndexOf(' ')
      if (lastSpace > Math.floor(line.length * 0.55) && ch !== ' ') {
        lines.push(line.slice(0, lastSpace).trimEnd())
        line = (line.slice(lastSpace + 1) + ch).trimStart()
      } else {
        lines.push(line.trimEnd())
        line = ch === ' ' ? '' : ch
      }
    } else {
      line = test
    }
  }
  if (line.trim()) lines.push(line.trim())
  return lines
}

function formatSavedStat(rep: WrappedReport, sanitized: boolean, lang: Lang): string {
  const paid = Number(rep.total_paid) || 0
  const saved = Number(rep.discount_saved) || 0
  if (sanitized) {
    const gross = paid + saved
    return `${gross > 0 ? Math.round((saved / gross) * 100) : 0}%`
  }
  return fmtMoney(saved, rep.currency, lang)
}

function formatVendorLabel(v: WrappedNameValue, idx: number, sanitized: boolean): string {
  if (sanitized) return v.redacted_name || `Vendor ${String.fromCharCode(65 + idx)}`
  return v.name || `Vendor ${String.fromCharCode(65 + idx)}`
}

function formatVendorValue(
  v: WrappedNameValue,
  rep: WrappedReport,
  vendorDenom: number,
  sanitized: boolean,
  lang: Lang
): string {
  const val = Number(v.value) || 0
  if (sanitized) {
    const pct = vendorDenom > 0 ? Math.min(100, Math.round((val / vendorDenom) * 100)) : 0
    return `${pct}%`
  }
  return fmtMoney(val, rep.currency, lang)
}

function formatNodeName(
  node: WrappedNodeHighlight | undefined,
  fallbackLabel: string,
  sanitized: boolean
): string {
  if (!node) return '—'
  if (sanitized) return node.redacted_name || fallbackLabel
  return node.name || fallbackLabel
}

const FIAT_SYMBOL_RE = /[¥$€£￥]\s*\d[\d,]*(?:\.\d+)?/g
const FIAT_CODE_RE = /\b\d[\d,]*(?:\.\d+)?\s*(?:CNY|USD|EUR|GBP|JPY|HKD|TWD|SGD|AUD|CAD|KRW|VND|RMB)\b/gi
const FIAT_ZH_UNIT_RE =
  /\d[\d,]*(?:\.\d+)?\s*(?:\u5143|\u7f8e\u5143|\u7f8e\u91d1|\u6b27\u5143|\u82f1\u9551|\u65e5\u5143|\u6e2f\u5e01|\u4eba\u6c11\u5e01|\u5757\u94b1|\u5757)/g

function scrubFiatFromText(text: string): string {
  return text
    .replace(FIAT_SYMBOL_RE, '•••')
    .replace(FIAT_CODE_RE, '•••')
    .replace(FIAT_ZH_UNIT_RE, '•••')
}

function buildWrappedHero(
  rep: WrappedReport,
  sanitized: boolean,
  lang: Lang,
  bottlesUnit: string,
  casesUnit: string
): { valueText: string; unitText: string; subText: string } {
  const totalRtb = Number.isFinite(Number(rep.total_rtb)) ? Number(rep.total_rtb) : 0
  const totalCases = Number.isFinite(Number(rep.total_cases)) ? Number(rep.total_cases) : 0
  const totalPaid = Number.isFinite(Number(rep.total_paid)) ? Number(rep.total_paid) : 0
  const isRtb = (rep.currency || '').toUpperCase() === 'RTB'
  const rtbAuto = isRtb && getRedTeaUnitScale() === 'auto'
  const promotes = rtbAuto && Math.round(Math.abs(totalRtb) * 10) / 10 >= 24
  const scaled = promotes
    ? resolveRedTeaUnit(Math.abs(totalRtb) < 24 ? (totalRtb < 0 ? -24 : 24) : totalRtb, lang, 'auto')
    : null
  const heroNum = scaled ? scaled.value : totalRtb
  const roundedHero = Math.round(heroNum * 10) / 10
  const valueText = Number.isInteger(roundedHero) ? String(roundedHero) : roundedHero.toFixed(1)
  const unitText = scaled ? scaled.unit : bottlesUnit

  let subText: string
  if (promotes) {
    subText = `${fmtRedTeaCompound(totalRtb, lang)} · ${Math.round(Math.abs(totalRtb))} ${bottlesUnit}`
  } else {
    const subParts = [`≈ ${totalCases.toFixed(1)} ${casesUnit}`]
    if (!sanitized && !isRtb) {
      subParts.push(fmtMoney(totalPaid, rep.currency, lang))
    }
    subText = subParts.join(' · ')
  }
  return { valueText, unitText, subText }
}

function formatPowerStat(rep: WrappedReport, lang: Lang): string {
  const kwh = Math.round(Number(rep.power_kwh) || 0)
  const rtb = Number.isFinite(Number(rep.power_rtb)) ? Number(rep.power_rtb) : 0
  if (rtb <= 0) return `${kwh} kWh`
  const promotes = getRedTeaUnitScale() === 'auto' && Math.round(Math.abs(rtb) * 10) / 10 >= 24
  if (promotes) {
    const scaled = resolveRedTeaUnit(Math.abs(rtb) < 24 ? 24 : rtb, lang, 'auto')
    return `${kwh} kWh · ${scaled.value.toFixed(1)} ${scaled.shortUnit}`
  }
  return `${kwh} kWh · ${Math.round(rtb)} RTB`
}

function exportWrappedPNG(
  rep: WrappedReport,
  personaTitle: string,
  personaTagline: string,
  notes: string[],
  sanitized: boolean,
  lang: Lang,
  labels: {
    brand: string
    subtitle: string
    sanitizedBadge: string
    bottlesUnit: string
    casesUnit: string
    subs: string
    domains: string
    saved: string
    power: string
    topCats: string
    topVendors: string
    bestNode: string
    idlestNode: string
    footer: string
    noData: string
    catLabel: (cat: string) => string
  }
) {
  const W = 780
  const DPR = 2
  const padX = 64
  const contentW = W - padX * 2
  const fontSans =
    '-apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif'

  // Pre-measure dynamic text blocks on a scratch context to compute exact canvas height H
  const measureCanvas = document.createElement('canvas')
  const mctx = measureCanvas.getContext('2d')
  if (!mctx) {
    throw new Error('Canvas 2D unavailable')
  }

  // Pick optimal title size so long titles fit cleanly without clipping
  let titleFontSize = 40
  for (const sz of [40, 34, 28, 24]) {
    mctx.font = `800 ${sz}px ${fontSans}`
    titleFontSize = sz
    if (mctx.measureText(personaTitle).width <= contentW) break
  }
  mctx.font = `800 ${titleFontSize}px ${fontSans}`
  const fittedTitle = fitCanvasText(mctx, personaTitle, contentW)

  mctx.font = `400 18px ${fontSans}`
  const taglineLines = wrapCanvasText(mctx, personaTagline, contentW, 2)

  const cats = (rep.top_categories || []).slice(0, 4)
  const vendors = (rep.top_vendors || []).slice(0, 4)
  const cleanNotes = notes.map((n) => n.trim()).filter(Boolean).slice(0, 3)

  mctx.font = `500 14px ${fontSans}`
  const wrappedNotes = cleanNotes.map((n) => wrapCanvasText(mctx, `• ${n}`, contentW - 40, 2))

  // Compute vertical positions dynamically so zero overlap and zero dead void
  const headerBottom = 114
  const titleY = headerBottom + 42
  const taglineStartY = titleY + Math.round(titleFontSize * 0.72) + 14
  const taglineHeight = taglineLines.length > 0 ? taglineLines.length * 25 : 0
  const heroY = taglineStartY + taglineHeight + 20
  const heroH = 166
  const statY = heroY + heroH + 22
  const statH = 88
  const statGap = 16
  const statSectionH = statH * 2 + statGap

  let curY = statY + statSectionH + 34
  const catsHeaderY = curY
  const catsSectionH = cats.length > 0 ? 26 + cats.length * 34 : 0
  if (cats.length > 0) {
    curY += catsSectionH + 18
  }

  const midCardY = curY
  const midCardH = 184
  curY = midCardY + midCardH + 20

  const noteLineH = 22
  const noteBlockGap = 8
  const totalNoteLines = wrappedNotes.reduce((sum, ls) => sum + ls.length, 0)
  const notesBoxH =
    wrappedNotes.length > 0
      ? 28 + totalNoteLines * noteLineH + Math.max(0, wrappedNotes.length - 1) * noteBlockGap
      : 0
  const notesY = curY
  if (notesBoxH > 0) {
    curY = notesY + notesBoxH + 24
  }

  const footerY = curY + 26
  const H = footerY + 54

  const canvas = document.createElement('canvas')
  canvas.width = W * DPR
  canvas.height = H * DPR
  const ctx = canvas.getContext('2d')
  if (!ctx) {
    throw new Error('Canvas 2D unavailable')
  }
  ctx.scale(DPR, DPR)

  // Background gradient
  const bg = ctx.createLinearGradient(0, 0, W, H)
  bg.addColorStop(0, '#181312')
  bg.addColorStop(0.45, '#241816')
  bg.addColorStop(1, '#141111')
  ctx.fillStyle = bg
  ctx.fillRect(0, 0, W, H)

  // Warm ambient glows
  const glow1 = ctx.createRadialGradient(620, 140, 20, 620, 140, 340)
  glow1.addColorStop(0, 'rgba(224, 90, 71, 0.24)')
  glow1.addColorStop(1, 'rgba(224, 90, 71, 0)')
  ctx.fillStyle = glow1
  ctx.fillRect(0, 0, W, H)

  const glow2 = ctx.createRadialGradient(140, H - 220, 20, 140, H - 220, 320)
  glow2.addColorStop(0, 'rgba(245, 158, 11, 0.14)')
  glow2.addColorStop(1, 'rgba(245, 158, 11, 0)')
  ctx.fillStyle = glow2
  ctx.fillRect(0, 0, W, H)

  // Outer card frame
  drawRoundedRect(ctx, 28, 28, W - 56, H - 56, 28)
  ctx.strokeStyle = 'rgba(255, 255, 255, 0.10)'
  ctx.lineWidth = 1.5
  ctx.stroke()

  // Header brand & period pill
  ctx.fillStyle = '#e05a47'
  drawRoundedRect(ctx, padX, 64, 36, 36, 10)
  ctx.fill()
  ctx.fillStyle = '#fff'
  ctx.font = `700 18px ${fontSans}`
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  ctx.fillText('R', padX + 18, 83)

  ctx.textAlign = 'left'
  ctx.fillStyle = '#f5f0ee'
  ctx.font = `700 22px ${fontSans}`
  ctx.fillText(labels.brand, padX + 48, 76)
  ctx.fillStyle = '#a89f9b'
  ctx.font = `500 13px ${fontSans}`
  ctx.fillText(labels.subtitle, padX + 48, 96)

  // Period pill
  const pillText = rep.period
  ctx.font = `700 15px ${fontSans}`
  const pillW = Math.max(92, ctx.measureText(pillText).width + 28)
  drawRoundedRect(ctx, W - padX - pillW, 66, pillW, 32, 16)
  ctx.fillStyle = 'rgba(224, 90, 71, 0.18)'
  ctx.fill()
  ctx.strokeStyle = 'rgba(224, 90, 71, 0.45)'
  ctx.lineWidth = 1
  ctx.stroke()
  ctx.fillStyle = '#ff8c7a'
  ctx.textAlign = 'center'
  ctx.fillText(pillText, W - padX - pillW / 2, 82)

  if (sanitized) {
    ctx.font = `600 12px ${fontSans}`
    const sW = ctx.measureText(labels.sanitizedBadge).width + 20
    drawRoundedRect(ctx, W - padX - pillW - sW - 10, 69, sW, 26, 13)
    ctx.fillStyle = 'rgba(16, 185, 129, 0.16)'
    ctx.fill()
    ctx.strokeStyle = 'rgba(16, 185, 129, 0.4)'
    ctx.stroke()
    ctx.fillStyle = '#6ee7b7'
    ctx.fillText(labels.sanitizedBadge, W - padX - pillW - 10 - sW / 2, 82)
  }

  // Persona headline
  ctx.textAlign = 'left'
  ctx.fillStyle = '#ffffff'
  ctx.font = `800 ${titleFontSize}px ${fontSans}`
  ctx.fillText(fittedTitle, padX, titleY)

  ctx.fillStyle = '#d1c7c2'
  ctx.font = `400 18px ${fontSans}`
  taglineLines.forEach((line, idx) => {
    ctx.fillText(line, padX, taglineStartY + idx * 25)
  })

  // Hero spend panel
  drawRoundedRect(ctx, padX, heroY, contentW, heroH, 20)
  ctx.fillStyle = 'rgba(255, 255, 255, 0.045)'
  ctx.fill()
  ctx.strokeStyle = 'rgba(224, 90, 71, 0.30)'
  ctx.lineWidth = 1
  ctx.stroke()

  const totalPaid = Number(rep.total_paid) || 0
  const hero = buildWrappedHero(rep, sanitized, lang, labels.bottlesUnit, labels.casesUnit)
  ctx.fillStyle = '#ff9a8b'
  ctx.font = `800 62px ${fontSans}`
  ctx.fillText(hero.valueText, padX + 32, heroY + 70)
  const rtbW = ctx.measureText(hero.valueText).width
  ctx.fillStyle = '#e6ddd9'
  ctx.font = `600 22px ${fontSans}`
  ctx.fillText(
    fitCanvasText(ctx, hero.unitText, contentW - 64 - rtbW - 12),
    padX + 32 + rtbW + 12,
    heroY + 80
  )

  ctx.fillStyle = '#a89f9b'
  ctx.font = `500 17px ${fontSans}`
  ctx.fillText(fitCanvasText(ctx, hero.subText, contentW - 64), padX + 32, heroY + 132)

  // 2x2 stat grid
  const statW = (contentW - statGap) / 2
  const stats = [
    { label: labels.subs, value: `${Number(rep.active_subs_count) || 0}` },
    { label: labels.domains, value: `${Number(rep.domains_count) || 0}` },
    { label: labels.saved, value: formatSavedStat(rep, sanitized, lang) },
    { label: labels.power, value: formatPowerStat(rep, lang) },
  ]
  stats.forEach((st, idx) => {
    const col = idx % 2
    const row = Math.floor(idx / 2)
    const sx = padX + col * (statW + statGap)
    const sy = statY + row * (statH + statGap)
    drawRoundedRect(ctx, sx, sy, statW, statH, 16)
    ctx.fillStyle = 'rgba(255,255,255,0.035)'
    ctx.fill()
    ctx.strokeStyle = 'rgba(255,255,255,0.08)'
    ctx.stroke()

    ctx.textAlign = 'left'
    ctx.fillStyle = '#9e9590'
    ctx.font = `500 13.5px ${fontSans}`
    ctx.fillText(fitCanvasText(ctx, st.label, statW - 44), sx + 22, sy + 28)
    ctx.fillStyle = '#f5f0ee'
    ctx.font = `700 22px ${fontSans}`
    ctx.fillText(fitCanvasText(ctx, st.value, statW - 44), sx + 22, sy + 60)
  })

  // Top Categories bar section (only when non-empty)
  if (cats.length > 0) {
    let cy = catsHeaderY
    ctx.textAlign = 'left'
    ctx.fillStyle = '#e6ddd9'
    ctx.font = `700 16px ${fontSans}`
    ctx.fillText(labels.topCats, padX, cy)
    cy += 26

    const catTotal = cats.reduce((s, c) => s + (Number(c.value) || 0), 0) || 1
    const maxCatVal = Number(cats[0]?.value) || 1
    const labelColW = 114
    const pctColW = 54
    const barTrackW = contentW - labelColW - pctColW - 16
    cats.forEach((c) => {
      const val = Number(c.value) || 0
      const pct = Math.round((val / catTotal) * 100)
      const barW = Math.max(8, (val / maxCatVal) * barTrackW)
      ctx.fillStyle = '#d1c7c2'
      ctx.font = `500 14px ${fontSans}`
      ctx.textAlign = 'left'
      ctx.fillText(fitCanvasText(ctx, labels.catLabel(c.name), labelColW - 6), padX, cy + 8)

      drawRoundedRect(ctx, padX + labelColW, cy - 2, barTrackW, 18, 9)
      ctx.fillStyle = 'rgba(255,255,255,0.07)'
      ctx.fill()

      drawRoundedRect(ctx, padX + labelColW, cy - 2, barW, 18, 9)
      ctx.fillStyle = '#e05a47'
      ctx.fill()

      ctx.textAlign = 'right'
      ctx.fillStyle = '#f5f0ee'
      ctx.font = `600 14px ${fontSans}`
      ctx.fillText(`${pct}%`, W - padX, cy + 8)
      cy += 34
    })
  }

  // Top Vendors + Node highlights side by side
  const colW = (contentW - 20) / 2
  drawRoundedRect(ctx, padX, midCardY, colW, midCardH, 16)
  ctx.fillStyle = 'rgba(255,255,255,0.03)'
  ctx.fill()
  ctx.strokeStyle = 'rgba(255,255,255,0.08)'
  ctx.stroke()

  ctx.textAlign = 'left'
  ctx.fillStyle = '#e6ddd9'
  ctx.font = `700 15.5px ${fontSans}`
  ctx.fillText(labels.topVendors, padX + 20, midCardY + 28)

  if (vendors.length === 0) {
    ctx.fillStyle = '#9e9590'
    ctx.font = `500 14px ${fontSans}`
    ctx.fillText(labels.noData, padX + 20, midCardY + 68)
  } else {
    const vendorSum = vendors.reduce((s, x) => s + (Number(x.value) || 0), 0)
    const vendorDenom = totalPaid > 0 ? totalPaid : vendorSum
    vendors.forEach((v, idx) => {
      const valText = formatVendorValue(v, rep, vendorDenom, sanitized, lang)
      ctx.font = `600 13.5px ${fontSans}`
      const valW = ctx.measureText(valText).width
      ctx.textAlign = 'right'
      ctx.fillStyle = '#ff9a8b'
      ctx.fillText(valText, padX + colW - 20, midCardY + 64 + idx * 28)

      const maxNameW = Math.max(60, colW - 40 - valW - 12)
      ctx.font = `500 13.5px ${fontSans}`
      ctx.textAlign = 'left'
      ctx.fillStyle = '#c8beb9'
      ctx.fillText(
        fitCanvasText(ctx, `${idx + 1}. ${formatVendorLabel(v, idx, sanitized)}`, maxNameW),
        padX + 20,
        midCardY + 64 + idx * 28
      )
    })
  }

  const rightX = padX + colW + 20
  drawRoundedRect(ctx, rightX, midCardY, colW, midCardH, 16)
  ctx.fillStyle = 'rgba(255,255,255,0.03)'
  ctx.fill()
  ctx.strokeStyle = 'rgba(255,255,255,0.08)'
  ctx.stroke()

  ctx.textAlign = 'left'
  ctx.fillStyle = '#6ee7b7'
  ctx.font = `700 13.5px ${fontSans}`
  ctx.fillText(labels.bestNode, rightX + 20, midCardY + 30)
  ctx.fillStyle = '#f5f0ee'
  ctx.font = `600 15.5px ${fontSans}`
  ctx.fillText(
    fitCanvasText(ctx, formatNodeName(rep.best_value_node, 'Node A', sanitized), colW - 40),
    rightX + 20,
    midCardY + 56
  )
  ctx.fillStyle = '#a89f9b'
  ctx.font = `500 13px ${fontSans}`
  ctx.fillText(
    rep.best_value_node ? `${(Number(rep.best_value_node.util_pct) || 0).toFixed(1)}%` : '',
    rightX + 20,
    midCardY + 78
  )

  ctx.fillStyle = '#fbbf24'
  ctx.font = `700 13.5px ${fontSans}`
  ctx.fillText(labels.idlestNode, rightX + 20, midCardY + 114)
  ctx.fillStyle = '#f5f0ee'
  ctx.font = `600 15.5px ${fontSans}`
  ctx.fillText(
    fitCanvasText(ctx, formatNodeName(rep.idlest_node, 'Node B', sanitized), colW - 40),
    rightX + 20,
    midCardY + 140
  )
  ctx.fillStyle = '#a89f9b'
  ctx.font = `500 13px ${fontSans}`
  ctx.fillText(
    rep.idlest_node ? `${(Number(rep.idlest_node.util_pct) || 0).toFixed(1)}%` : '',
    rightX + 20,
    midCardY + 162
  )

  // Highlights / AI Roasts (only when non-empty)
  if (wrappedNotes.length > 0) {
    drawRoundedRect(ctx, padX, notesY, contentW, notesBoxH, 16)
    ctx.fillStyle = 'rgba(224, 90, 71, 0.08)'
    ctx.fill()
    ctx.strokeStyle = 'rgba(224, 90, 71, 0.22)'
    ctx.stroke()

    ctx.textAlign = 'left'
    ctx.fillStyle = '#efe7e3'
    ctx.font = `500 14px ${fontSans}`
    let ny = notesY + 24
    wrappedNotes.forEach((lines, nIdx) => {
      lines.forEach((line) => {
        ctx.fillText(line, padX + 20, ny)
        ny += noteLineH
      })
      if (nIdx < wrappedNotes.length - 1) ny += noteBlockGap
    })
  }

  // Footer
  ctx.textAlign = 'center'
  ctx.fillStyle = '#7e7570'
  ctx.font = `500 13px ${fontSans}`
  ctx.fillText(labels.footer, W / 2, footerY)

  const link = document.createElement('a')
  link.download = `redteabill-wrapped-${rep.period}.png`
  link.href = canvas.toDataURL('image/png')
  link.click()
}

export const WrappedModal: React.FC<WrappedModalProps> = ({
  lang,
  open,
  aiEnabled = false,
  initialYear,
  initialMonth,
  onClose,
  onToast,
}) => {
  const { t } = createTranslator(lang)
  const now = new Date()
  const baseYear = initialYear || now.getFullYear()
  const baseMonth = initialMonth || now.getMonth() + 1

  const [mode, setMode] = useState<'year' | 'month'>('year')
  const [period, setPeriod] = useState<string>(String(baseYear))
  const [sanitized, setSanitized] = useState(true)
  const [loading, setLoading] = useState(false)
  const [report, setReport] = useState<WrappedReport | null>(null)
  const [commentary, setCommentary] = useState<WrappedCommentary | null>(null)
  const [aiBusy, setAiBusy] = useState(false)
  const [aiStream, setAiStream] = useState<{
    stage: string
    stageLabel: string
    thought: string
    chars: number
    startedAt: number
  } | null>(null)
  const [streamCommentary, setStreamCommentary] = useState<Partial<WrappedCommentary> | null>(null)
  const reportReqIdRef = useRef(0)
  const aiReqIdRef = useRef(0)
  const aiAbortRef = useRef<AbortController | null>(null)
  const mountedRef = useRef(true)
  const wasOpenRef = useRef(false)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      aiAbortRef.current?.abort()
    }
  }, [])

  useEffect(() => {
    if (open && !wasOpenRef.current) {
      const nextPeriod =
        mode === 'year'
          ? String(baseYear)
          : `${baseYear}-${String(baseMonth).padStart(2, '0')}`
      setPeriod(nextPeriod)
    }
    wasOpenRef.current = open
  }, [open, mode, baseYear, baseMonth])

  const yearOptions = useMemo(() => {
    const y = Math.max(new Date().getFullYear(), baseYear)
    return [y, y - 1, y - 2].map((v) => ({ value: String(v), label: String(v) }))
  }, [baseYear])

  const monthOptions = useMemo(() => {
    const out: { value: string; label: string }[] = []
    const d = new Date(baseYear, baseMonth - 1, 1)
    for (let i = 0; i < 12; i++) {
      const m = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`
      out.push({ value: m, label: m })
      d.setMonth(d.getMonth() - 1)
    }
    return out
  }, [baseYear, baseMonth])

  const handleModeChange = (nextMode: 'year' | 'month') => {
    setMode(nextMode)
    setPeriod(
      nextMode === 'year'
        ? String(baseYear)
        : `${baseYear}-${String(baseMonth).padStart(2, '0')}`
    )
  }

  useEffect(() => {
    if (!open) {
      reportReqIdRef.current++
      aiReqIdRef.current++
      aiAbortRef.current?.abort()
      aiAbortRef.current = null
      setAiStream(null)
      setStreamCommentary(null)
      setAiBusy(false)
      return
    }
    const reqId = ++reportReqIdRef.current
    aiReqIdRef.current++
    aiAbortRef.current?.abort()
    aiAbortRef.current = null
    setAiStream(null)
    setStreamCommentary(null)
    setAiBusy(false)
    setLoading(true)
    setCommentary(null)
    api<WrappedReport>(`/api/v1/reports/wrapped?period=${encodeURIComponent(period)}&lang=${lang}`)
      .then((res) => {
        if (mountedRef.current && reqId === reportReqIdRef.current) {
          setReport(res)
        }
      })
      .catch((e: any) => {
        if (mountedRef.current && reqId === reportReqIdRef.current) {
          onToast?.(e.message || t('wrapped.loadError'), 'error')
        }
      })
      .finally(() => {
        if (mountedRef.current && reqId === reportReqIdRef.current) {
          setLoading(false)
        }
      })
  }, [open, period, lang])

  const generateAI = async () => {
    if (!report || aiBusy) return
    const reqId = ++aiReqIdRef.current
    const controller = new AbortController()
    aiAbortRef.current = controller
    const startedAt = Date.now()
    let thoughtAcc = ''
    setAiBusy(true)
    setStreamCommentary(null)
    setAiStream({
      stage: 'thinking',
      stageLabel: t('common.aiStream.stage.thinking'),
      thought: '',
      chars: 0,
      startedAt,
    })
    try {
      const res = await apiStream<WrappedCommentary>(
        '/api/v1/reports/wrapped/commentary',
        {
          method: 'POST',
          body: JSON.stringify({ period: report.period, lang }),
          signal: controller.signal,
        },
        {
          onStage: (stage, label) => {
            if (mountedRef.current && reqId === aiReqIdRef.current) {
              setAiStream((prev) => (prev ? { ...prev, stage, stageLabel: label } : prev))
            }
          },
          onThought: (delta) => {
            thoughtAcc += delta
            if (mountedRef.current && reqId === aiReqIdRef.current) {
              setAiStream((prev) => (prev ? { ...prev, thought: thoughtAcc } : prev))
            }
          },
          onPartial: (field, value, append) => {
            if (!mountedRef.current || reqId !== aiReqIdRef.current) return
            if (field === 'persona_title' && typeof value === 'string') {
              const s = value.trim()
              if (s) setStreamCommentary((prev) => ({ ...(prev || {}), persona_title: s }))
            } else if (field === 'persona_tagline' && typeof value === 'string') {
              const s = value.trim()
              if (s) setStreamCommentary((prev) => ({ ...(prev || {}), persona_tagline: s }))
            } else if (field === 'roasts' && append && typeof value === 'string') {
              const s = value.trim()
              if (!s) return
              setStreamCommentary((prev) => {
                const cur = prev?.roasts || []
                if (cur.length >= 3) return prev
                return { ...(prev || {}), roasts: [...cur, s] }
              })
            }
          },
          onProgress: (chars) => {
            if (mountedRef.current && reqId === aiReqIdRef.current) {
              setAiStream((prev) => (prev ? { ...prev, chars } : prev))
            }
          },
        }
      )
      if (mountedRef.current && reqId === aiReqIdRef.current) {
        setCommentary(res)
      }
    } catch (e: any) {
      if (isAbortError(e)) return
      if (mountedRef.current && reqId === aiReqIdRef.current) {
        onToast?.(e.message || t('wrapped.aiFailed'), 'error')
      }
    } finally {
      if (aiAbortRef.current === controller) aiAbortRef.current = null
      if (mountedRef.current && reqId === aiReqIdRef.current) {
        setAiStream(null)
        setStreamCommentary(null)
        setAiBusy(false)
      }
    }
  }

  const buildSanitizedHighlights = (rep: WrappedReport): string[] => {
    const out: string[] = []
    const totalRtb = Number.isFinite(Number(rep.total_rtb)) ? Number(rep.total_rtb) : 0
    const totalCases = Number.isFinite(Number(rep.total_cases)) ? Number(rep.total_cases) : 0
    const totalPaid = Number.isFinite(Number(rep.total_paid)) ? Number(rep.total_paid) : 0
    const discountSaved = Number.isFinite(Number(rep.discount_saved)) ? Number(rep.discount_saved) : 0
    if (totalCases >= 1) {
      const rtbLabel =
        getRedTeaUnitScale() === 'auto' && Math.round(Math.abs(totalRtb) * 10) / 10 >= 24
          ? `${fmtRedTeaCompound(totalRtb, lang)} (${Math.round(Math.abs(totalRtb))} ${t('wrapped.bottlesUnit')})`
          : `${Math.round(Math.abs(totalRtb))} ${t('wrapped.bottlesUnit')} (≈ ${totalCases.toFixed(1)} ${t('wrapped.casesUnit')})`
      out.push(t('wrapped.highlightSpend', { rtb: rtbLabel }))
    }
    if (discountSaved > 0) {
      const gross = totalPaid + discountSaved
      const pct = gross > 0 ? Math.round((discountSaved / gross) * 100) : 0
      out.push(t('wrapped.highlightSavedPct', { pct }))
    }
    if (rep.peak_month) {
      const peakAmt = Number(rep.peak_month_amount) || 0
      if (totalPaid > 0 && peakAmt > 0) {
        const pct = Math.min(100, Math.round((peakAmt / totalPaid) * 100))
        out.push(t('wrapped.highlightPeakShare', { month: rep.peak_month, pct }))
      } else {
        out.push(t('wrapped.highlightPeak', { month: rep.peak_month }))
      }
    }
    return out
  }

  const resolveNotes = (
    rep: WrappedReport | null,
    roasts?: string[]
  ): string[] => {
    if (roasts && roasts.length > 0) {
      return sanitized ? roasts.map(scrubFiatFromText) : roasts
    }
    if (!rep) return []
    if (sanitized) return buildSanitizedHighlights(rep)
    return rep.highlights || []
  }

  const hasStreamCommentary = Boolean(
    aiBusy &&
      streamCommentary &&
      (streamCommentary.persona_title ||
        streamCommentary.persona_tagline ||
        (streamCommentary.roasts && streamCommentary.roasts.length > 0))
  )
  const rawPersonaTitle =
    (hasStreamCommentary && streamCommentary?.persona_title) ||
    commentary?.persona_title ||
    report?.persona_title ||
    ''
  const rawPersonaTagline =
    (hasStreamCommentary && streamCommentary?.persona_tagline) ||
    commentary?.persona_tagline ||
    report?.persona_tagline ||
    ''
  const personaTitle = sanitized ? scrubFiatFromText(rawPersonaTitle) : rawPersonaTitle
  const personaTagline = sanitized ? scrubFiatFromText(rawPersonaTagline) : rawPersonaTagline
  const displayNotes = resolveNotes(
    report,
    hasStreamCommentary && streamCommentary?.roasts?.length
      ? streamCommentary.roasts
      : commentary?.roasts
  )

  const catLabel = (cat: string) => {
    const key = `cat_${cat}`
    const translated = t(key)
    return translated === key ? cat : translated
  }

  const handleDownload = () => {
    if (!report || aiBusy) return
    const rawCommittedTitle = commentary?.persona_title || report.persona_title || ''
    const rawCommittedTagline = commentary?.persona_tagline || report.persona_tagline || ''
    const committedTitle = sanitized ? scrubFiatFromText(rawCommittedTitle) : rawCommittedTitle
    const committedTagline = sanitized ? scrubFiatFromText(rawCommittedTagline) : rawCommittedTagline
    const committedNotes = resolveNotes(report, commentary?.roasts)
    try {
      exportWrappedPNG(report, committedTitle, committedTagline, committedNotes, sanitized, lang, {
        brand: t('wrapped.brand'),
        subtitle: report.mode === 'month' ? t('wrapped.subtitleMonth') : t('wrapped.subtitleYear'),
        sanitizedBadge: t('wrapped.sanitizedBadge'),
        bottlesUnit: t('wrapped.bottlesUnit'),
        casesUnit: t('wrapped.casesUnit'),
        subs: t('wrapped.statSubs'),
        domains: t('wrapped.statDomains'),
        saved: t('wrapped.statSaved'),
        power: t('wrapped.statPower'),
        topCats: t('wrapped.topCats'),
        topVendors: t('wrapped.topVendors'),
        bestNode: t('wrapped.bestNode'),
        idlestNode: t('wrapped.idlestNode'),
        footer: t('wrapped.footer'),
        noData: t('noData'),
        catLabel,
      })
      onToast?.(t('wrapped.exported'), 'success')
    } catch (e: any) {
      onToast?.(e.message || t('wrapped.exportFailed'), 'error')
    }
  }

  const topCategories = (report?.top_categories || []).slice(0, 4)
  const catTotal = topCategories.reduce((s, c) => s + (Number(c.value) || 0), 0) || 1
  const maxCatVal = Number(topCategories[0]?.value) || 1

  const topVendors = (report?.top_vendors || []).slice(0, 4)
  const vendorSum = topVendors.reduce((s, v) => s + (Number(v.value) || 0), 0)
  const vendorDenom = (Number(report?.total_paid) || 0) > 0 ? Number(report?.total_paid) : vendorSum

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t('wrapped.title')}
      maxWidth="max-w-xl"
      footer={
        <div
          className={`w-full sm:w-auto ${
            aiEnabled ? 'grid grid-cols-2 gap-2 sm:flex sm:items-center sm:justify-end' : 'flex justify-end'
          }`}
        >
          {aiEnabled && (
            <button
              type="button"
              disabled={!report || loading || aiBusy}
              onClick={() => void generateAI()}
              className="btn-secondary !h-8 !min-h-0 !py-0 !px-3 text-xs justify-center whitespace-nowrap"
            >
              {aiBusy ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <Sparkles className="w-3.5 h-3.5 text-violet-500" />
              )}
              <span>{aiBusy ? t('wrapped.aiGenerating') : t('wrapped.aiBtn')}</span>
            </button>
          )}
          <button
            type="button"
            disabled={!report || loading || aiBusy}
            onClick={handleDownload}
            className="btn-primary !h-8 !min-h-0 !py-0 !px-3.5 text-xs justify-center whitespace-nowrap"
          >
            <Download className="w-3.5 h-3.5" />
            <span>{t('wrapped.exportBtn')}</span>
          </button>
        </div>
      }
    >
      <div className="space-y-3 text-xs">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <SegmentedControl
              size="md"
              value={mode}
              onChange={handleModeChange}
              items={[
                { value: 'year' as const, label: t('wrapped.modeYear') },
                { value: 'month' as const, label: t('wrapped.modeMonth') },
              ]}
            />
            <FluentSelect
              size="sm"
              value={period}
              onChange={setPeriod}
              options={mode === 'year' ? yearOptions : monthOptions}
              className="w-[108px] font-mono tabular-nums"
              ariaLabel={t('wrapped.title')}
            />
          </div>
          <FluentToggle
            id="wrapped-sanitized"
            checked={sanitized}
            onChange={setSanitized}
            label={t('wrapped.sanitizeToggle')}
          />
        </div>

        {aiBusy && aiStream && (
          <AIStreamStatus
            lang={lang}
            active
            compact
            stage={aiStream.stage}
            stageLabel={aiStream.stageLabel}
            thought={aiStream.thought}
            hasOutput={hasStreamCommentary}
            chars={aiStream.chars}
            startedAt={aiStream.startedAt}
            onCancel={() => aiAbortRef.current?.abort()}
          />
        )}

        {loading || !report ? (
          <div className="py-12 flex items-center justify-center gap-2 text-[var(--text-muted)]">
            <Loader2 className="w-4 h-4 animate-spin" />
            <span>{t('loading')}</span>
          </div>
        ) : (
          <div className="rounded-xl border border-[#e05a47]/25 bg-gradient-to-br from-[#181312] via-[#241816] to-[#141111] p-4 sm:p-5 text-[#f5f0ee] space-y-3.5 shadow-lg">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-2 min-w-0">
                <div className="w-7 h-7 rounded-lg bg-[#e05a47] flex items-center justify-center font-bold text-white text-xs shrink-0">
                  <Coffee className="w-4 h-4" />
                </div>
                <div className="min-w-0">
                  <div className="font-bold text-sm leading-tight truncate">{t('wrapped.brand')}</div>
                  <div className="text-[10.5px] text-[#a89f9b] truncate">
                    {report.mode === 'month' ? t('wrapped.subtitleMonth') : t('wrapped.subtitleYear')}
                  </div>
                </div>
              </div>
              <div className="flex items-center gap-1.5 shrink-0">
                {sanitized && (
                  <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-medium bg-emerald-500/15 border border-emerald-500/35 text-emerald-300 whitespace-nowrap">
                    <ShieldCheck className="w-3 h-3 shrink-0" />
                    <span>{t('wrapped.sanitizedBadge')}</span>
                  </span>
                )}
                <span className="px-2 py-0.5 rounded-full text-[11px] font-mono font-semibold bg-[#e05a47]/20 border border-[#e05a47]/40 text-[#ff9a8b] tabular-nums whitespace-nowrap">
                  {report.period}
                </span>
              </div>
            </div>

            <div className="space-y-0.5">
              <div className="text-xl sm:text-2xl font-extrabold tracking-tight text-white break-words">
                {personaTitle}
              </div>
              <div className="text-xs text-[#d1c7c2] leading-snug break-words">{personaTagline}</div>
            </div>

            <div className="rounded-lg border border-[#e05a47]/30 bg-white/[0.04] p-3 flex flex-wrap items-baseline justify-between gap-2">
              {(() => {
                const hero = buildWrappedHero(
                  report,
                  sanitized,
                  lang,
                  t('wrapped.bottlesUnit'),
                  t('wrapped.casesUnit')
                )
                return (
                  <>
                    <div className="flex items-baseline gap-1.5 tabular-nums">
                      <span className="text-3xl font-extrabold text-[#ff9a8b]">{hero.valueText}</span>
                      <span className="text-sm font-semibold text-[#e6ddd9]">{hero.unitText}</span>
                    </div>
                    <div className="text-[11.5px] text-[#a89f9b] tabular-nums">{hero.subText}</div>
                  </>
                )
              })()}
            </div>

            <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 text-[11px]">
              <div className="rounded-lg bg-white/[0.04] border border-white/10 p-2">
                <div className="text-[#9e9590] truncate">{t('wrapped.statSubs')}</div>
                <div className="font-bold text-sm tabular-nums mt-0.5">{report.active_subs_count}</div>
              </div>
              <div className="rounded-lg bg-white/[0.04] border border-white/10 p-2">
                <div className="text-[#9e9590] truncate">{t('wrapped.statDomains')}</div>
                <div className="font-bold text-sm tabular-nums mt-0.5">{report.domains_count}</div>
              </div>
              <div className="rounded-lg bg-white/[0.04] border border-white/10 p-2">
                <div className="text-[#9e9590] truncate">{t('wrapped.statSaved')}</div>
                <div className="font-bold text-sm tabular-nums mt-0.5 text-emerald-300 truncate">
                  {formatSavedStat(report, sanitized, lang)}
                </div>
              </div>
              <div className="rounded-lg bg-white/[0.04] border border-white/10 p-2">
                <div className="text-[#9e9590] inline-flex items-center gap-1 max-w-full">
                  <Zap className="w-3 h-3 text-amber-400 shrink-0" />
                  <span className="truncate">{t('wrapped.statPower')}</span>
                </div>
                <div className="font-bold text-sm tabular-nums mt-0.5 truncate">
                  {formatPowerStat(report, lang)}
                </div>
              </div>
            </div>

            {topCategories.length > 0 && (
              <div className="space-y-1.5">
                <div className="text-[11px] font-semibold text-[#d1c7c2]">{t('wrapped.topCats')}</div>
                <div className="space-y-1.5">
                  {topCategories.map((c) => (
                    <div key={c.name} className="grid grid-cols-[76px_1fr_36px] items-center gap-2 text-[11px]">
                      <span className="truncate text-[#d1c7c2]">{catLabel(c.name)}</span>
                      <div className="h-2 rounded-full bg-white/10 overflow-hidden">
                        <div
                          className="h-full rounded-full bg-[#e05a47]"
                          style={{ width: `${Math.max(4, ((Number(c.value) || 0) / maxCatVal) * 100)}%` }}
                        />
                      </div>
                      <span className="text-right tabular-nums text-[#f5f0ee]">
                        {Math.round(((Number(c.value) || 0) / catTotal) * 100)}%
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            )}

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2 text-[11px]">
              <div className="rounded-lg bg-white/[0.03] border border-white/10 p-2.5 space-y-1">
                <div className="font-semibold text-[#e6ddd9]">{t('wrapped.topVendors')}</div>
                {topVendors.length === 0 ? (
                  <div className="text-[#9e9590]">{t('noData')}</div>
                ) : (
                  topVendors.map((v, idx) => (
                    <div key={idx} className="flex items-center justify-between gap-2">
                      <span className="truncate text-[#c8beb9]">
                        {idx + 1}. {formatVendorLabel(v, idx, sanitized)}
                      </span>
                      <span className="tabular-nums text-[#ff9a8b] shrink-0">
                        {formatVendorValue(v, report, vendorDenom, sanitized, lang)}
                      </span>
                    </div>
                  ))
                )}
              </div>
              <div className="rounded-lg bg-white/[0.03] border border-white/10 p-2.5 space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-emerald-300 inline-flex items-center gap-1 font-semibold">
                    <Award className="w-3 h-3 shrink-0" />
                    <span>{t('wrapped.bestNode')}</span>
                  </span>
                  <span className="tabular-nums text-[#d1c7c2]">
                    {report.best_value_node ? `${(Number(report.best_value_node.util_pct) || 0).toFixed(1)}%` : '—'}
                  </span>
                </div>
                <div className="truncate text-[#f5f0ee] -mt-1">
                  {formatNodeName(report.best_value_node, 'Node A', sanitized)}
                </div>
                <div className="flex items-center justify-between gap-2 pt-1 border-t border-white/10">
                  <span className="text-amber-300 inline-flex items-center gap-1 font-semibold">
                    <Moon className="w-3 h-3 shrink-0" />
                    <span>{t('wrapped.idlestNode')}</span>
                  </span>
                  <span className="tabular-nums text-[#d1c7c2]">
                    {report.idlest_node ? `${(Number(report.idlest_node.util_pct) || 0).toFixed(1)}%` : '—'}
                  </span>
                </div>
                <div className="truncate text-[#f5f0ee] -mt-1">
                  {formatNodeName(report.idlest_node, 'Node B', sanitized)}
                </div>
              </div>
            </div>

            {displayNotes.length > 0 && (() => {
              const shownNotes = displayNotes.slice(0, 3)
              const showModel = Boolean(!hasStreamCommentary && commentary?.model)
              return (
                <div className="rounded-lg border border-[#e05a47]/25 bg-[#e05a47]/10 p-2.5 space-y-1 text-[11px] text-[#efe7e3]">
                  {shownNotes.map((n, idx) =>
                    showModel && idx === shownNotes.length - 1 ? (
                      <div key={idx} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                        <span className="break-words leading-snug min-w-0">• {n}</span>
                        <FluentBadge
                          color="neutral"
                          appearance="outline"
                          className="!text-[9.5px] !border-white/15 !text-[#c8beb9] font-mono shrink-0 ml-auto"
                        >
                          {commentary!.model}
                        </FluentBadge>
                      </div>
                    ) : (
                      <div key={idx} className="break-words leading-snug">• {n}</div>
                    )
                  )}
                </div>
              )
            })()}
          </div>
        )}
      </div>
    </Modal>
  )
}
