import React, { useEffect, useRef, useState } from 'react'
import { Upload, FileUp, X } from 'lucide-react'
import { api } from '../../lib/api'
import { Lang, translate } from '../../i18n/dict'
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
  const t = (k: string) => translate(lang, k)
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
      setErr(lang === 'zh' ? '读取文件失败，请重试' : 'Failed to read file')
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
      onToast?.(
        lang === 'zh'
          ? `批量导入完成：成功入账 ${count} 条资产`
          : `Imported ${count} item${count === 1 ? '' : 's'}`,
        'success',
      )
      setData('')
      setFileName('')
      onClose()
      await onImported()
    } catch (e: any) {
      setErr(e.message || (lang === 'zh' ? '导入失败，请检查格式' : 'Import failed'))
      onToast?.(e.message || (lang === 'zh' ? '导入失败' : 'Import failed'), 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open={open}
      onClose={() => !busy && onClose()}
      title={t('importBtn')}
      subtitle={
        lang === 'zh'
          ? '支持上传 .json / .csv 文件，或直接粘贴内容批量导入'
          : 'Upload a .json / .csv file or paste raw data to import'
      }
      footer={
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            onClick={onClose}
            disabled={busy}
            className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            {t('cancel')}
          </button>
          <button
            type="button"
            onClick={runImport}
            disabled={busy || !data.trim()}
            className="btn-primary !h-9 !min-h-0 !py-0 px-4 text-xs"
          >
            <Upload className="w-3.5 h-3.5" />
            <span>{busy ? t('loading') : t('importBtn')}</span>
          </button>
        </div>
      }
    >
      <div className="space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <SegmentedControl
            value={format}
            onChange={setFormat}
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
            className="btn-secondary h-9 text-xs"
          >
            <FileUp className="w-3.5 h-3.5" />
            <span>{lang === 'zh' ? '选择本地文件 (.json / .csv)' : 'Choose file (.json / .csv)'}</span>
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
              aria-label="Clear file"
            >
              <X className="w-3.5 h-3.5" />
            </button>
          </div>
        )}

        <textarea
          className="input font-mono text-xs"
          rows={8}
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
            title={lang === 'zh' ? '导入失败' : 'Import error'}
            message={err}
          />
        )}
      </div>
    </Modal>
  )
}
