import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, start_oauth, submit_oauth } from '../api_client'
import { PROVIDER_LABELS, STAGE_LABELS, copy_text } from '../format_utils'
import type { ProxyItem } from '../types'

interface OAuthWizardDrawerProps {
  proxies?: ProxyItem[]
  on_close: () => void
  on_completed: () => void
  on_unauthorized: () => void
}

function normalize_oauth_hint(message: string | undefined, fallback: string): string {
  const trimmed = (message ?? '').trim()
  if (!trimmed) {
    return fallback
  }
  if (/[\u4e00-\u9fa5]/.test(trimmed)) {
    return trimmed
  }
  return fallback
}

export function OAuthWizardDrawer({
  proxies = [],
  on_close,
  on_completed,
  on_unauthorized
}: OAuthWizardDrawerProps) {
  const [provider, set_provider] = useState('social')
  const [stage, set_stage] = useState('prod')
  const [region, set_region] = useState('')
  const [proxy_id, set_proxy_id] = useState(0)
  const [flow_id, set_flow_id] = useState('')
  const [discovery_url, set_discovery_url] = useState('')
  const [redirect_uri, set_redirect_uri] = useState('')
  const [callback_url, set_callback_url] = useState('')
  const [step_hint, set_step_hint] = useState('')
  const [copied, set_copied] = useState(false)
  const [loading, set_loading] = useState(false)
  const [error_msg, set_error_msg] = useState('')

  async function handle_start(event: FormEvent) {
    event.preventDefault()
    set_error_msg('')
    set_loading(true)
    try {
      const res = await start_oauth({
        provider,
        stage,
        region: region.trim() || undefined,
        proxy_id: proxy_id > 0 ? proxy_id : undefined
      })
      set_flow_id(res.flow_id)
      set_discovery_url(res.discovery_url)
      set_redirect_uri(res.redirect_uri ?? '')
      set_callback_url('')
      set_copied(false)
      const base_hint = normalize_oauth_hint(
        res.message,
        '第 2 步：请在浏览器打开下方授权链接并完成登录，然后将地址栏中的回调 URL 完整粘贴回来。'
      )
      set_step_hint(res.redirect_uri ? `${base_hint} 预期回调地址: ${res.redirect_uri}` : base_hint)
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_error_msg(err instanceof Error ? err.message : '生成授权链接失败')
    } finally {
      set_loading(false)
    }
  }

  async function handle_submit_callback(event: FormEvent) {
    event.preventDefault()
    if (!callback_url.trim()) {
      set_error_msg('请粘贴回调 URL')
      return
    }
    set_error_msg('')
    set_loading(true)
    try {
      const res = await submit_oauth({
        flow_id,
        callback_url: callback_url.trim()
      })
      if (res.status === 'need_authorize') {
        if (res.discovery_url) {
          set_discovery_url(res.discovery_url)
        }
        const next_redirect_uri = res.redirect_uri ?? redirect_uri
        if (res.redirect_uri) {
          set_redirect_uri(res.redirect_uri)
        }
        set_callback_url('')
        set_copied(false)
        const base_hint = normalize_oauth_hint(
          res.message,
          '第 2 步二段授权：检测到二段授权步骤，请打开更新后的授权链接完成授权，再粘贴最终回调 URL。'
        )
        set_step_hint(
          next_redirect_uri ? `${base_hint} 预期回调地址: ${next_redirect_uri}` : base_hint
        )
        return
      }
      if (res.status === 'completed') {
        on_completed()
        return
      }
      set_step_hint(res.message || `当前状态: ${res.status}`)
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_error_msg(err instanceof Error ? err.message : '提交回调 URL 失败')
    } finally {
      set_loading(false)
    }
  }

  async function handle_copy_url() {
    const ok = await copy_text(discovery_url)
    set_copied(ok)
  }

  useEffect(() => {
    function handle_keydown(event: KeyboardEvent) {
      if (event.key === 'Escape' && !loading) {
        on_close()
      }
    }
    window.addEventListener('keydown', handle_keydown)
    return () => window.removeEventListener('keydown', handle_keydown)
  }, [loading, on_close])

  return (
    <div
      className="drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="OAuth 新增账号向导"
      onClick={() => {
        if (!loading) {
          on_close()
        }
      }}
    >
      <div className="drawer-panel" onClick={(e) => e.stopPropagation()}>
        <div className="sheet-handle" aria-hidden="true" />
        <div className="panel-header">
          <h2 className="panel-title">OAuth 新增账号向导</h2>
          <button type="button" className="btn btn-sm" onClick={on_close} disabled={loading}>
            关闭
          </button>
        </div>

        <div className="panel-body">
          {error_msg ? <div className="banner banner-error">{error_msg}</div> : null}
          {step_hint ? <div className="banner banner-info">{step_hint}</div> : null}

          <form onSubmit={handle_start}>
            <div className="form-field">
              <div className="form-hint" style={{ marginBottom: 10 }}>
                第 1 步：选择账号类型与环境阶段，生成授权链接。
              </div>
              <label className="form-label" htmlFor="oauth-provider">
                账号类型
              </label>
              <select
                id="oauth-provider"
                className="select"
                value={provider}
                onChange={(e) => set_provider(e.target.value)}
                disabled={loading}
              >
                {Object.entries(PROVIDER_LABELS).map(([value, label]) => (
                  <option key={value} value={value}>
                    {label}
                  </option>
                ))}
              </select>
            </div>

            <div className="form-field">
              <label className="form-label" htmlFor="oauth-stage">
                环境阶段
              </label>
              <select
                id="oauth-stage"
                className="select"
                value={stage}
                onChange={(e) => set_stage(e.target.value)}
                disabled={loading}
              >
                {Object.entries(STAGE_LABELS).map(([value, label]) => (
                  <option key={value} value={value}>
                    {label}
                  </option>
                ))}
              </select>
            </div>

            <div className="form-field">
              <label className="form-label" htmlFor="oauth-region">
                区域前缀 可选
              </label>
              <input
                id="oauth-region"
                className="input mono"
                type="text"
                value={region}
                onChange={(e) => set_region(e.target.value)}
                placeholder="例如 us-east-1"
                disabled={loading}
              />
              <div className="form-hint">个人社交账号无需填写区域前缀，留空即可。</div>
            </div>

            <div className="form-field">
              <label className="form-label" htmlFor="oauth-proxy">
                绑定家宽代理
              </label>
              <select
                id="oauth-proxy"
                className="select"
                value={proxy_id}
                onChange={(e) => set_proxy_id(Number(e.target.value))}
                disabled={loading}
              >
                <option value={0}>直连不使用代理</option>
                {proxies
                  .filter((item) => item.enabled)
                  .map((item) => (
                    <option key={item.id} value={item.id}>
                      {item.name || item.masked_url || `代理 #${item.id}`}
                    </option>
                  ))}
              </select>
              <div className="form-hint">可为新账号预设住宅出口代理，未选择时使用服务直连。</div>
            </div>

            <button type="submit" className="btn btn-primary" disabled={loading}>
              {loading && !flow_id ? '正在生成...' : flow_id ? '重新生成授权链接' : '生成授权链接'}
            </button>
          </form>

          {discovery_url ? (
            <div style={{ marginTop: 22, paddingTop: 18, borderTop: '1px solid var(--border-default)' }}>
              <div className="form-hint" style={{ marginBottom: 10 }}>
                第 2 步：复制下方授权链接在浏览器完成登录，再将跳转后的回调 URL 粘贴到输入框并提交。
              </div>
              <div className="form-field">
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 6 }}>
                  <span className="form-label" style={{ marginBottom: 0 }}>
                    授权链接
                  </span>
                  <button type="button" className="btn btn-sm" onClick={handle_copy_url}>
                    {copied ? '已复制' : '复制链接'}
                  </button>
                </div>
                <div className="code-box">{discovery_url}</div>
              </div>

              <form onSubmit={handle_submit_callback}>
                <div className="form-field">
                  <label className="form-label" htmlFor="oauth-callback-url">
                    回调 URL
                  </label>
                  <textarea
                    id="oauth-callback-url"
                    className="textarea mono"
                    rows={3}
                    value={callback_url}
                    onChange={(e) => set_callback_url(e.target.value)}
                    placeholder="粘贴浏览器跳转后的完整地址栏 URL"
                    disabled={loading}
                  />
                </div>
                <button type="submit" className="btn btn-primary" disabled={loading}>
                  {loading ? '正在提交验证...' : '提交回调 URL'}
                </button>
              </form>
            </div>
          ) : null}
        </div>
      </div>
    </div>
  )
}
