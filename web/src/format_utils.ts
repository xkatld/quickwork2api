import type { AccountItem } from './types'

const EXPIRING_THRESHOLD_SECONDS = 900

export const PROVIDER_LABELS: Record<string, string> = {
  social: '个人社交账号',
  enterprise: '企业 SSO',
  gateway: '企业网关',
  social_gateway: '社交网关'
}

export const STAGE_LABELS: Record<string, string> = {
  prod: '生产环境',
  beta: '测试环境',
  integ: '集成环境',
  dev: '开发环境'
}

export function format_provider_label(provider?: string): string {
  const key = (provider ?? '').trim()
  if (!key) {
    return '未知来源'
  }
  return PROVIDER_LABELS[key] ?? key
}

export function format_stage_label(stage?: string): string {
  const key = (stage ?? '').trim() || 'prod'
  return STAGE_LABELS[key] ?? key
}

export function format_region_label(region?: string): string {
  const value = (region ?? '').trim()
  return value || '默认区域'
}

export type AccountHealthState = 'healthy' | 'expiring' | 'expired' | 'disabled'

export function derive_account_state(account: AccountItem, now_sec: number): AccountHealthState {
  if (account.disabled) {
    return 'disabled'
  }
  if (account.expires_at > 0 && account.expires_at <= now_sec) {
    return 'expired'
  }
  if (account.expires_at > 0 && account.expires_at - now_sec <= EXPIRING_THRESHOLD_SECONDS) {
    return 'expiring'
  }
  return 'healthy'
}

export function format_timestamp(unix_sec: number): string {
  if (!unix_sec || unix_sec <= 0) {
    return '-'
  }
  const date = new Date(unix_sec * 1000)
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  const hour = String(date.getHours()).padStart(2, '0')
  const minute = String(date.getMinutes()).padStart(2, '0')
  return `${month}-${day} ${hour}:${minute}`
}

export function format_expiry_remaining(expires_at: number, now_sec: number): string {
  if (!expires_at || expires_at <= 0) {
    return '未设置'
  }
  const diff = expires_at - now_sec
  if (diff <= 0) {
    return '已过期'
  }
  if (diff < 60) {
    return `${diff} 秒后`
  }
  if (diff < 3600) {
    return `${Math.floor(diff / 60)} 分钟后`
  }
  const hours = Math.floor(diff / 3600)
  const mins = Math.floor((diff % 3600) / 60)
  return `${hours} 小时 ${mins} 分`
}

export function format_proxy_latency(
  latency_ms: number,
  last_tested_at?: number,
  last_error?: string
): string {
  if (last_error && latency_ms <= 0) {
    return '测速失败'
  }
  if (latency_ms > 0) {
    return `${latency_ms} ms`
  }
  if (!last_tested_at || last_tested_at <= 0) {
    return '未测速'
  }
  return '0 ms'
}

export function format_relative_time(unix_sec: number, now_sec: number): string {
  if (!unix_sec || unix_sec <= 0) {
    return '从未'
  }
  const diff = now_sec - unix_sec
  if (diff < 60) {
    return '刚刚'
  }
  if (diff < 3600) {
    return `${Math.floor(diff / 60)} 分钟前`
  }
  if (diff < 86400) {
    return `${Math.floor(diff / 3600)} 小时前`
  }
  return format_timestamp(unix_sec)
}

export async function copy_text(value: string): Promise<boolean> {
  if (!value) {
    return false
  }
  if (navigator.clipboard && navigator.clipboard.writeText) {
    try {
      await navigator.clipboard.writeText(value)
      return true
    } catch {
      return fallback_copy(value)
    }
  }
  return fallback_copy(value)
}

function fallback_copy(value: string): boolean {
  const textarea = document.createElement('textarea')
  textarea.value = value
  textarea.style.position = 'fixed'
  textarea.style.opacity = '0'
  document.body.appendChild(textarea)
  textarea.select()
  let ok = false
  try {
    ok = document.execCommand('copy')
  } catch {
    ok = false
  }
  document.body.removeChild(textarea)
  return ok
}
