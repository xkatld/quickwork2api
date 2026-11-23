import { useEffect, useState } from 'react'
import { ApiError, get_overview } from '../api_client'
import { copy_text } from '../format_utils'
import type { OverviewData } from '../types'

interface OverviewPanelProps {
  on_unauthorized: () => void
}

export function OverviewPanel({ on_unauthorized }: OverviewPanelProps) {
  const [data, set_data] = useState<OverviewData | null>(null)
  const [loading, set_loading] = useState(true)
  const [error_msg, set_error_msg] = useState('')
  const [copied_target, set_copied_target] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    set_loading(true)
    set_error_msg('')

    get_overview(controller.signal)
      .then((res) => {
        set_data(res)
      })
      .catch((err) => {
        if (controller.signal.aborted) {
          return
        }
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_error_msg(err instanceof Error ? err.message : '加载服务概览失败')
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          set_loading(false)
        }
      })

    return () => controller.abort()
  }, [on_unauthorized])

  async function handle_copy(tag: string, content: string) {
    const ok = await copy_text(content)
    if (ok) {
      set_copied_target(tag)
    }
  }

  if (loading && !data) {
    return (
      <div className="main-container">
        <div className="surface-panel empty-state">正在加载服务概览...</div>
      </div>
    )
  }

  if (error_msg && !data) {
    return (
      <div className="main-container">
        <div className="banner banner-error">{error_msg}</div>
      </div>
    )
  }

  if (!data) {
    return null
  }

  const example_model = data.default_model || data.models[0] || 'smart'
  const curl_snippet = [
    `curl ${data.base_url}/chat/completions \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -H "Authorization: Bearer YOUR_API_KEY" \\`,
    `  -d '{"model":"${example_model}","messages":[{"role":"user","content":"hello"}],"stream":true}'`
  ].join('\n')

  const python_snippet = [
    `from openai import OpenAI`,
    ``,
    `client = OpenAI(`,
    `    base_url="${data.base_url}",`,
    `    api_key="YOUR_API_KEY",`,
    `)`,
    `resp = client.chat.completions.create(`,
    `    model="${example_model}",`,
    `    messages=[{"role": "user", "content": "hello"}],`,
    `)`,
    `print(resp.choices[0].message.content)`
  ].join('\n')

  return (
    <div className="main-container">
      <header className="page-header">
        <div>
          <h1 className="page-title">服务概览</h1>
          <p className="page-desc">
            当前代理服务运行时参数、开放模型清单与 OpenAI 兼容接入示例。
          </p>
        </div>
      </header>

      <div className="section-stack">
        <section className="surface-panel panel-section">
          <h2 className="section-title">服务与代理隔离</h2>
          <p className="section-desc">以下运行参数只读来自当前服务配置，修改请编辑 config.json。</p>

          <div className="kv-grid">
            <div className="kv-item">
              <div className="kv-label">监听地址</div>
              <div className="kv-value mono">{data.addr}</div>
            </div>
            <div className="kv-item">
              <div className="kv-label">服务端口</div>
              <div className="kv-value mono">{data.port}</div>
            </div>
            <div className="kv-item">
              <div className="kv-label">默认模型</div>
              <div className="kv-value mono">{data.default_model || '-'}</div>
            </div>
            <div className="kv-item">
              <div className="kv-label">请求超时</div>
              <div className="kv-value mono">{data.request_timeout || '-'}</div>
            </div>
            <div className="kv-item">
              <div className="kv-label">最大重试次数</div>
              <div className="kv-value mono">{data.max_attempts || 1}</div>
            </div>
            <div className="kv-item">
              <div className="kv-label">严格家宽隔离</div>
              <div className="kv-value">
                <span className={data.proxy_strict_isolation ? 'status-badge badge-healthy' : 'status-badge badge-disabled'}>
                  <span className="status-dot" />
                  {data.proxy_strict_isolation ? '已开启' : '未开启'}
                </span>
              </div>
            </div>
          </div>
        </section>

        <section className="surface-panel panel-section">
          <h2 className="section-title">自动续期与会话策略</h2>
          <p className="section-desc">控制 OAuth 令牌后台保活频率与多轮会话粘性策略。</p>

          <div className="kv-grid">
            <div className="kv-item">
              <div className="kv-label">后台自动续期</div>
              <div className="kv-value">
                <span className={data.auto_refresh_enabled ? 'status-badge badge-healthy' : 'status-badge badge-disabled'}>
                  <span className="status-dot" />
                  {data.auto_refresh_enabled ? '已开启' : '未开启'}
                </span>
              </div>
            </div>
            <div className="kv-item">
              <div className="kv-label">续期巡检间隔</div>
              <div className="kv-value mono">{data.auto_refresh_interval || '-'}</div>
            </div>
            <div className="kv-item">
              <div className="kv-label">提前刷新窗口</div>
              <div className="kv-value mono">{data.refresh_before || '-'}</div>
            </div>
            <div className="kv-item">
              <div className="kv-label">会话复用</div>
              <div className="kv-value">
                <span className={data.session_reuse ? 'status-badge badge-healthy' : 'status-badge badge-disabled'}>
                  <span className="status-dot" />
                  {data.session_reuse ? '已开启' : '未开启'}
                </span>
              </div>
            </div>
            <div className="kv-item">
              <div className="kv-label">会话 TTL</div>
              <div className="kv-value mono">{data.session_ttl || '-'}</div>
            </div>
            <div className="kv-item">
              <div className="kv-label">保留历史会话</div>
              <div className="kv-value">{data.keep_sessions ? '是' : '否'}</div>
            </div>
            <div className="kv-item">
              <div className="kv-label">收尾等待时长</div>
              <div className="kv-value mono">{data.complete_grace || '-'}</div>
            </div>
          </div>
        </section>

        <section className="surface-panel panel-section">
          <h2 className="section-title">可用模型列表</h2>
          <p className="section-desc">翡翠青边框标记为默认回退模型。</p>
          {data.models.length === 0 ? (
            <div className="row-sub">未配置显式模型列表。</div>
          ) : (
            <div className="tag-list">
              {data.models.map((model) => (
                <span
                  key={model}
                  className={
                    model === data.default_model ? 'tag-item tag-item-default' : 'tag-item'
                  }
                >
                  {model}
                </span>
              ))}
            </div>
          )}
        </section>

        <section className="surface-panel panel-section">
          <div className="section-head-row" style={{ marginBottom: 10 }}>
            <h2 className="section-title" style={{ margin: 0 }}>
              cURL 调用示例
            </h2>
            <button
              type="button"
              className="btn btn-sm"
              onClick={() => handle_copy('curl', curl_snippet)}
            >
              {copied_target === 'curl' ? '已复制' : '复制命令'}
            </button>
          </div>
          <pre className="code-box" style={{ margin: 0 }}>
            {curl_snippet}
          </pre>
        </section>

        <section className="surface-panel panel-section">
          <div className="section-head-row" style={{ marginBottom: 10 }}>
            <h2 className="section-title" style={{ margin: 0 }}>
              Python OpenAI SDK 示例
            </h2>
            <button
              type="button"
              className="btn btn-sm"
              onClick={() => handle_copy('python', python_snippet)}
            >
              {copied_target === 'python' ? '已复制' : '复制代码'}
            </button>
          </div>
          <pre className="code-box" style={{ margin: 0 }}>
            {python_snippet}
          </pre>
        </section>
      </div>
    </div>
  )
}
