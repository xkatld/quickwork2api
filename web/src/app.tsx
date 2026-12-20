import { lazy, Suspense, useCallback, useEffect, useState } from 'react'
import { LoaderCircle } from 'lucide-react'
import { toast } from 'sonner'
import { get_auth_status, logout_admin } from './api_client'
import { AccountsPanel } from './components/accounts_panel'
import { LoginView } from './components/login_view'
import { AdminLayout } from './components/layout/admin_layout'
import { Button } from './components/ui/button'
import { Skeleton } from './components/ui/skeleton'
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

const PANELS = {
  accounts: AccountsPanel,
  proxies: ProxiesPanel,
  overview: OverviewPanel,
  keys: KeysPanel,
  debug: DebugPanel,
}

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
      handle_unauthorized()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : '退出失败')
    }
  }

  if (boot_error) {
    return (
      <main role='alert' className='grid min-h-svh place-content-center justify-items-center gap-4 px-6'>
        <h1 className='text-xl font-semibold'>连接失败</h1>
        <p className='max-w-md text-sm text-muted-foreground'>{boot_error}</p>
        <Button onClick={() => void fetch_auth()}>重试</Button>
      </main>
    )
  }
  if (!auth) {
    return (
      <main className='grid min-h-svh place-items-center' aria-label='加载中'>
        <LoaderCircle className='animate-spin text-muted-foreground' />
      </main>
    )
  }
  if (!auth.authenticated) {
    return <LoginView initialized={auth.initialized} on_authenticated={() => void fetch_auth()} />
  }

  const Panel = PANELS[active_tab]
  return (
    <AdminLayout active={active_tab} navigate={set_active_tab} username={auth.username || '管理员'} logout={handle_logout}>
      <Suspense fallback={<Skeleton className='h-64 w-full' />}>
        <Panel on_unauthorized={handle_unauthorized} />
      </Suspense>
    </AdminLayout>
  )
}
