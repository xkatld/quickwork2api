import { lazy, Suspense, useCallback, useEffect, useState, type FormEvent } from 'react'
import {
  ApiError,
  change_admin_password,
  delete_key,
  list_keys,
  toggle_key
} from '../api_client'
import type { ApiKeyItem, StaticKeyInfo } from '../types'
import { KeyRound, Plus } from 'lucide-react'
import { KEY_FIELDS, key_name } from './api_key_row'
import { PageHeader, RowActions, set_feedback } from './data_table/controls'
import { DataTable } from './data_table/data_table'
import { Badge } from './ui/badge'
import { Button } from './ui/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from './ui/dialog'
import { Input } from './ui/input'
import { Label } from './ui/label'

const CreateKeyModal = lazy(() =>
  import('./create_key_modal').then((m) => ({ default: m.CreateKeyModal }))
)

interface KeysPanelProps {
  on_unauthorized: () => void
}

export function KeysPanel({ on_unauthorized }: KeysPanelProps) {
  const [static_keys, set_static_keys] = useState<StaticKeyInfo[]>([])
  const [dynamic_keys, set_dynamic_keys] = useState<ApiKeyItem[]>([])
  const [loading, set_loading] = useState(true)
  const [busy_id, set_busy_id] = useState<number | null>(null)
  const [modal_open, set_modal_open] = useState(false)

  const [current_password, set_current_password] = useState('')
  const [new_password, set_new_password] = useState('')
  const [confirm_password, set_confirm_password] = useState('')
  const [pwd_submitting, set_pwd_submitting] = useState(false)
  const [password_open, set_password_open] = useState(false)

  function close_password() {
    set_current_password('')
    set_new_password('')
    set_confirm_password('')
    set_password_open(false)
  }

  const load_keys = useCallback(
    async (signal?: AbortSignal) => {
      set_loading(true)
      try {
        const res = await list_keys(signal)
        set_static_keys(res.static_keys)
        set_dynamic_keys(res.dynamic_keys)
      } catch (err) {
        if (signal?.aborted) {
          return
        }
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '加载密钥列表失败'
        })
      } finally {
        if (!signal?.aborted) {
          set_loading(false)
        }
      }
    },
    [on_unauthorized]
  )

  useEffect(() => {
    const controller = new AbortController()
    void load_keys(controller.signal)
    return () => controller.abort()
  }, [load_keys])

  const handle_toggle = useCallback(
    async (id: number) => {
      set_busy_id(id)
      try {
        const updated = await toggle_key(id)
        if (updated) {
          set_dynamic_keys((prev) => prev.map((row) => (row.id === id ? updated : row)))
        } else {
          set_dynamic_keys((prev) =>
            prev.map((row) => (row.id === id ? { ...row, enabled: !row.enabled } : row))
          )
        }
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '切换密钥状态失败'
        })
      } finally {
        set_busy_id(null)
      }
    },
    [on_unauthorized]
  )

  const handle_delete = useCallback(
    async (id: number) => {
      set_busy_id(id)
      try {
        await delete_key(id)
        set_dynamic_keys((prev) => prev.filter((row) => row.id !== id))
        set_feedback({ kind: 'success', text: `密钥 #${id} 已删除` })
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '删除密钥失败'
        })
      } finally {
        set_busy_id(null)
      }
    },
    [on_unauthorized]
  )

  async function handle_change_password(event: FormEvent) {
    event.preventDefault()
    if (new_password.length < 8) {
      set_feedback({ kind: 'error', text: '新密码长度不能少于 8 位' })
      return
    }
    if (new_password !== confirm_password) {
      set_feedback({ kind: 'error', text: '两次输入的新密码不一致' })
      return
    }
    set_pwd_submitting(true)
    try {
      await change_admin_password(current_password, new_password)
      close_password()
      set_feedback({ kind: 'success', text: '管理员密码已更新' })
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_feedback({
        kind: 'error',
        text: err instanceof Error ? err.message : '修改密码失败'
      })
    } finally {
      set_pwd_submitting(false)
    }
  }

  const busy = loading || busy_id !== null
  const passwords = [
    { id: 'current', label: '当前密码', value: current_password, change: set_current_password },
    { id: 'new', label: '新密码', value: new_password, change: set_new_password },
    { id: 'confirm', label: '确认新密码', value: confirm_password, change: set_confirm_password },
  ]

  return (
    <div className='space-y-5'>
      <PageHeader title='密钥管理'>
        <Dialog open={password_open} onOpenChange={(open) => {
          if (open) set_password_open(true)
          else if (!pwd_submitting) close_password()
        }}>
          <DialogTrigger asChild><Button variant='outline'><KeyRound />修改密码</Button></DialogTrigger>
          <DialogContent aria-describedby={undefined} showCloseButton={!pwd_submitting} className='sm:max-w-md'>
            <DialogHeader><DialogTitle>修改管理员密码</DialogTitle></DialogHeader>
            <form onSubmit={handle_change_password} className='space-y-5'>
              {passwords.map(({ id, label, value, change }) => (
                <div key={id} className='space-y-2'>
                  <Label htmlFor={`pwd-${id}`}>{label}</Label>
                  <Input id={`pwd-${id}`} type='password' required disabled={pwd_submitting}
                    autoComplete={id === 'current' ? 'current-password' : 'new-password'}
                    placeholder={id === 'new' ? '至少 8 位字符' : undefined}
                    value={value} onChange={(event) => change(event.target.value)} />
                </div>
              ))}
              <DialogFooter>
                <Button type='button' variant='outline' disabled={pwd_submitting} onClick={close_password}>取消</Button>
                <Button type='submit' disabled={pwd_submitting}>{pwd_submitting ? '更新中' : '更新密码'}</Button>
              </DialogFooter>
            </form>
          </DialogContent>
        </Dialog>
        <Button onClick={() => set_modal_open(true)} disabled={busy}><Plus />创建密钥</Button>
      </PageHeader>
      {static_keys.length > 0 && (
        <div className='flex flex-wrap items-center gap-2'>
          <h2 className='text-sm font-medium'>静态密钥</h2>
          {static_keys.map(({ prefix }, index) => <Badge variant='secondary' className='max-w-full font-mono break-all whitespace-normal select-all' key={index}>{prefix}</Badge>)}
        </div>
      )}
      <DataTable data={dynamic_keys} fields={KEY_FIELDS} name={key_name} busy={busy} loading={loading}
        placeholder='搜索名称或前缀'
        empty_action={{ label: '创建密钥', run: () => set_modal_open(true) }}
        actions={(item) => (
          <RowActions id={item.id} name={key_name(item)} enabled={item.enabled} busy={busy}
            on_toggle={handle_toggle} on_delete={handle_delete} />
        )}
      />
      {modal_open ? (
        <Suspense fallback={null}>
          <CreateKeyModal
            on_close={() => set_modal_open(false)}
            on_created={(created_key) => {
              set_modal_open(false)
              set_dynamic_keys((prev) => [created_key, ...prev])
              set_feedback({ kind: 'success', text: `密钥 ${created_key.name} 已创建` })
            }}
            on_unauthorized={on_unauthorized}
          />
        </Suspense>
      ) : null}
    </div>
  )
}
