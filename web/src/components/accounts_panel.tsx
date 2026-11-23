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
import { derive_account_state } from '../format_utils'
import type { AccountFilter, AccountItem, ProxyItem } from '../types'
import { AccountRow } from './account_row'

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
  const [filter, set_filter] = useState<AccountFilter>('all')
  const [keyword, set_keyword] = useState('')
  const [drawer_open, set_drawer_open] = useState(false)
  const [feedback, set_feedback] = useState<{ kind: 'error' | 'success' | 'warn'; text: string } | null>(null)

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

  const now_sec = Math.floor(Date.now() / 1000)
  let healthy_count = 0
  let expiring_count = 0
  let expired_count = 0
  let disabled_count = 0
  const normalized_keyword = keyword.trim().toLowerCase()

  const filtered_accounts: AccountItem[] = []
  for (const item of accounts) {
    const state = derive_account_state(item, now_sec)
    if (state === 'healthy') {
      healthy_count += 1
    } else if (state === 'expiring') {
      expiring_count += 1
    } else if (state === 'expired') {
      expired_count += 1
    } else {
      disabled_count += 1
    }

    if (filter !== 'all' && state !== filter) {
      continue
    }
    if (normalized_keyword) {
      const haystack = `${item.email} ${item.display_name} ${item.provider} ${item.region}`.toLowerCase()
      if (!haystack.includes(normalized_keyword)) {
        continue
      }
    }
    filtered_accounts.push(item)
  }

  const handle_refresh = useCallback(
    async (id: number) => {
      set_busy_id(id)
      set_feedback(null)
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
      set_feedback(null)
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
      set_feedback(null)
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
      set_feedback(null)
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
    set_feedback(null)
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
    set_feedback(null)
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

  return (
    <div className="main-container">
      <header className="page-header">
        <div>
          <h1 className="page-title">多账号管理台账</h1>
          <p className="page-desc">
            管理上游 QuickWork OAuth 账号池、令牌刷新状态与最近错误信息。
          </p>
        </div>
        <div className="header-actions header-actions-grid">
          <button
            type="button"
            className="btn"
            disabled={assigning_proxies || loading}
            onClick={handle_assign_proxies}
          >
            {assigning_proxies ? '正在分配...' : '一键分配家宽'}
          </button>
          <button
            type="button"
            className="btn"
            disabled={refreshing_all || loading}
            onClick={handle_refresh_all}
          >
            {refreshing_all ? '正在全量刷新...' : '全量刷新'}
          </button>
          <button
            type="button"
            className="btn btn-primary btn-main-action"
            onClick={() => set_drawer_open(true)}
          >
            新增 OAuth 账号
          </button>
        </div>
      </header>

      {feedback ? (
        <div
          className={
            feedback.kind === 'error'
              ? 'banner banner-error'
              : feedback.kind === 'warn'
                ? 'banner banner-warn'
                : 'banner banner-success'
          }
        >
          {feedback.text}
        </div>
      ) : null}

      <section className="metrics-bar metrics-scroll" aria-label="账号状态统计">
        <div className="metric-cell">
          <div className="metric-label">账号总数</div>
          <div className="metric-value">{accounts.length}</div>
        </div>
        <div className="metric-cell">
          <div className="metric-label">可用</div>
          <div className="metric-value metric-healthy">{healthy_count}</div>
        </div>
        <div className="metric-cell">
          <div className="metric-label">即将过期</div>
          <div className="metric-value metric-warn">{expiring_count}</div>
        </div>
        <div className="metric-cell">
          <div className="metric-label">已过期</div>
          <div className="metric-value metric-danger">{expired_count}</div>
        </div>
        <div className="metric-cell">
          <div className="metric-label">已禁用</div>
          <div className="metric-value metric-disabled">{disabled_count}</div>
        </div>
      </section>

      <section className="surface-panel panel-list-host">
        <div className="toolbar">
          <div className="filter-tabs" role="tablist" aria-label="账号状态筛选">
            <button
              type="button"
              role="tab"
              aria-selected={filter === 'all'}
              className={filter === 'all' ? 'filter-tab filter-tab-active' : 'filter-tab'}
              onClick={() => set_filter('all')}
            >
              全部 {accounts.length}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={filter === 'healthy'}
              className={filter === 'healthy' ? 'filter-tab filter-tab-active' : 'filter-tab'}
              onClick={() => set_filter('healthy')}
            >
              可用 {healthy_count}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={filter === 'expiring'}
              className={filter === 'expiring' ? 'filter-tab filter-tab-active' : 'filter-tab'}
              onClick={() => set_filter('expiring')}
            >
              即将过期 {expiring_count}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={filter === 'expired'}
              className={filter === 'expired' ? 'filter-tab filter-tab-active' : 'filter-tab'}
              onClick={() => set_filter('expired')}
            >
              已过期 {expired_count}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={filter === 'disabled'}
              className={filter === 'disabled' ? 'filter-tab filter-tab-active' : 'filter-tab'}
              onClick={() => set_filter('disabled')}
            >
              已禁用 {disabled_count}
            </button>
          </div>
          <input
            type="search"
            className="input search-input"
            placeholder="搜索邮箱、Provider 或区域"
            value={keyword}
            onChange={(e) => set_keyword(e.target.value)}
          />
        </div>

        {loading && accounts.length === 0 ? (
          <div className="empty-state">正在加载账号台账...</div>
        ) : filtered_accounts.length === 0 ? (
          <div className="empty-state">
            {accounts.length === 0
              ? '暂无上游账号，点击右上角新增 OAuth 账号。'
              : '当前筛选条件下无匹配账号。'}
          </div>
        ) : (
          <div className="table-wrap">
            <table className="data-table account-table">
              <thead>
                <tr>
                  <th>账号与来源</th>
                  <th>家宽代理</th>
                  <th>状态</th>
                  <th>令牌有效期</th>
                  <th>调用统计</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {filtered_accounts.map((account) => (
                  <AccountRow
                    key={account.id}
                    account={account}
                    proxies={proxies}
                    proxy_map={proxy_map}
                    now_sec={now_sec}
                    busy_id={busy_id}
                    on_refresh={handle_refresh}
                    on_toggle={handle_toggle}
                    on_delete={handle_delete}
                    on_bind_proxy={handle_bind_proxy}
                  />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {drawer_open ? (
        <Suspense fallback={null}>
          <OAuthWizardDrawer
            proxies={proxies}
            on_close={() => set_drawer_open(false)}
            on_completed={() => {
              set_drawer_open(false)
              set_feedback({ kind: 'success', text: '新 OAuth 账号已添加' })
              void load_accounts()
            }}
            on_unauthorized={on_unauthorized}
          />
        </Suspense>
      ) : null}
    </div>
  )
}
