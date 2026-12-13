import { lazy, Suspense, useCallback, useEffect, useState } from 'react'
import { SquareTerminal } from 'lucide-react'
import { get_auth_status, logout_admin } from './api_client'
import { AccountsPanel } from './components/accounts_panel'
import { LoginView } from './components/login_view'
import {
  AccountsIcon,
  BrandLogoIcon,
  KeysIcon,
  LogoutIcon,
  OverviewIcon,
  ProxiesIcon
} from './components/nav_icons'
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
const DebugPanel = lazy(() =>
  import('./components/debug_panel').then((m) => ({ default: m.DebugPanel }))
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
          <div className="login-brand">
            <BrandLogoIcon size={28} />
            <span className="login-brand-name">QuickWork 2API</span>
          </div>
          <h1 className="page-title">服务连接失败</h1>
          <p className="page-desc" style={{ marginBottom: 16 }}>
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
        <div className="side-nav-top">
          <div className="brand-block">
            <div className="brand-row">
              <BrandLogoIcon size={24} />
              <div>
                <div className="brand-title">QuickWork 2API</div>
                <div className="brand-subtitle">
                  {auth.username ? `管理员 ${auth.username}` : '管理控制台'}
                </div>
              </div>
            </div>
          </div>

          <nav className="nav-list" aria-label="主导航">
            <button
              type="button"
              aria-current={active_tab === 'accounts' ? 'page' : undefined}
              className={active_tab === 'accounts' ? 'nav-item nav-item-active' : 'nav-item'}
              onClick={() => set_active_tab('accounts')}
            >
              <AccountsIcon className="nav-icon" size={17} />
              <span>多账号台账</span>
            </button>
            <button
              type="button"
              aria-current={active_tab === 'proxies' ? 'page' : undefined}
              className={active_tab === 'proxies' ? 'nav-item nav-item-active' : 'nav-item'}
              onClick={() => set_active_tab('proxies')}
            >
              <ProxiesIcon className="nav-icon" size={17} />
              <span>家宽代理</span>
            </button>
            <button
              type="button"
              aria-current={active_tab === 'keys' ? 'page' : undefined}
              className={active_tab === 'keys' ? 'nav-item nav-item-active' : 'nav-item'}
              onClick={() => set_active_tab('keys')}
            >
              <KeysIcon className="nav-icon" size={17} />
              <span>API Key 管理</span>
            </button>
            <button
              type="button"
              aria-current={active_tab === 'overview' ? 'page' : undefined}
              className={active_tab === 'overview' ? 'nav-item nav-item-active' : 'nav-item'}
              onClick={() => set_active_tab('overview')}
            >
              <OverviewIcon className="nav-icon" size={17} />
              <span>服务概览</span>
            </button>
            <button
              type="button"
              aria-current={active_tab === 'debug' ? 'page' : undefined}
              className={active_tab === 'debug' ? 'nav-item nav-item-active' : 'nav-item'}
              onClick={() => set_active_tab('debug')}
            >
              <SquareTerminal className="nav-icon" size={17} />
              <span>调试测试</span>
            </button>
          </nav>
        </div>

        <div className="nav-footer">
          <button type="button" className="rail-logout-btn" onClick={handle_logout}>
            <LogoutIcon size={16} />
            <span>退出登录</span>
          </button>
        </div>
      </aside>

      <header className="mobile-topbar">
        <div className="mobile-topbar-brand">
          <BrandLogoIcon size={22} />
          <span className="mobile-topbar-title">QuickWork 2API</span>
        </div>
        <button type="button" className="mobile-logout-btn" onClick={handle_logout}>
          <LogoutIcon size={15} />
          <span>退出</span>
        </button>
      </header>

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
        ) : active_tab === 'debug' ? (
          <Suspense fallback={<div className="empty-state">正在加载调试测试...</div>}>
            <DebugPanel on_unauthorized={handle_unauthorized} />
          </Suspense>
        ) : (
          <Suspense fallback={<div className="empty-state">正在加载服务概览...</div>}>
            <OverviewPanel on_unauthorized={handle_unauthorized} />
          </Suspense>
        )}
      </main>

      <nav className="mobile-dock" aria-label="移动端主导航">
        <button
          type="button"
          aria-current={active_tab === 'accounts' ? 'page' : undefined}
          className={active_tab === 'accounts' ? 'dock-item dock-item-active' : 'dock-item'}
          onClick={() => set_active_tab('accounts')}
        >
          <AccountsIcon size={20} />
          <span>账号</span>
        </button>
        <button
          type="button"
          aria-current={active_tab === 'proxies' ? 'page' : undefined}
          className={active_tab === 'proxies' ? 'dock-item dock-item-active' : 'dock-item'}
          onClick={() => set_active_tab('proxies')}
        >
          <ProxiesIcon size={20} />
          <span>代理</span>
        </button>
        <button
          type="button"
          aria-current={active_tab === 'keys' ? 'page' : undefined}
          className={active_tab === 'keys' ? 'dock-item dock-item-active' : 'dock-item'}
          onClick={() => set_active_tab('keys')}
        >
          <KeysIcon size={20} />
          <span>密钥</span>
        </button>
        <button
          type="button"
          aria-current={active_tab === 'overview' ? 'page' : undefined}
          className={active_tab === 'overview' ? 'dock-item dock-item-active' : 'dock-item'}
          onClick={() => set_active_tab('overview')}
        >
          <OverviewIcon size={20} />
          <span>概览</span>
        </button>
        <button
          type="button"
          aria-label="调试测试"
          aria-current={active_tab === 'debug' ? 'page' : undefined}
          className={active_tab === 'debug' ? 'dock-item dock-item-active' : 'dock-item'}
          onClick={() => set_active_tab('debug')}
        >
          <SquareTerminal size={20} />
          <span>调试</span>
        </button>
      </nav>
    </div>
  )
}
