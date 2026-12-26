import { translate, type Lang } from '../../i18n'

export interface AttachedImage {
  id: string
  name: string
  mime_type: string
  data: string // raw base64 (without data:*;base64, prefix)
  previewUrl: string // full data URL for thumbnail preview
  sizeBytes: number
}

export const MAX_LLM_IMAGES = 4
export const ACCEPTED_IMAGE_TYPES = [
  'image/png',
  'image/jpeg',
  'image/webp',
  'image/gif',
] as const

const MAX_EDGE_PX = 2048
const MAX_RAW_BYTES = 1_500_000

function isAllowedImageType(mime: string): boolean {
  return (ACCEPTED_IMAGE_TYPES as readonly string[]).includes(mime.toLowerCase())
}

function readAsDataURL(blob: Blob, lang: Lang): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => {
      if (typeof reader.result === 'string') resolve(reader.result)
      else reject(new Error(translate(lang, 'image.readDataFailed')))
    }
    reader.onerror = () => reject(new Error(translate(lang, 'image.readFileFailed')))
    reader.readAsDataURL(blob)
  })
}

function base64SizeBytes(b64: string): number {
  const padding = b64.endsWith('==') ? 2 : b64.endsWith('=') ? 1 : 0
  return Math.max(0, Math.floor((b64.length * 3) / 4) - padding)
}

function splitDataURL(dataUrl: string, lang: Lang): { mime: string; base64: string } {
  const idx = dataUrl.indexOf(',')
  if (idx === -1) {
    throw new Error(translate(lang, 'image.invalidDataUrl'))
  }
  const header = dataUrl.slice(0, idx)
  const base64 = dataUrl.slice(idx + 1).trim()
  const match = /^data:([^;]+);base64$/i.exec(header)
  return { mime: match ? match[1].toLowerCase() : '', base64 }
}

function loadHTMLImage(blob: Blob, lang: Lang): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const url = URL.createObjectURL(blob)
    const img = new Image()
    img.onload = () => {
      URL.revokeObjectURL(url)
      resolve(img)
    }
    img.onerror = () => {
      URL.revokeObjectURL(url)
      reject(new Error(translate(lang, 'image.decodeFailed')))
    }
    img.src = url
  })
}

function canvasToJpegDataURL(canvas: HTMLCanvasElement, quality = 0.86): string {
  return canvas.toDataURL('image/jpeg', quality)
}

export async function prepareImageAttachment(
  file: File | Blob,
  nameHint?: string,
  lang: Lang = 'zh',
): Promise<AttachedImage> {
  const declaredMime = String(file.type || '').toLowerCase()
  if (!isAllowedImageType(declaredMime)) {
    throw new Error(
      translate(lang, 'image.unsupportedType', {
        mime: declaredMime || translate(lang, 'image.unknownType'),
      }),
    )
  }

  let width = 0
  let height = 0
  let source: CanvasImageSource | null = null
  let bitmap: ImageBitmap | null = null

  if (typeof createImageBitmap === 'function') {
    try {
      bitmap = await createImageBitmap(file)
      width = bitmap.width
      height = bitmap.height
      source = bitmap
    } catch {
      bitmap = null
    }
  }

  if (!source) {
    const img = await loadHTMLImage(file, lang)
    width = img.naturalWidth || img.width
    height = img.naturalHeight || img.height
    source = img
  }

  try {
    const longestEdge = Math.max(width, height)
    const needsCompress = longestEdge > MAX_EDGE_PX || file.size > MAX_RAW_BYTES

    let previewUrl: string
    let mimeType = declaredMime

    if (needsCompress && source && width > 0 && height > 0) {
      const scale = longestEdge > MAX_EDGE_PX ? MAX_EDGE_PX / longestEdge : 1
      const targetW = Math.max(1, Math.round(width * scale))
      const targetH = Math.max(1, Math.round(height * scale))
      const canvas = document.createElement('canvas')
      canvas.width = targetW
      canvas.height = targetH
      const ctx = canvas.getContext('2d')
      if (!ctx) {
        throw new Error(translate(lang, 'image.canvasUnavailable'))
      }
      // Fill white background so transparent PNGs/WebPs render cleanly when exported as JPEG
      ctx.fillStyle = '#FFFFFF'
      ctx.fillRect(0, 0, targetW, targetH)
      ctx.drawImage(source, 0, 0, targetW, targetH)
      previewUrl = canvasToJpegDataURL(canvas, 0.86)
      mimeType = 'image/jpeg'
    } else {
      previewUrl = await readAsDataURL(file, lang)
    }

    const { mime, base64 } = splitDataURL(previewUrl, lang)
    if (!base64) {
      throw new Error(translate(lang, 'image.emptyPayload'))
    }

    const finalMime = isAllowedImageType(mime) ? mime : mimeType
    const friendlyName =
      nameHint?.trim() ||
      (file instanceof File && file.name ? file.name : `screenshot-${Date.now()}.${finalMime.split('/')[1] || 'png'}`)

    return {
      id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
      name: friendlyName,
      mime_type: finalMime,
      data: base64,
      previewUrl,
      sizeBytes: base64SizeBytes(base64),
    }
  } finally {
    bitmap?.close?.()
  }
}
