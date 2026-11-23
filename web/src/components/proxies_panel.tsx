import { memo, useCallback, useEffect, useState, type FormEvent } from 'react'
import {
  ApiError,
  assign_proxies,
  batch_import_proxies,
  delete_proxy,
  list_proxies,
  test_proxies,
  toggle_proxy
} from '../api_client'
import { format_proxy_latency, format_relative_time } from '../format_utils'
import type { ProxyBatchImportResult, ProxyItem } from '../types'
import { ImportIcon } from './nav_icons'

interface ProxiesPanelProps {
  on_unauthorized: () => void
}

interface ProxyRowProps {
  proxy: ProxyItem
  now_sec: number
  busy_id: number | null
  on_test: (id: number) => void
  on_toggle: (id: number) => void
  on_delete: (id: number) => void
}

function get_latency_badge_class(latency_ms: number, last_tested_at: number, last_error: string): string {
  if (last_error && latency_ms <= 0) {
    return 'latency-badge latency-danger'
  }
  if (latency_ms > 0) {
    if (latency_ms <= 300) {
      return 'latency-badge latency-fast'
    }
    if (latency_ms <= 800) {
      return 'latency-badge latency-warn'
    }
    return 'latency-badge latency-danger'
  }
  if (!last_tested_at || last_tested_at <= 0) {
    return 'latency-badge latency-idle'
  }
  return 'latency-badge latency-fast'
}

const ProxyRow = memo(function ProxyRow({
  proxy,
  now_sec,
  busy_id,
  on_test,
  on_toggle,
  on_delete
}: ProxyRowProps) {
  const [confirming_delete, set_confirming_delete] = useState(false)
  const is_busy = busy_id === proxy.id
  const has_error = Boolean(proxy.last_error)
  const latency_class = get_latency_badge_class(
    proxy.last_latency_ms,
    proxy.last_checked_at,
    proxy.last_error
  )

  return (
    <tr className="list-row proxy-card-row">
      <td className="cell-identity" data-label="代理节点">
        <div className="identity-head">
          <div className="row-primary">{proxy.name || `代理 #${proxy.id}`}</div>
          <span
            className={
              (proxy.enabled ? 'status-badge badge-healthy' : 'status-badge badge-disabled') +
              ' mobile-only-badge'
            }
          >
            <span className="status-dot" />
            {proxy.enabled ? '已启用' : '已禁用'}
          </span>
        </div>
        <div className="row-sub mono">{proxy.masked_url || '-'}</div>
        {has_error ? <div className="inline-error">最近报错: {proxy.last_error}</div> : null}
      </td>
      <td className="cell-status" data-label="启用状态">
        <span className={proxy.enabled ? 'status-badge badge-healthy' : 'status-badge badge-disabled'}>
          <span className="status-dot" />
          {proxy.enabled ? '已启用' : '已禁用'}
        </span>
      </td>
      <td className="mono cell-meta-left" data-label="绑定账号数">
        <div className="cell-value">
          <div className="row-primary">{proxy.bound_count} 个</div>
          <div className="row-sub">已绑定账号</div>
        </div>
      </td>
      <td className="mono cell-meta-right" data-label="测速延迟">
        <div className="cell-value">
          <span className={latency_class}>
            {format_proxy_latency(proxy.last_latency_ms, proxy.last_checked_at, proxy.last_error)}
          </span>
          <div className="row-sub">检查于 {format_relative_time(proxy.last_checked_at, now_sec)}</div>
        </div>
      </td>
      <td className="cell-actions" data-label="操作">
        {confirming_delete ? (
          <div className="row-actions row-actions-2">
            <button
              type="button"
              className="btn btn-danger btn-sm"
              disabled={is_busy}
              onClick={() => {
                set_confirming_delete(false)
                on_delete(proxy.id)
              }}
            >
              确认删除
            </button>
            <button
              type="button"
              className="btn btn-sm"
              disabled={is_busy}
              onClick={() => set_confirming_delete(false)}
            >
              取消
            </button>
          </div>
        ) : (
          <div className="row-actions row-actions-3">
            <button
              type="button"
              className="btn btn-sm"
              disabled={is_busy}
              onClick={() => on_test(proxy.id)}
            >
              测速
            </button>
            <button
              type="button"
              className="btn btn-sm"
              disabled={is_busy}
              onClick={() => on_toggle(proxy.id)}
            >
              {proxy.enabled ? '禁用' : '启用'}
            </button>
            <button
              type="button"
              className="btn btn-danger btn-sm"
              disabled={is_busy}
              onClick={() => set_confirming_delete(true)}
            >
              删除
            </button>
          </div>
        )}
      </td>
    </tr>
  )
})

export function ProxiesPanel({ on_unauthorized }: ProxiesPanelProps) {
  const [proxies, set_proxies] = useState<ProxyItem[]>([])
  const [loading, set_loading] = useState(true)
  const [busy_id, set_busy_id] = useState<number | null>(null)
  const [testing_all, set_testing_all] = useState(false)
  const [assigning, set_assigning] = useState(false)
  const [importing, set_importing] = useState(false)
  const [import_open, set_import_open] = useState<boolean | null>(null)
  const [import_text, set_import_text] = useState('')
  const [import_result, set_import_result] = useState<ProxyBatchImportResult | null>(null)
  const [feedback, set_feedback] = useState<{ kind: 'error' | 'success' | 'warn'; text: string } | null>(null)

  const load_proxies = useCallback(
    async (signal?: AbortSignal) => {
      set_loading(true)
      try {
        const items = await list_proxies(signal)
        set_proxies(items)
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
          text: err instanceof Error ? err.message : '加载代理列表失败'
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
    void load_proxies(controller.signal)
    return () => controller.abort()
  }, [load_proxies])

  const now_sec = Math.floor(Date.now() / 1000)
  let enabled_count = 0
  let disabled_count = 0
  let error_count = 0
  for (const item of proxies) {
    if (item.enabled) {
      enabled_count += 1
    } else {
      disabled_count += 1
    }
    if (item.last_error) {
      error_count += 1
    }
  }

  const show_import = import_open ?? (!loading && proxies.length === 0)

  async function handle_batch_import(event: FormEvent) {
    event.preventDefault()
    if (!import_text.trim()) {
      set_feedback({ kind: 'warn', text: '请先粘贴至少一条代理地址' })
      return
    }
    set_importing(true)
    set_feedback(null)
    try {
      const result = await batch_import_proxies(import_text)
      set_import_result(result)
      if (result.imported > 0) {
        set_import_text('')
      }
      if (result.failed.length > 0) {
        set_import_open(true)
      } else if (result.imported > 0) {
        set_import_open(false)
      }
      await load_proxies()
      set_feedback({
        kind: result.failed.length > 0 ? 'warn' : 'success',
        text: `批量导入完成：成功 ${result.imported} 条，重复跳过 ${result.skipped} 条，失败 ${result.failed.length} 条`
      })
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_feedback({
        kind: 'error',
        text: err instanceof Error ? err.message : '批量导入代理失败'
      })
    } finally {
      set_importing(false)
    }
  }

  async function handle_test_all() {
    set_testing_all(true)
    set_feedback(null)
    try {
      const summary = await test_proxies()
      if (summary.proxies.length > 0) {
        set_proxies(summary.proxies)
      } else {
        await load_proxies()
      }
      const total = summary.passed + summary.failed
      if (summary.failed > 0) {
        set_feedback({
          kind: 'warn',
          text: `全部测速完成：共 ${total} 条，通过 ${summary.passed} 条，异常 ${summary.failed} 条`
        })
      } else {
        set_feedback({
          kind: 'success',
          text: total > 0 ? `全部 ${total} 条代理测速通过` : '全部代理测速完成'
        })
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_feedback({
        kind: 'error',
        text: err instanceof Error ? err.message : '全部测速失败'
      })
    } finally {
      set_testing_all(false)
    }
  }

  async function handle_assign(mode: 'unassigned' | 'all') {
    set_assigning(true)
    set_feedback(null)
    try {
      const res = await assign_proxies(mode)
      await load_proxies()
      const action_label = mode === 'all' ? '全部重新均衡分配' : '未绑定账号均衡分配'
      set_feedback({
        kind: 'success',
        text: res.message || `${action_label}完成，已更新 ${res.assigned} 个账号`
      })
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_feedback({
        kind: 'error',
        text: err instanceof Error ? err.message : '分配家宽代理失败'
      })
    } finally {
      set_assigning(false)
    }
  }

  const handle_test_one = useCallback(
    async (id: number) => {
      set_busy_id(id)
      set_feedback(null)
      try {
        const summary = await test_proxies([id])
        if (summary.proxies.length > 0) {
          set_proxies(summary.proxies)
        } else {
          await load_proxies()
        }
        const target = summary.proxies.find((item) => item.id === id)
        if (summary.failed > 0 || (target && target.last_error)) {
          set_feedback({
            kind: 'warn',
            text: `代理 #${id} 测速失败: ${target?.last_error || '连接异常'}`
          })
        } else {
          set_feedback({
            kind: 'success',
            text:
              target && target.last_latency_ms > 0
                ? `代理 #${id} 测速完成，延迟 ${target.last_latency_ms} ms`
                : `代理 #${id} 测速完成`
          })
        }
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '代理测速失败'
        })
      } finally {
        set_busy_id(null)
      }
    },
    [load_proxies, on_unauthorized]
  )

  const handle_toggle = useCallback(
    async (id: number) => {
      set_busy_id(id)
      set_feedback(null)
      try {
        const updated = await toggle_proxy(id)
        if (updated) {
          set_proxies((prev) => prev.map((row) => (row.id === id ? updated : row)))
        } else {
          set_proxies((prev) =>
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
          text: err instanceof Error ? err.message : '切换代理状态失败'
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
        await delete_proxy(id)
        set_proxies((prev) => prev.filter((row) => row.id !== id))
        set_feedback({ kind: 'success', text: `代理 #${id} 已删除` })
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '删除代理失败'
        })
      } finally {
        set_busy_id(null)
      }
    },
    [on_unauthorized]
  )

  return (
    <div className="main-container">
      <header className="page-header">
        <div>
          <h1 className="page-title">家宽代理池</h1>
          <p className="page-desc">
            管理住宅出口代理节点、连通性测速与账号均衡绑定。
          </p>
        </div>
        <div className="header-actions header-actions-grid">
          <button
            type="button"
            className="btn"
            aria-expanded={show_import}
            onClick={() => set_import_open(!show_import)}
          >
            <ImportIcon size={15} />
            <span>{show_import ? '收起导入' : '批量导入'}</span>
          </button>
          <button
            type="button"
            className="btn"
            disabled={testing_all || loading || proxies.length === 0}
            onClick={handle_test_all}
          >
            {testing_all ? '正在测速...' : '全部测速'}
          </button>
          <button
            type="button"
            className="btn"
            disabled={assigning || loading || enabled_count === 0}
            onClick={() => void handle_assign('unassigned')}
          >
            {assigning ? '正在分配...' : '分配未绑定'}
          </button>
          <button
            type="button"
            className="btn btn-primary btn-main-action"
            disabled={assigning || loading || enabled_count === 0}
            onClick={() => void handle_assign('all')}
          >
            全部重新均衡分配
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

      <section className="metrics-bar metrics-bar-4 metrics-scroll" aria-label="代理池统计">
        <div className="metric-cell">
          <div className="metric-label">代理总数</div>
          <div className="metric-value">{proxies.length}</div>
        </div>
        <div className="metric-cell">
          <div className="metric-label">已启用</div>
          <div className="metric-value metric-healthy">{enabled_count}</div>
        </div>
        <div className="metric-cell">
          <div className="metric-label">已禁用</div>
          <div className="metric-value metric-disabled">{disabled_count}</div>
        </div>
        <div className="metric-cell">
          <div className="metric-label">测速异常</div>
          <div className="metric-value metric-danger">{error_count}</div>
        </div>
      </section>

      <div className="section-stack">
        {show_import ? (
          <section className="surface-panel panel-section">
            <div className="section-head-row">
              <div>
                <h2 className="section-title">批量导入家宽代理</h2>
                <p className="section-desc" style={{ marginBottom: 0 }}>
                  每行粘贴一条代理，支持 http://user:pass@ip:port、ip:port:user:pass、ip:port、socks5://user:pass@ip:port 格式。
                </p>
              </div>
              {proxies.length > 0 ? (
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => set_import_open(false)}
                >
                  收起
                </button>
              ) : null}
            </div>
            <form onSubmit={handle_batch_import} style={{ marginTop: 14 }}>
              <div className="form-field">
                <textarea
                  className="textarea mono"
                  rows={4}
                  value={import_text}
                  onChange={(e) => set_import_text(e.target.value)}
                  placeholder={'http://user:pass@1.2.3.4:8080\n1.2.3.5:8080:user:pass\n1.2.3.6:1080\nsocks5://user:pass@1.2.3.7:1080'}
                  disabled={importing}
                />
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
                <button type="submit" className="btn btn-primary" disabled={importing}>
                  {importing ? '正在导入...' : '确认导入'}
                </button>
                {import_result ? (
                  <span className="row-sub">
                    导入成功 {import_result.imported} 条 / 重复跳过 {import_result.skipped} 条 / 失败 {import_result.failed.length} 条
                  </span>
                ) : null}
              </div>
            </form>

            {import_result && import_result.failed.length > 0 ? (
              <div className="import-failures">
                <div>以下条目导入失败:</div>
                {import_result.failed.map((item, idx) => (
                  <div key={`${item.line}-${idx}`} className="import-failure-item mono">
                    {item.line ? `${item.line} : ` : ''}
                    {item.error}
                  </div>
                ))}
              </div>
            ) : null}
          </section>
        ) : null}

        <section className="surface-panel panel-list-host">
          {loading && proxies.length === 0 ? (
            <div className="empty-state">正在加载家宽代理列表...</div>
          ) : proxies.length === 0 ? (
            <div className="empty-state">暂无家宽代理，请在上方批量导入。</div>
          ) : (
            <div className="table-wrap">
              <table className="data-table proxy-table">
                <thead>
                  <tr>
                    <th>代理节点</th>
                    <th>启用状态</th>
                    <th>绑定账号数</th>
                    <th>测速延迟</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {proxies.map((proxy) => (
                    <ProxyRow
                      key={proxy.id}
                      proxy={proxy}
                      now_sec={now_sec}
                      busy_id={busy_id}
                      on_test={handle_test_one}
                      on_toggle={handle_toggle}
                      on_delete={handle_delete}
                    />
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>
    </div>
  )
}
