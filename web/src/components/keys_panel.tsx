import { lazy, Suspense, useCallback, useEffect, useState, type FormEvent } from 'react'
import {
  ApiError,
  change_admin_password,
  delete_key,
  list_keys,
  toggle_key
} from '../api_client'
import type { ApiKeyItem, StaticKeyInfo } from '../types'
import { ApiKeyRow } from './api_key_row'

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
  const [feedback, set_feedback] = useState<{ kind: 'error' | 'success'; text: string } | null>(null)

  const [current_password, set_current_password] = useState('')
  const [new_password, set_new_password] = useState('')
  const [confirm_password, set_confirm_password] = useState('')
  const [pwd_submitting, set_pwd_submitting] = useState(false)
  const [pwd_feedback, set_pwd_feedback] = useState<{ kind: 'error' | 'success'; text: string } | null>(
    null
  )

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
      set_feedback(null)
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
      set_feedback(null)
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
    set_pwd_feedback(null)
    if (new_password.length < 8) {
      set_pwd_feedback({ kind: 'error', text: '新密码长度不能少于 8 位' })
      return
    }
    if (new_password !== confirm_password) {
      set_pwd_feedback({ kind: 'error', text: '两次输入的新密码不一致' })
      return
    }
    set_pwd_submitting(true)
    try {
      await change_admin_password(current_password, new_password)
      set_current_password('')
      set_new_password('')
      set_confirm_password('')
      set_pwd_feedback({ kind: 'success', text: '管理员密码已更新' })
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_pwd_feedback({
        kind: 'error',
        text: err instanceof Error ? err.message : '修改密码失败'
      })
    } finally {
      set_pwd_submitting(false)
    }
  }

  return (
    <div className="main-container">
      <header className="page-header">
        <div>
          <h1 className="page-title">API 使用 Key 管理</h1>
          <p className="page-desc">
            查看静态配置文件脱敏密钥，签发并管理可动态启停的客户端访问密钥。
          </p>
        </div>
        <div className="header-actions header-actions-single">
          <button
            type="button"
            className="btn btn-primary btn-main-action"
            onClick={() => set_modal_open(true)}
          >
            新建 API Key
          </button>
        </div>
      </header>

      {feedback ? (
        <div className={feedback.kind === 'error' ? 'banner banner-error' : 'banner banner-success'}>
          {feedback.text}
        </div>
      ) : null}

      <div className="section-stack">
        <section className="surface-panel panel-section">
          <h2 className="section-title">静态配置密钥</h2>
          <p className="section-desc">
            来自 config.json 的 api_keys 配置项，仅做只读脱敏展示，如需变更请修改配置文件并重启服务。
          </p>
          {static_keys.length === 0 ? (
            <div className="row-sub">未检测到 config.json 静态密钥，当前仅通过动态密钥鉴权。</div>
          ) : (
            <div className="tag-list">
              {static_keys.map((item, idx) => (
                <span key={`${item.prefix}-${idx}`} className="tag-item">
                  {item.prefix}
                </span>
              ))}
            </div>
          )}
        </section>

        <section className="surface-panel panel-list-host">
          <div className="panel-header">
            <h2 className="section-title" style={{ margin: 0 }}>
              动态签发密钥 {dynamic_keys.length}
            </h2>
          </div>

          {loading && dynamic_keys.length === 0 ? (
            <div className="empty-state">正在加载动态密钥...</div>
          ) : dynamic_keys.length === 0 ? (
            <div className="empty-state">暂无动态密钥，点击右上角新建 API Key。</div>
          ) : (
            <div className="table-wrap">
              <table className="data-table key-table">
                <thead>
                  <tr>
                    <th>名称与前缀</th>
                    <th>状态</th>
                    <th>使用计数</th>
                    <th>创建时间</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {dynamic_keys.map((item) => (
                    <ApiKeyRow
                      key={item.id}
                      item={item}
                      busy_id={busy_id}
                      on_toggle={handle_toggle}
                      on_delete={handle_delete}
                    />
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>

        <section className="surface-panel panel-section">
          <h2 className="section-title">修改管理员密码</h2>
          <p className="section-desc">更新当前控制台管理员登录密码，新密码长度不少于 8 位。</p>

          {pwd_feedback ? (
            <div
              className={
                pwd_feedback.kind === 'error' ? 'banner banner-error' : 'banner banner-success'
              }
            >
              {pwd_feedback.text}
            </div>
          ) : null}

          <form onSubmit={handle_change_password} style={{ maxWidth: 400 }}>
            <div className="form-field">
              <label className="form-label" htmlFor="pwd-current">
                当前密码
              </label>
              <input
                id="pwd-current"
                className="input"
                type="password"
                autoComplete="current-password"
                value={current_password}
                onChange={(e) => set_current_password(e.target.value)}
                required
              />
            </div>

            <div className="form-field">
              <label className="form-label" htmlFor="pwd-new">
                新密码
              </label>
              <input
                id="pwd-new"
                className="input"
                type="password"
                autoComplete="new-password"
                value={new_password}
                onChange={(e) => set_new_password(e.target.value)}
                placeholder="至少 8 位字符"
                required
              />
            </div>

            <div className="form-field">
              <label className="form-label" htmlFor="pwd-confirm">
                确认新密码
              </label>
              <input
                id="pwd-confirm"
                className="input"
                type="password"
                autoComplete="new-password"
                value={confirm_password}
                onChange={(e) => set_confirm_password(e.target.value)}
                required
              />
            </div>

            <button type="submit" className="btn btn-primary" disabled={pwd_submitting}>
              {pwd_submitting ? '正在更新...' : '更新管理员密码'}
            </button>
          </form>
        </section>
      </div>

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
