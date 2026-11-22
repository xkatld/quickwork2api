import { lazy, Suspense, useCallback, useEffect, useState } from 'react'
import { get_auth_status, logout_admin } from './api_client'
import { AccountsPanel } from './components/accounts_panel'
import { LoginView } from './components/login_view'
import type { AuthStatus, NavTab } from './types'

const ProxiesPanel = lazy(() =>
  import('./components/proxies_panel').then((m) => ({ default: m.ProxiesPanel }))
)
const KeysPanel = lazy(() =>
  import('./components/keys_panel').then((m) => ({ default: m.KeysPanel }))
)
const OverviewPanel = lazy(() =>
  import('./components/overview_panel').then((m) => ({ default: m.OverviewPanel }))
)

export function App() {
  const [auth, set_auth] = useState<AuthStatus | null>(null)
  const [boot_error, set_boot_error] = useState('')
  const [active_tab, set_active_tab] = useState<NavTab>('accounts')

  const fetch_auth = useCallback(async (signal?: AbortSignal) => {
    set_boot_error('')
    try {
      const status = await get_auth_status(signal)
      set_auth(status)
    } catch (err) {
      if (signal?.aborted) {
        return
      }
      set_boot_error(err instanceof Error ? err.message : '无法连接管理接口')
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void fetch_auth(controller.signal)
    return () => controller.abort()
  }, [fetch_auth])

  const handle_unauthorized = useCallback(() => {
    set_auth((prev) =>
      prev ? { ...prev, authenticated: false } : { initialized: true, authenticated: false }
    )
  }, [])

  async function handle_logout() {
    try {
      await logout_admin()
    } finally {
      set_auth((prev) =>
        prev ? { ...prev, authenticated: false } : { initialized: true, authenticated: false }
      )
    }
  }

  if (boot_error) {
    return (
      <main className="login-stage">
        <section className="login-card">
          <h1 className="page-title">服务连接失败</h1>
          <p className="page-desc" style={{ marginBottom: 14 }}>
            {boot_error}
          </p>
          <button type="button" className="btn btn-primary" onClick={() => void fetch_auth()}>
            重试连接
          </button>
        </section>
      </main>
    )
  }

  if (!auth) {
    return (
      <main className="login-stage">
        <div className="empty-state">正在检查控制台状态...</div>
      </main>
    )
  }

  if (!auth.authenticated) {
    return (
      <LoginView
        initialized={auth.initialized}
        on_authenticated={() => void fetch_auth()}
      />
    )
  }

  return (
    <div className="console-shell">
      <aside className="side-nav">
        <div>
          <div className="brand-block">
            <div className="brand-title">QuickWork 2API</div>
            <div className="brand-subtitle">
              {auth.username ? `管理员 ${auth.username}` : '管理控制台'}
            </div>
          </div>

          <nav className="nav-list" aria-label="主导航">
            <button
              type="button"
              className={active_tab === 'accounts' ? 'nav-item nav-item-active' : 'nav-item'}
              onClick={() => set_active_tab('accounts')}
            >
              多账号台账
            </button>
            <button
              type="button"
              className={active_tab === 'proxies' ? 'nav-item nav-item-active' : 'nav-item'}
              onClick={() => set_active_tab('proxies')}
            >
              家宽代理
            </button>
            <button
              type="button"
              className={active_tab === 'keys' ? 'nav-item nav-item-active' : 'nav-item'}
              onClick={() => set_active_tab('keys')}
            >
              API Key 管理
            </button>
            <button
              type="button"
              className={active_tab === 'overview' ? 'nav-item nav-item-active' : 'nav-item'}
              onClick={() => set_active_tab('overview')}
            >
              服务概览
            </button>
          </nav>
        </div>

        <div className="nav-footer">
          <button type="button" className="btn btn-sm" style={{ width: '100%' }} onClick={handle_logout}>
            退出登录
          </button>
        </div>
      </aside>

      <main className="main-stage">
        {active_tab === 'accounts' ? (
          <AccountsPanel on_unauthorized={handle_unauthorized} />
        ) : active_tab === 'proxies' ? (
          <Suspense fallback={<div className="empty-state">正在加载家宽代理...</div>}>
            <ProxiesPanel on_unauthorized={handle_unauthorized} />
          </Suspense>
        ) : active_tab === 'keys' ? (
          <Suspense fallback={<div className="empty-state">正在加载密钥管理...</div>}>
            <KeysPanel on_unauthorized={handle_unauthorized} />
          </Suspense>
        ) : (
          <Suspense fallback={<div className="empty-state">正在加载服务概览...</div>}>
            <OverviewPanel on_unauthorized={handle_unauthorized} />
          </Suspense>
        )}
      </main>
    </div>
  )
}
