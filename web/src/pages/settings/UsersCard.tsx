import React, { useState } from 'react'
import { Users, Plus, Pencil, Trash2, Power, ShieldCheck } from 'lucide-react'
import {
  FluentBadge,
  FluentInfoBar,
  FluentSelect,
  FluentToggle,
  ConfirmDialog,
} from '../../components/FluentUI'
import { Modal } from '../../components/Modal'
import { SectionCard, FormField } from '../../components/PagePrimitives'
import { api } from '../../lib/api'
import { Lang, createTranslator } from '../../i18n'
import type { NotifyFn, UserItem } from './types'

interface UsersCardProps {
  lang: Lang
  currentUserId: string
  users: UserItem[]
  setUsers: React.Dispatch<React.SetStateAction<UserItem[]>>
  notify: NotifyFn
}

interface UserFormState {
  username: string
  email: string
  role: 'admin' | 'user'
  auth_provider: 'local' | 'oidc' | 'sso_header'
  password: string
  enabled: boolean
}

const emptyForm: UserFormState = {
  username: '',
  email: '',
  role: 'user',
  auth_provider: 'local',
  password: '',
  enabled: true,
}

export const UsersCard: React.FC<UsersCardProps> = ({
  lang,
  currentUserId,
  users,
  setUsers,
  notify,
}) => {
  const { t } = createTranslator(lang)
  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<UserItem | null>(null)
  const [form, setForm] = useState<UserFormState>(emptyForm)
  const [formErr, setFormErr] = useState('')
  const [saving, setSaving] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<UserItem | null>(null)
  const [deleting, setDeleting] = useState(false)

  const activeAdminCount = users.filter((u) => u.role === 'admin' && u.enabled).length

  const refreshUsers = async () => {
    const res = await api<{ items: UserItem[] }>('/api/v1/users')
    setUsers(res.items || [])
  }

  const openCreate = () => {
    setEditing(null)
    setForm(emptyForm)
    setFormErr('')
    setModalOpen(true)
  }

  const openEdit = (u: UserItem) => {
    setEditing(u)
    setForm({
      username: u.username,
      email: u.email || '',
      role: u.role === 'admin' ? 'admin' : 'user',
      auth_provider:
        u.auth_provider === 'oidc' || u.auth_provider === 'sso_header'
          ? u.auth_provider
          : 'local',
      password: '',
      enabled: u.enabled,
    })
    setFormErr('')
    setModalOpen(true)
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setFormErr('')
    const isLocal = form.auth_provider === 'local'
    if (!editing) {
      const uname = form.username.trim()
      if (!uname || /\s/.test(uname)) {
        setFormErr(t('settings.users.errUsernameReq'))
        return
      }
      if (isLocal && (form.password.trim() === '' || form.password.length < 6)) {
        setFormErr(t('settings.users.errPasswordReq'))
        return
      }
    } else if (isLocal) {
      const requiresPassword = !editing.has_password
      if (requiresPassword && (form.password.trim() === '' || form.password.length < 6)) {
        setFormErr(t('settings.users.errPasswordReq'))
        return
      }
      if (form.password !== '' && (form.password.trim() === '' || form.password.length < 6)) {
        setFormErr(t('settings.users.errPasswordEditMin'))
        return
      }
    }
    setSaving(true)
    try {
      if (!editing) {
        await api('/api/v1/users', {
          method: 'POST',
          body: JSON.stringify({
            username: form.username.trim(),
            email: form.email.trim(),
            role: form.role,
            auth_provider: form.auth_provider,
            ...(isLocal ? { password: form.password } : {}),
            enabled: form.enabled,
          }),
        })
        notify(t('settings.users.createdToast', { username: form.username.trim() }), 'success')
      } else {
        const payload: Record<string, any> = {
          email: form.email.trim(),
          role: form.role,
          auth_provider: form.auth_provider,
          enabled: form.enabled,
        }
        if (isLocal && form.password.trim() !== '') {
          payload.password = form.password
        }
        await api(`/api/v1/users/${editing.id}`, {
          method: 'PUT',
          body: JSON.stringify(payload),
        })
        notify(t('settings.users.updatedToast', { username: editing.username }), 'success')
      }
      await refreshUsers()
      setModalOpen(false)
    } catch (err: any) {
      setFormErr(err.message || t('settings.users.saveFailed'))
    } finally {
      setSaving(false)
    }
  }

  const handleToggleEnabled = async (u: UserItem) => {
    try {
      await api(`/api/v1/users/${u.id}`, {
        method: 'PUT',
        body: JSON.stringify({ enabled: !u.enabled }),
      })
      await refreshUsers()
      notify(
        t('settings.users.toggledToast', {
          state: !u.enabled
            ? t('settings.users.statusEnabled')
            : t('settings.users.statusDisabled'),
          username: u.username,
        }),
        'success'
      )
    } catch (err: any) {
      notify(err.message || t('settings.users.saveFailed'), 'error')
    }
  }

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return
    setDeleting(true)
    try {
      await api(`/api/v1/users/${deleteTarget.id}`, { method: 'DELETE' })
      await refreshUsers()
      notify(t('settings.users.deletedToast', { username: deleteTarget.username }), 'success')
      setDeleteTarget(null)
    } catch (err: any) {
      notify(err.message || t('settings.users.deleteFailed'), 'error')
    } finally {
      setDeleting(false)
    }
  }

  const providerLabel = (p: string) => {
    if (p === 'oidc') return t('settings.users.providerOidc')
    if (p === 'sso_header') return t('settings.users.providerHeader')
    return t('settings.users.providerLocal')
  }

  const isEditingSelf = editing?.id === currentUserId
  const isEditingLastAdmin =
    Boolean(editing && editing.role === 'admin' && editing.enabled && activeAdminCount <= 1)

  return (
    <>
      <SectionCard
        icon={Users}
        title={t('settings.users.title')}
        subtitle={t('settings.users.subtitle')}
        action={
          <button
            type="button"
            onClick={openCreate}
            className="btn-primary !h-8 !min-h-0 !py-0 px-3 text-xs shrink-0"
          >
            <Plus className="w-3.5 h-3.5" />
            <span>{t('settings.users.addBtn')}</span>
          </button>
        }
        bodyClassName="text-xs"
      >
        {users.length === 0 ? (
          <div className="rounded-lg border border-dashed border-[var(--border)] px-4 py-6 text-center text-xs text-[var(--text-muted)]">
            {t('settings.users.empty')}
          </div>
        ) : (
          <>
            {/* Mobile card list */}
            <div className="sm:hidden rounded-lg border border-[var(--border)] divide-y divide-[var(--border)] overflow-hidden">
              {users.map((u) => {
                const isSelf = u.id === currentUserId
                const isLastAdmin = u.role === 'admin' && u.enabled && activeAdminCount <= 1
                const disableLocked = isSelf || isLastAdmin
                const lockedHint = isSelf
                  ? t('settings.users.lockedSelfTitle')
                  : isLastAdmin
                    ? t('settings.users.lockedLastAdminTitle')
                    : undefined
                return (
                  <div key={u.id} className="p-3.5 space-y-2.5 text-xs">
                    <div className="flex items-start justify-between gap-2">
                      <div className="flex items-center gap-2.5 min-w-0">
                        <div className="w-7 h-7 rounded-full bg-[var(--accent-soft)] border border-[var(--accent-subtle-border)] text-[var(--accent-text)] text-[11px] font-semibold flex items-center justify-center shrink-0 uppercase">
                          {(u.username || 'U').slice(0, 1)}
                        </div>
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="font-semibold text-[var(--text)] truncate max-w-full">
                              {u.username}
                            </span>
                            {isSelf && (
                              <FluentBadge appearance="tint" color="brand">
                                {t('settings.users.youBadge')}
                              </FluentBadge>
                            )}
                          </div>
                          <div className="text-[11px] text-[var(--text-muted)] truncate">
                            {u.email ||
                              (u.auth_provider === 'local' && u.has_password
                                ? t('settings.users.passwordSet')
                                : t('settings.users.ssoOnly'))}
                          </div>
                        </div>
                      </div>
                      <FluentBadge
                        appearance="tint"
                        color={u.role === 'admin' ? 'brand' : 'neutral'}
                        className="shrink-0"
                      >
                        {u.role === 'admin' && <ShieldCheck className="w-3 h-3" />}
                        <span>
                          {u.role === 'admin'
                            ? t('settings.users.roleAdmin')
                            : t('settings.users.roleUser')}
                        </span>
                      </FluentBadge>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2 pt-1.5 border-t border-[var(--border)]/60">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <FluentBadge appearance="outline" color="neutral">
                          {providerLabel(u.auth_provider)}
                        </FluentBadge>
                        <FluentBadge
                          appearance="tint"
                          color={u.enabled ? 'success' : 'danger'}
                        >
                          {u.enabled
                            ? t('settings.users.statusEnabled')
                            : t('settings.users.statusDisabled')}
                        </FluentBadge>
                      </div>
                      <div className="inline-flex items-center gap-1.5 shrink-0">
                        <button
                          type="button"
                          onClick={() => openEdit(u)}
                          className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center"
                          title={t('settings.users.editBtn')}
                          aria-label={t('settings.users.editBtn')}
                        >
                          <Pencil className="w-3.5 h-3.5" />
                        </button>
                        <button
                          type="button"
                          disabled={disableLocked}
                          onClick={() => handleToggleEnabled(u)}
                          className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center disabled:opacity-40"
                          title={
                            lockedHint ||
                            (u.enabled
                              ? t('settings.users.disableBtn')
                              : t('settings.users.enableBtn'))
                          }
                          aria-label={
                            lockedHint ||
                            (u.enabled
                              ? t('settings.users.disableBtn')
                              : t('settings.users.enableBtn'))
                          }
                        >
                          <Power
                            className={`w-3.5 h-3.5 ${
                              u.enabled
                                ? 'text-emerald-600 dark:text-emerald-400'
                                : 'text-[var(--text-muted)]'
                            }`}
                          />
                        </button>
                        <button
                          type="button"
                          disabled={disableLocked}
                          onClick={() => setDeleteTarget(u)}
                          className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center text-red-600 dark:text-red-400 hover:!bg-red-500/10 disabled:opacity-40"
                          title={lockedHint || t('settings.users.deleteBtn')}
                          aria-label={lockedHint || t('settings.users.deleteBtn')}
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>
                  </div>
                )
              })}
            </div>

            {/* Desktop table */}
            <div className="hidden sm:block overflow-x-auto rounded-lg border border-[var(--border)]">
              <table className="w-full min-w-[640px] text-xs">
                <thead className="bg-[var(--surface-2)] text-[var(--text-muted)]">
                  <tr>
                    <th className="text-left px-4 py-2.5 font-medium whitespace-nowrap">
                      {t('settings.users.colUser')}
                    </th>
                    <th className="text-left px-3 py-2.5 font-medium whitespace-nowrap">
                      {t('settings.users.colRole')}
                    </th>
                    <th className="text-left px-3 py-2.5 font-medium whitespace-nowrap">
                      {t('settings.users.colProvider')}
                    </th>
                    <th className="text-left px-3 py-2.5 font-medium whitespace-nowrap">
                      {t('settings.users.colStatus')}
                    </th>
                    <th className="text-right px-4 py-2.5 font-medium whitespace-nowrap">
                      {t('settings.users.colAction')}
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border)]">
                  {users.map((u) => {
                    const isSelf = u.id === currentUserId
                    const isLastAdmin = u.role === 'admin' && u.enabled && activeAdminCount <= 1
                    const disableLocked = isSelf || isLastAdmin
                    const lockedHint = isSelf
                      ? t('settings.users.lockedSelfTitle')
                      : isLastAdmin
                        ? t('settings.users.lockedLastAdminTitle')
                        : undefined
                    return (
                      <tr
                        key={u.id}
                        className="hover:bg-[var(--surface-hover)] transition-colors"
                      >
                        <td className="px-4 py-3">
                          <div className="flex items-center gap-2.5 min-w-0">
                            <div className="w-7 h-7 rounded-full bg-[var(--accent-soft)] border border-[var(--accent-subtle-border)] text-[var(--accent-text)] text-[11px] font-semibold flex items-center justify-center shrink-0 uppercase">
                              {(u.username || 'U').slice(0, 1)}
                            </div>
                            <div className="min-w-0">
                              <div className="flex items-center gap-1.5">
                                <span className="font-semibold text-[var(--text)] truncate">
                                  {u.username}
                                </span>
                                {isSelf && (
                                  <FluentBadge appearance="tint" color="brand">
                                    {t('settings.users.youBadge')}
                                  </FluentBadge>
                                )}
                              </div>
                              <div className="text-[11px] text-[var(--text-muted)] truncate">
                                {u.email || (u.auth_provider === 'local' && u.has_password ? t('settings.users.passwordSet') : t('settings.users.ssoOnly'))}
                              </div>
                            </div>
                          </div>
                        </td>
                        <td className="px-3 py-3 whitespace-nowrap">
                          <FluentBadge
                            appearance="tint"
                            color={u.role === 'admin' ? 'brand' : 'neutral'}
                          >
                            {u.role === 'admin' && <ShieldCheck className="w-3 h-3" />}
                            <span>
                              {u.role === 'admin'
                                ? t('settings.users.roleAdmin')
                                : t('settings.users.roleUser')}
                            </span>
                          </FluentBadge>
                        </td>
                        <td className="px-3 py-3 whitespace-nowrap">
                          <div className="flex items-center gap-1.5">
                            <FluentBadge appearance="outline" color="neutral">
                              {providerLabel(u.auth_provider)}
                            </FluentBadge>
                          </div>
                        </td>
                        <td className="px-3 py-3 whitespace-nowrap">
                          <FluentBadge
                            appearance="tint"
                            color={u.enabled ? 'success' : 'danger'}
                          >
                            {u.enabled
                              ? t('settings.users.statusEnabled')
                              : t('settings.users.statusDisabled')}
                          </FluentBadge>
                        </td>
                        <td className="px-4 py-3 text-right whitespace-nowrap">
                          <div className="inline-flex items-center gap-1.5">
                            <button
                              type="button"
                              onClick={() => openEdit(u)}
                              className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center"
                              title={t('settings.users.editBtn')}
                              aria-label={t('settings.users.editBtn')}
                            >
                              <Pencil className="w-3.5 h-3.5" />
                            </button>
                            <button
                              type="button"
                              disabled={disableLocked}
                              onClick={() => handleToggleEnabled(u)}
                              className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center disabled:opacity-40"
                              title={
                                lockedHint ||
                                (u.enabled
                                  ? t('settings.users.disableBtn')
                                  : t('settings.users.enableBtn'))
                              }
                              aria-label={
                                lockedHint ||
                                (u.enabled
                                  ? t('settings.users.disableBtn')
                                  : t('settings.users.enableBtn'))
                              }
                            >
                              <Power
                                className={`w-3.5 h-3.5 ${
                                  u.enabled
                                    ? 'text-emerald-600 dark:text-emerald-400'
                                    : 'text-[var(--text-muted)]'
                                }`}
                              />
                            </button>
                            <button
                              type="button"
                              disabled={disableLocked}
                              onClick={() => setDeleteTarget(u)}
                              className="btn-secondary !h-8 !w-8 !min-h-0 !p-0 justify-center text-red-600 dark:text-red-400 hover:!bg-red-500/10 disabled:opacity-40"
                              title={lockedHint || t('settings.users.deleteBtn')}
                              aria-label={lockedHint || t('settings.users.deleteBtn')}
                            >
                              <Trash2 className="w-3.5 h-3.5" />
                            </button>
                          </div>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          </>
        )}
      </SectionCard>

      <Modal
        open={modalOpen}
        onClose={() => {
          if (!saving) setModalOpen(false)
        }}
        title={
          editing
            ? t('settings.users.editTitle', { username: editing.username })
            : t('settings.users.createTitle')
        }
        maxWidth="max-w-lg"
        footer={
          <div className="flex flex-wrap items-center justify-end gap-2 w-full">
            <button
              type="button"
              disabled={saving}
              onClick={() => setModalOpen(false)}
              className="btn-secondary !h-9 !min-h-0 !py-0 px-4 text-xs"
            >
              {t('cancel')}
            </button>
            <button
              type="submit"
              form="user-form"
              disabled={saving}
              className="btn-primary !h-9 !min-h-0 !py-0 px-5 text-xs"
            >
              {t('save')}
            </button>
          </div>
        }
      >
        <form id="user-form" onSubmit={handleSave} className="space-y-4 text-xs">
          {!editing && (
            <FormField label={t('settings.users.fieldUsername')}>
              <input
                className="input !h-9 !min-h-0"
                required
                placeholder={t('settings.users.fieldUsernamePlaceholder')}
                value={form.username}
                onChange={(e) => setForm({ ...form, username: e.target.value })}
              />
            </FormField>
          )}

          <FormField
            label={t('settings.users.fieldEmail')}
            hint={t('settings.users.fieldEmailHint')}
          >
            <input
              type="email"
              className="input !h-9 !min-h-0"
              placeholder={t('settings.users.fieldEmailPlaceholder')}
              value={form.email}
              onChange={(e) => setForm({ ...form, email: e.target.value })}
            />
          </FormField>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <FormField label={t('settings.users.fieldRole')}>
              <FluentSelect
                value={form.role}
                disabled={isEditingSelf || isEditingLastAdmin}
                onChange={(val) =>
                  setForm({ ...form, role: val === 'admin' ? 'admin' : 'user' })
                }
                options={[
                  { value: 'user', label: t('settings.users.roleUser') },
                  { value: 'admin', label: t('settings.users.roleAdmin') },
                ]}
              />
            </FormField>
            <FormField label={t('settings.users.fieldProvider')}>
              <FluentSelect
                value={form.auth_provider}
                onChange={(val) => {
                  const nextProvider =
                    val === 'oidc' || val === 'sso_header' ? val : 'local'
                  setForm({
                    ...form,
                    auth_provider: nextProvider,
                    password: nextProvider === 'local' ? form.password : '',
                  })
                }}
                options={[
                  { value: 'local', label: t('settings.users.providerLocal') },
                  { value: 'oidc', label: t('settings.users.providerOidc') },
                  { value: 'sso_header', label: t('settings.users.providerHeader') },
                ]}
              />
            </FormField>
          </div>

          {form.auth_provider === 'local' ? (
            <FormField
              label={
                editing
                  ? t('settings.users.fieldPasswordReset')
                  : t('settings.users.fieldPassword')
              }
            >
              <input
                type="password"
                className="input !h-9 !min-h-0"
                placeholder={
                  editing
                    ? t('settings.users.fieldPasswordResetPlaceholder')
                    : t('settings.users.fieldPasswordPlaceholder')
                }
                required={!editing || !editing.has_password}
                minLength={form.password ? 6 : undefined}
                value={form.password}
                onChange={(e) => setForm({ ...form, password: e.target.value })}
                autoComplete="new-password"
              />
            </FormField>
          ) : editing && editing.auth_provider === 'local' ? (
            <FluentInfoBar
              intent="warning"
              title={t('settings.users.switchToSsoWarnTitle')}
              message={t('settings.users.switchToSsoWarnMsg')}
            />
          ) : (
            <FluentInfoBar
              intent="info"
              title={t('settings.users.ssoOnly')}
              message={t('settings.users.ssoNoPasswordNote')}
            />
          )}

          <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/40 px-3.5 py-2.5">
            <FluentToggle
              checked={form.enabled}
              disabled={isEditingSelf || isEditingLastAdmin}
              onChange={(checked) => setForm({ ...form, enabled: checked })}
              label={t('settings.users.fieldEnabled')}
              description={t('settings.users.fieldEnabledDesc')}
            />
          </div>

          {formErr && (
            <FluentInfoBar
              intent="error"
              title={t('settings.users.saveFailed')}
              message={formErr}
              onDismiss={() => setFormErr('')}
            />
          )}
        </form>
      </Modal>

      <ConfirmDialog
        open={!!deleteTarget}
        title={t('settings.users.deleteDialogTitle')}
        message={t('settings.users.deleteDialogMsg', {
          username: deleteTarget?.username || '',
        })}
        confirmLabel={t('settings.users.deleteConfirm')}
        cancelLabel={t('cancel')}
        danger
        busy={deleting}
        onConfirm={handleConfirmDelete}
        onCancel={() => setDeleteTarget(null)}
      />
    </>
  )
}
