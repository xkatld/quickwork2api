import { useState } from 'react'
import { Check, ChevronsUpDown, RefreshCw } from 'lucide-react'
import {
  format_expiry_remaining, format_provider_label, format_region_label, format_stage_label,
  format_timestamp, type AccountHealthState,
} from '../format_utils'
import type { AccountItem, ProxyItem } from '../types'
import { QuickAction, RowActions, StatusBadge, Usage, type RowHandlers } from './data_table/controls'
import type { Field } from './data_table/data_table'
import { Button } from './ui/button'
import { Command, CommandEmpty, CommandInput, CommandItem, CommandList } from './ui/command'
import { Popover, PopoverContent, PopoverTrigger } from './ui/popover'

const HEALTH = {
  healthy: { label: '可用', tone: 'ok' },
  expiring: { label: '即将过期', tone: 'warn' },
  expired: { label: '已过期', tone: 'error' },
  disabled: { label: '已禁用', tone: 'muted' },
} as const

export type AccountEntry = AccountItem & { state: AccountHealthState }

export function account_name(item: AccountItem) {
  return item.email || item.display_name || `账号 #${item.id}`
}

function proxy_name(item: ProxyItem) {
  return item.name || item.masked_url || `代理 #${item.id}`
}

interface AccountFields {
  providers: string[]
  proxies: ProxyItem[]
  proxy_map: Map<number, ProxyItem>
  busy: boolean
  now_sec: number
  bind: (id: number, proxy_id: number) => void
}

type ProxyPickerProps = Pick<AccountFields, 'busy' | 'proxies' | 'bind'> & { item: AccountEntry; label: string }

function ProxyPicker({ item, label, busy, proxies, bind }: ProxyPickerProps) {
  const [open, set_open] = useState(false)
  function choose(id: number) {
    set_open(false)
    if (item.proxy_id !== id) bind(item.id, id)
  }
  return (
    <Popover open={open} onOpenChange={set_open}>
      <PopoverTrigger asChild>
        <Button variant='ghost' size='sm' className='-ms-2 max-w-40 gap-1 font-normal' disabled={busy}
          aria-label={`${account_name(item)} 的代理：${label}`}>
          <span className='truncate'>{label}</span><ChevronsUpDown className='size-3.5 text-muted-foreground' />
        </Button>
      </PopoverTrigger>
      {open && (
        <PopoverContent align='start' className='w-72 max-w-[90vw] p-0'>
          <Command>
            <CommandInput placeholder='搜索代理名称或地址' />
            <CommandList>
              <CommandEmpty>无匹配代理</CommandEmpty>
              <CommandItem value='直连' onSelect={() => choose(0)}>直连{!item.proxy_id && <Check className='ms-auto' />}</CommandItem>
              {proxies.map((proxy) => (
                <CommandItem key={proxy.id} value={String(proxy.id)} keywords={[proxy_name(proxy), proxy.masked_url]}
                  disabled={!proxy.enabled} onSelect={() => choose(proxy.id)}>
                  <span className='truncate'>{proxy_name(proxy)}</span>
                  {!proxy.enabled && <span className='text-xs text-muted-foreground'>已禁用</span>}
                  {proxy.id === item.proxy_id && <Check className='ms-auto' />}
                </CommandItem>
              ))}
            </CommandList>
          </Command>
        </PopoverContent>
      )}
    </Popover>
  )
}

export function account_fields({ providers, proxies, proxy_map, busy, bind, now_sec }: AccountFields): Field<AccountEntry>[] {
  function proxy_label(item: AccountEntry) {
    if (!item.proxy_id) return '直连'
    const proxy = proxy_map.get(item.proxy_id)
    return item.proxy_label || (proxy ? proxy_name(proxy) : `代理 #${item.proxy_id}`)
  }

  return [
    {
      title: '账号',
      value: (item) => [account_name(item), item.display_name, item.provider, item.region].join(' '),
      render: (item) => (
        <div className='max-w-72 space-y-1'>
          <div className='truncate font-medium' title={account_name(item)}>{account_name(item)}</div>
          <div className='text-xs text-muted-foreground'>
            {[format_stage_label(item.build_stage), format_region_label(item.region)].join(' / ')}
          </div>
          {item.last_error && <div className='text-xs break-all whitespace-normal text-destructive'>{item.last_error}</div>}
        </div>
      ),
    },
    {
      title: '来源', value: (item) => format_provider_label(item.provider), options: providers,
    },
    {
      title: '状态', quick: true, value: (item) => HEALTH[item.state].label,
      options: Object.values(HEALTH).map(({ label }) => label),
      render: ({ state }) => <StatusBadge tone={HEALTH[state].tone}>{HEALTH[state].label}</StatusBadge>,
    },
    {
      title: '家宽代理', value: proxy_label,
      render: (item) => (
        <ProxyPicker item={item} label={proxy_label(item)} busy={busy} proxies={proxies} bind={bind} />
      ),
    },
    {
      title: '令牌有效期', value: (item) => item.expires_at,
      render: ({ expires_at }) => (
        <div className='space-y-1 tabular-nums'>
          <div>{format_expiry_remaining(expires_at, now_sec)}</div>
          {expires_at > 0 && <div className='text-xs text-muted-foreground'>{format_timestamp(expires_at)}</div>}
        </div>
      ),
    },
    { title: '调用次数', value: (item) => item.use_count, render: (item) => <Usage item={item} /> },
  ]
}

interface AccountActionsProps extends RowHandlers {
  item: AccountEntry
  on_refresh: (id: number) => void
}

export function AccountActions({ item, on_refresh, ...handlers }: AccountActionsProps) {
  return (
    <RowActions {...handlers} id={item.id} name={account_name(item)} enabled={!item.disabled}>
      <QuickAction label='刷新令牌' busy={handlers.busy} run={() => on_refresh(item.id)}><RefreshCw /></QuickAction>
    </RowActions>
  )
}
