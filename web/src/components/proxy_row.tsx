import { Gauge } from 'lucide-react'
import { format_proxy_latency, format_relative_time } from '../format_utils'
import type { ProxyItem } from '../types'
import { QuickAction, RowActions, StatusBadge, type RowHandlers } from './data_table/controls'
import { enabled_field, type Field } from './data_table/data_table'

export function is_failed(proxy: ProxyItem) {
  return proxy.last_checked_at > 0 && proxy.last_latency_ms <= 0 && proxy.last_error.trim() !== ''
}

export function proxy_name(item: ProxyItem) {
  return item.name || `代理 #${item.id}`
}

function test_status(item: ProxyItem) {
  if (is_failed(item)) return '测速失败'
  return item.last_checked_at || item.last_latency_ms > 0 ? '已通过' : '未测速'
}

function latency_tone(item: ProxyItem) {
  if (is_failed(item) || item.last_latency_ms > 800) return 'error'
  if (item.last_latency_ms > 300) return 'warn'
  return item.last_checked_at || item.last_latency_ms > 0 ? 'ok' : 'muted'
}

export const PROXY_FIELDS: Field<ProxyItem>[] = [
  {
    title: '代理节点', value: (item) => `${proxy_name(item)} ${item.masked_url}`,
    render: (item) => (
      <div className='max-w-80 space-y-1'>
        <div className='truncate font-medium' title={proxy_name(item)}>{proxy_name(item)}</div>
        <div className='truncate font-mono text-xs text-muted-foreground' title={item.masked_url}>{item.masked_url}</div>
        {item.last_error && <div className='text-xs break-all whitespace-normal text-destructive'>{item.last_error}</div>}
      </div>
    ),
  },
  enabled_field<ProxyItem>(),
  { title: '绑定账号数', value: (item) => item.bound_count },
  {
    title: '测速结果', value: test_status, options: ['已通过', '测速失败', '未测速'],
    compare: (a, b) => a.last_latency_ms - b.last_latency_ms,
    render: (item) => (
      <StatusBadge tone={latency_tone(item)}>
        {format_proxy_latency(item.last_latency_ms, item.last_checked_at, item.last_error)}
      </StatusBadge>
    ),
  },
  {
    title: '最近测速', value: (item) => item.last_checked_at,
    render: (item) => format_relative_time(item.last_checked_at, Math.floor(Date.now() / 1000)),
  },
]

interface ProxyActionsProps extends RowHandlers {
  item: ProxyItem
  test: (id: number) => void
}

export function ProxyActions({ item, test, ...handlers }: ProxyActionsProps) {
  return (
    <RowActions {...handlers} id={item.id} name={proxy_name(item)} enabled={item.enabled}>
      <QuickAction label='测速' busy={handlers.busy} run={() => test(item.id)}><Gauge /></QuickAction>
    </RowActions>
  )
}
