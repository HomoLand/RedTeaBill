import React, { useEffect, useRef, useState } from 'react'
import { Upload, FileUp, X } from 'lucide-react'
import { api } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import { Modal } from '../../components/Modal'
import { FluentBadge, FluentInfoBar, type ToastFn } from '../../components/FluentUI'
import { SegmentedControl } from '../../components/PagePrimitives'

interface ImportModalProps {
  lang: Lang
  open: boolean
  onClose: () => void
  onImported: () => void | Promise<void>
  onToast?: ToastFn
}

export const ImportModal: React.FC<ImportModalProps> = ({
  lang,
  open,
  onClose,
  onImported,
  onToast,
}) => {
  const { t } = createTranslator(lang)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const [format, setFormat] = useState<'json' | 'csv'>('json')
  const [data, setData] = useState('')
  const [fileName, setFileName] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  useEffect(() => {
    setErr('')
    setFileName('')
  }, [open])

  const handleFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0]
    if (!file) return
    setErr('')
    try {
      const text = await file.text()
      setFileName(file.name)
      setData(text)
      if (file.name.toLowerCase().endsWith('.csv')) setFormat('csv')
      else if (file.name.toLowerCase().endsWith('.json')) setFormat('json')
    } catch {
      setErr(t('subs.import.readFailed'))
    } finally {
      e.target.value = ''
    }
  }

  const runImport = async () => {
    setBusy(true)
    setErr('')
    try {
      const res = await api<{ imported: number }>('/api/v1/subscriptions/import', {
        method: 'POST',
        body: JSON.stringify({ format, data }),
      })
      const count = res?.imported ?? 0
      onToast?.(t('subs.import.success', { count }), 'success')
      setData('')
      setFileName('')
      onClose()
      await onImported()
    } catch (e: any) {
      setErr(e.message || t('subs.import.failed'))
      onToast?.(e.message || t('subs.import.failedShort'), 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open={open}
      onClose={() => !busy && onClose()}
      title={t('importBtn')}
      footer={
        <div className="grid grid-cols-2 gap-2 w-full sm:flex sm:w-auto sm:items-center sm:justify-end">
          <button
            type="button"
            onClick={onClose}
            disabled={busy}
            className="btn-secondary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
          >
            {t('cancel')}
          </button>
          <button
            type="button"
            onClick={runImport}
            disabled={busy || !data.trim()}
            className="btn-primary !h-9 !min-h-0 !py-0 px-3 sm:px-4 text-xs whitespace-nowrap rounded-md justify-center"
          >
            <Upload className="w-3.5 h-3.5 shrink-0" />
            <span>{busy ? t('loading') : t('importBtn')}</span>
          </button>
        </div>
      }
    >
      <div className="space-y-3">
        <div className="flex items-center justify-between gap-2">
          <SegmentedControl
            value={format}
            onChange={setFormat}
            className="!h-8"
            items={[
              { value: 'json', label: 'JSON' },
              { value: 'csv', label: 'CSV' },
            ]}
          />

          <input
            ref={fileInputRef}
            type="file"
            accept=".json,.csv,application/json,text/csv"
            className="hidden"
            onChange={handleFile}
          />
          <button
            type="button"
            onClick={() => fileInputRef.current?.click()}
            className="btn-secondary !h-8 !min-h-0 !py-0 px-3 text-xs whitespace-nowrap shrink-0"
          >
            <FileUp className="w-3.5 h-3.5" />
            <span>{t('subs.import.chooseFile')}</span>
          </button>
        </div>

        {fileName && (
          <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/60 px-3 py-2 text-xs">
            <div className="flex items-center gap-2 min-w-0">
              <FluentBadge color="info" appearance="tint" className="uppercase">
                {format}
              </FluentBadge>
              <span className="truncate font-medium">{fileName}</span>
            </div>
            <button
              type="button"
              onClick={() => {
                setFileName('')
                setData('')
              }}
              className="text-[var(--text-muted)] hover:text-[var(--text)] cursor-pointer"
              aria-label={t('subs.import.clearFile')}
            >
              <X className="w-3.5 h-3.5" />
            </button>
          </div>
        )}

        <textarea
          className="input font-mono text-xs"
          rows={7}
          placeholder={
            format === 'json'
              ? '[{"name":"...","category":"vps","currency":"USD","amount":10,"billing_cycle":"monthly"}]'
              : 'name,category,vendor,currency,amount,billing_cycle,next_renewal_date\n...'
          }
          value={data}
          onChange={(e) => {
            setData(e.target.value)
            if (!e.target.value) setFileName('')
          }}
        />

        {err && (
          <FluentInfoBar
            intent="error"
            title={t('subs.import.errorTitle')}
            message={err}
          />
        )}
      </div>
    </Modal>
  )
}
