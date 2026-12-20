import { useEffect, useState, type ReactNode } from 'react'
import {
  ChevronsUpDown, KeyRound, Layers, LayoutDashboard, LogOut, Network,
  Search, SquareTerminal, Users, type LucideIcon,
} from 'lucide-react'
import type { NavTab } from '@/types'
import { getCookie } from '@/lib/cookies'
import { cn } from '@/lib/utils'
import { ThemeSwitch } from '../theme_switch'
import { Avatar, AvatarFallback } from '../ui/avatar'
import { Button } from '../ui/button'
import {
  CommandDialog, CommandEmpty, CommandInput, CommandItem, CommandList,
} from '../ui/command'
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel,
  DropdownMenuSeparator, DropdownMenuTrigger,
} from '../ui/dropdown_menu'
import {
  Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarHeader, SidebarInset,
  SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarRail, useSidebar,
} from '../ui/sidebar'
import { Header } from './header'
import { Main } from './main'

const PAGES: { id: NavTab; title: string; icon: LucideIcon; divider?: boolean }[] = [
  { id: 'overview', title: '系统概览', icon: LayoutDashboard },
  { id: 'accounts', title: '账号管理', icon: Users, divider: true },
  { id: 'proxies', title: '家宽代理', icon: Network },
  { id: 'keys', title: '密钥管理', icon: KeyRound },
  { id: 'debug', title: '接口调试', icon: SquareTerminal, divider: true },
]

interface NavigationProps {
  active: NavTab
  navigate: (page: NavTab) => void
  username: string
  logout: () => void
}

function AppSidebar({ active, navigate, username, logout }: NavigationProps) {
  const { setOpenMobile, isMobile } = useSidebar()
  return (
    <Sidebar collapsible='icon' variant='inset'>
      <SidebarHeader>
        <div className='flex h-12 items-center gap-2.5 px-2 group-data-[collapsible=icon]:px-0'>
          <span className='flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary text-primary-foreground group-data-[collapsible=icon]:size-8'>
            <Layers className='size-5' />
          </span>
          <span className='truncate font-semibold tracking-tight group-data-[collapsible=icon]:hidden'>QuickWork 2API</span>
        </div>
      </SidebarHeader>
      <SidebarContent>
        <SidebarGroup>
          <SidebarMenu>
            {PAGES.map(({ id, title, icon: Icon, divider }) => (
              <SidebarMenuItem key={id} className={cn(divider && 'mt-2 border-t pt-3')}>
                <SidebarMenuButton
                  isActive={active === id}
                  aria-current={active === id ? 'page' : undefined}
                  tooltip={title}
                  className='h-9 gap-3 px-3 text-muted-foreground data-[active=true]:font-semibold data-[active=true]:text-foreground'
                  onClick={() => { setOpenMobile(false); navigate(id) }}
                >
                  <Icon /><span>{title}</span>
                </SidebarMenuButton>
              </SidebarMenuItem>
            ))}
          </SidebarMenu>
        </SidebarGroup>
      </SidebarContent>
      <SidebarFooter>
        <SidebarMenu>
          <SidebarMenuItem>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <SidebarMenuButton size='lg' aria-label='管理员菜单'>
                  <Avatar className='size-8 rounded-lg'>
                    <AvatarFallback className='rounded-lg'>{username.slice(0, 1).toUpperCase()}</AvatarFallback>
                  </Avatar>
                  <span className='truncate font-medium'>{username}</span>
                  <ChevronsUpDown className='ms-auto' />
                </SidebarMenuButton>
              </DropdownMenuTrigger>
              <DropdownMenuContent side={isMobile ? 'top' : 'right'} align='end' className='w-52'>
                <DropdownMenuLabel className='truncate'>{username}</DropdownMenuLabel>
                <DropdownMenuSeparator />
                <DropdownMenuItem onSelect={logout}><LogOut />退出登录</DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  )
}

function PageSearch({ navigate }: Pick<NavigationProps, 'navigate'>) {
  const [open, set_open] = useState(false)
  useEffect(() => {
    function on_keydown(event: KeyboardEvent) {
      if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== 'k') return
      if (!open && document.querySelector('[role="dialog"], [role="alertdialog"]')) return
      event.preventDefault()
      set_open(!open)
    }
    window.addEventListener('keydown', on_keydown)
    return () => window.removeEventListener('keydown', on_keydown)
  }, [open])

  return (
    <>
      <Button variant='outline' aria-label='搜索页面' className='ms-auto h-8 w-8 justify-start px-2! text-muted-foreground sm:w-56' onClick={() => set_open(true)}>
        <Search /><span className='hidden sm:inline'>搜索页面</span>
        <kbd className='ms-auto hidden rounded border bg-muted px-1.5 text-xs sm:inline'>Ctrl K</kbd>
      </Button>
      <CommandDialog open={open} onOpenChange={set_open}>
        <CommandInput placeholder='搜索页面' />
        <CommandList>
          <CommandEmpty>无匹配页面</CommandEmpty>
          {PAGES.map(({ id, title, icon: Icon }) => (
            <CommandItem key={id} value={title} keywords={[id]} onSelect={() => { set_open(false); navigate(id) }}>
              <Icon />{title}
            </CommandItem>
          ))}
        </CommandList>
      </CommandDialog>
    </>
  )
}

export function AdminLayout({ children, ...navigation }: NavigationProps & { children: ReactNode }) {
  return (
    <SidebarProvider defaultOpen={getCookie('sidebar_state') !== 'false'}>
      <AppSidebar {...navigation} />
      <SidebarInset className='@container/content min-w-0 md:peer-data-[variant=inset]:shadow-none'>
        <Header fixed className='border-b bg-background'>
          <span className='truncate text-sm font-medium'>{PAGES.find(({ id }) => id === navigation.active)?.title}</span>
          <PageSearch navigate={navigation.navigate} />
          <ThemeSwitch />
        </Header>
        <Main fluid className='mx-auto w-full max-w-[96rem] min-w-0 sm:px-6 lg:px-8'>{children}</Main>
      </SidebarInset>
    </SidebarProvider>
  )
}
