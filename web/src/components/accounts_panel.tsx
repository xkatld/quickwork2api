import { lazy, Suspense, useCallback, useEffect, useMemo, useState } from 'react'
import {
  ApiError,
  assign_proxies,
  bind_account_proxy,
  delete_account,
  list_accounts,
  list_proxies,
  refresh_account,
  refresh_all_accounts,
  toggle_account
} from '../api_client'
import { derive_account_state, format_provider_label } from '../format_utils'
import type { AccountItem, ProxyItem } from '../types'
import { Network, Plus, RefreshCw } from 'lucide-react'
import { AccountActions, account_fields, account_name, type AccountEntry } from './account_row'
import { PageHeader, set_feedback } from './data_table/controls'
import { DataTable } from './data_table/data_table'
import { Button } from './ui/button'

const OAuthWizardDrawer = lazy(() =>
  import('./oauth_wizard_drawer').then((m) => ({ default: m.OAuthWizardDrawer }))
)

interface AccountsPanelProps {
  on_unauthorized: () => void
}

export function AccountsPanel({ on_unauthorized }: AccountsPanelProps) {
  const [accounts, set_accounts] = useState<AccountItem[]>([])
  const [proxies, set_proxies] = useState<ProxyItem[]>([])
  const [loading, set_loading] = useState(true)
  const [refreshing_all, set_refreshing_all] = useState(false)
  const [assigning_proxies, set_assigning_proxies] = useState(false)
  const [busy_id, set_busy_id] = useState<number | null>(null)
  const [drawer_open, set_drawer_open] = useState(false)

  const load_accounts = useCallback(
    async (signal?: AbortSignal) => {
      set_loading(true)
      try {
        const [accounts_res, proxies_res] = await Promise.allSettled([
          list_accounts(signal),
          list_proxies(signal)
        ])
        if (signal?.aborted) {
          return
        }
        const has_unauthorized =
          (accounts_res.status === 'rejected' &&
            accounts_res.reason instanceof ApiError &&
            accounts_res.reason.status === 401) ||
          (proxies_res.status === 'rejected' &&
            proxies_res.reason instanceof ApiError &&
            proxies_res.reason.status === 401)
        if (has_unauthorized) {
          on_unauthorized()
          return
        }
        if (accounts_res.status === 'rejected') {
          throw accounts_res.reason
        }
        set_accounts(accounts_res.value)
        if (proxies_res.status === 'fulfilled') {
          set_proxies(proxies_res.value)
        } else {
          const reason = proxies_res.reason
          set_feedback({
            kind: 'warn',
            text:
              reason instanceof Error
                ? `加载家宽代理列表失败: ${reason.message}`
                : '加载家宽代理列表失败'
          })
        }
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
          text: err instanceof Error ? err.message : '加载账号列表失败'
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
    void load_accounts(controller.signal)
    return () => controller.abort()
  }, [load_accounts])

  const [now_sec, set_now_sec] = useState(() => Math.floor(Date.now() / 1000))
  useEffect(() => {
    const timer = window.setInterval(() => set_now_sec(Math.floor(Date.now() / 1000)), 30000)
    return () => window.clearInterval(timer)
  }, [])

  const providers = useMemo(() => Array.from(new Set(accounts.map((item) => format_provider_label(item.provider)))), [accounts])
  const entries = useMemo(() => accounts.map((item) => ({
    ...item, state: derive_account_state(item, now_sec),
  })), [accounts, now_sec])

  const handle_refresh = useCallback(
    async (id: number) => {
      set_busy_id(id)
      try {
        const updated = await refresh_account(id)
        if (updated) {
          set_accounts((prev) => prev.map((row) => (row.id === id ? updated : row)))
        } else {
          await load_accounts()
        }
        set_feedback({ kind: 'success', text: `账号 #${id} 令牌刷新完成` })
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '刷新账号失败'
        })
        await load_accounts()
      } finally {
        set_busy_id(null)
      }
    },
    [load_accounts, on_unauthorized]
  )

  const handle_toggle = useCallback(
    async (id: number) => {
      set_busy_id(id)
      try {
        const updated = await toggle_account(id)
        if (updated) {
          set_accounts((prev) => prev.map((row) => (row.id === id ? updated : row)))
        } else {
          set_accounts((prev) =>
            prev.map((row) => (row.id === id ? { ...row, disabled: !row.disabled } : row))
          )
        }
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '切换账号状态失败'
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
        await delete_account(id)
        set_accounts((prev) => prev.filter((row) => row.id !== id))
        set_feedback({ kind: 'success', text: `账号 #${id} 已删除` })
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '删除账号失败'
        })
      } finally {
        set_busy_id(null)
      }
    },
    [on_unauthorized]
  )

  const proxy_map = useMemo(() => {
    const map = new Map<number, ProxyItem>()
    for (const proxy of proxies) {
      map.set(proxy.id, proxy)
    }
    return map
  }, [proxies])

  const handle_bind_proxy = useCallback(
    async (account_id: number, proxy_id: number) => {
      set_busy_id(account_id)
      try {
        const updated = await bind_account_proxy(account_id, proxy_id)
        if (updated) {
          set_accounts((prev) => prev.map((row) => (row.id === account_id ? updated : row)))
        } else {
          const selected_proxy = proxy_map.get(proxy_id)
          set_accounts((prev) =>
            prev.map((row) =>
              row.id === account_id
                ? {
                    ...row,
                    proxy_id,
                    proxy_label:
                      proxy_id > 0
                        ? selected_proxy?.name || selected_proxy?.masked_url || `代理 #${proxy_id}`
                        : ''
                  }
                : row
            )
          )
        }
        set_feedback({
          kind: 'success',
          text: proxy_id > 0 ? `账号 #${account_id} 已绑定家宽代理` : `账号 #${account_id} 已解除代理绑定`
        })
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '绑定家宽代理失败'
        })
      } finally {
        set_busy_id(null)
      }
    },
    [on_unauthorized, proxy_map]
  )

  async function handle_assign_proxies() {
    set_assigning_proxies(true)
    try {
      const res = await assign_proxies('unassigned')
      await load_accounts()
      set_feedback({
        kind: 'success',
        text: res.message || `一键分配家宽完成，已分配 ${res.assigned} 个账号`
      })
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_feedback({
        kind: 'error',
        text: err instanceof Error ? err.message : '一键分配家宽失败'
      })
    } finally {
      set_assigning_proxies(false)
    }
  }

  async function handle_refresh_all() {
    set_refreshing_all(true)
    try {
      const summary = await refresh_all_accounts()
      await load_accounts()
      if (summary.failed > 0) {
        set_feedback({
          kind: 'warn',
          text: `全量刷新完成：共 ${summary.total} 个账号，其中 ${summary.failed} 个刷新失败`
        })
      } else {
        set_feedback({
          kind: 'success',
          text: summary.total > 0 ? `全部 ${summary.total} 个账号刷新完成` : '全部账号刷新完成'
        })
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_feedback({
        kind: 'error',
        text: err instanceof Error ? err.message : '全量刷新失败'
      })
    } finally {
      set_refreshing_all(false)
    }
  }

  const busy = loading || assigning_proxies || refreshing_all || busy_id !== null
  const fields = account_fields({ providers, proxies, proxy_map, busy, now_sec, bind: handle_bind_proxy })

  return (
    <div className='space-y-5'>
      <PageHeader title='账号管理'>
        <Button variant='outline' disabled={busy || !accounts.length} onClick={handle_assign_proxies}>
          <Network />{assigning_proxies ? '分配中' : '分配代理'}
        </Button>
        <Button variant='outline' disabled={busy || !accounts.length} onClick={handle_refresh_all}>
          <RefreshCw className={refreshing_all ? 'animate-spin' : ''} />{refreshing_all ? '刷新中' : '全部刷新'}
        </Button>
        <Button onClick={() => set_drawer_open(true)} disabled={busy}><Plus />添加账号</Button>
      </PageHeader>
      <DataTable<AccountEntry> data={entries} fields={fields} name={account_name} busy={busy} loading={loading}
        placeholder='搜索邮箱、名称或区域'
        empty_action={{ label: '添加账号', run: () => set_drawer_open(true) }}
        actions={(item) => (
          <AccountActions item={item} busy={busy} on_refresh={handle_refresh} on_toggle={handle_toggle} on_delete={handle_delete} />
        )}
      />

      {drawer_open ? (
        <Suspense fallback={null}>
          <OAuthWizardDrawer
            proxies={proxies}
            on_close={() => set_drawer_open(false)}
            on_completed={() => {
              set_drawer_open(false)
              set_feedback({ kind: 'success', text: '账号已添加' })
              void load_accounts()
            }}
            on_unauthorized={on_unauthorized}
          />
        </Suspense>
      ) : null}
    </div>
  )
}
