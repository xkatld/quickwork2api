import { memo, useState } from 'react'
import {
  derive_account_state,
  format_expiry_remaining,
  format_provider_label,
  format_region_label,
  format_stage_label,
  format_timestamp
} from '../format_utils'
import type { AccountItem, ProxyItem } from '../types'

interface AccountRowProps {
  account: AccountItem
  proxies: ProxyItem[]
  proxy_map: Map<number, ProxyItem>
  now_sec: number
  busy_id: number | null
  on_refresh: (id: number) => void
  on_toggle: (id: number) => void
  on_delete: (id: number) => void
  on_bind_proxy: (account_id: number, proxy_id: number) => void
}

export const AccountRow = memo(function AccountRow({
  account,
  proxies,
  proxy_map,
  now_sec,
  busy_id,
  on_refresh,
  on_toggle,
  on_delete,
  on_bind_proxy
}: AccountRowProps) {
  const [confirming_delete, set_confirming_delete] = useState(false)
  const state = derive_account_state(account, now_sec)
  const is_busy = busy_id === account.id
  const bound_proxy = account.proxy_id > 0 ? proxy_map.get(account.proxy_id) : undefined
  const is_bound = account.proxy_id > 0
  const proxy_tag_text =
    account.proxy_label ||
    (bound_proxy ? bound_proxy.name || bound_proxy.masked_url : '') ||
    (is_bound ? `代理 #${account.proxy_id}` : '直连')

  const badge_class =
    state === 'healthy'
      ? 'status-badge badge-healthy'
      : state === 'expiring'
        ? 'status-badge badge-warn'
        : state === 'expired'
          ? 'status-badge badge-danger'
          : 'status-badge badge-disabled'

  const badge_label =
    state === 'healthy'
      ? '可用'
      : state === 'expiring'
        ? '即将过期'
        : state === 'expired'
          ? '已过期'
          : '已禁用'

  return (
    <tr className="list-row account-card-row">
      <td className="cell-identity" data-label="账号与来源">
        <div className="identity-head">
          <div className="row-primary">{account.email || account.display_name || `账号 #${account.id}`}</div>
          <span className={`${badge_class} mobile-only-badge`}>
            <span className="status-dot" />
            {badge_label}
          </span>
        </div>
        <div className="row-sub">
          {format_provider_label(account.provider)} / {format_stage_label(account.build_stage)} /{' '}
          {format_region_label(account.region)}
        </div>
        <div className="proxy-tag-wrap">
          <span className={is_bound ? 'proxy-tag proxy-tag-bound' : 'proxy-tag proxy-tag-direct'}>
            家宽出口: {proxy_tag_text}
          </span>
        </div>
        {account.last_error ? (
          <div className="inline-error">最近错误: {account.last_error}</div>
        ) : null}
      </td>
      <td className="cell-proxy" data-label="家宽代理">
        <div className="cell-value cell-value-full">
          <select
            className="select proxy-select"
            aria-label="绑定家宽代理"
            value={account.proxy_id || 0}
            disabled={is_busy}
            onChange={(e) => on_bind_proxy(account.id, Number(e.target.value))}
          >
            <option value={0}>直连无代理</option>
            {proxies.map((proxy) => (
              <option key={proxy.id} value={proxy.id} disabled={!proxy.enabled && proxy.id !== account.proxy_id}>
                {proxy.name || proxy.masked_url || `代理 #${proxy.id}`}
                {!proxy.enabled ? ' 已禁用' : ''}
              </option>
            ))}
          </select>
        </div>
      </td>
      <td className="cell-status" data-label="状态">
        <span className={badge_class}>
          <span className="status-dot" />
          {badge_label}
        </span>
      </td>
      <td className="mono cell-meta-left" data-label="令牌有效期">
        <div className="cell-value">
          <div>{format_expiry_remaining(account.expires_at, now_sec)}</div>
          <div className="row-sub">{format_timestamp(account.expires_at)}</div>
        </div>
      </td>
      <td className="mono cell-meta-right" data-label="调用统计">
        <div className="cell-value">
          <div>{account.use_count} 次</div>
          <div className="row-sub">{format_timestamp(account.last_used_at)}</div>
        </div>
      </td>
      <td className="cell-actions" data-label="操作">
        {confirming_delete ? (
          <div className="row-actions row-actions-2">
            <button
              type="button"
              className="btn btn-danger btn-sm"
              disabled={is_busy}
              onClick={() => {
                set_confirming_delete(false)
                on_delete(account.id)
              }}
            >
              确认删除
            </button>
            <button
              type="button"
              className="btn btn-sm"
              disabled={is_busy}
              onClick={() => set_confirming_delete(false)}
            >
              取消
            </button>
          </div>
        ) : (
          <div className="row-actions row-actions-3">
            <button
              type="button"
              className="btn btn-sm"
              disabled={is_busy}
              onClick={() => on_refresh(account.id)}
            >
              刷新
            </button>
            <button
              type="button"
              className="btn btn-sm"
              disabled={is_busy}
              onClick={() => on_toggle(account.id)}
            >
              {account.disabled ? '启用' : '禁用'}
            </button>
            <button
              type="button"
              className="btn btn-danger btn-sm"
              disabled={is_busy}
              onClick={() => set_confirming_delete(true)}
            >
              删除
            </button>
          </div>
        )}
      </td>
    </tr>
  )
})
