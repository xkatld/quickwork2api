import { memo, useState } from 'react'
import { format_timestamp } from '../format_utils'
import type { ApiKeyItem } from '../types'

interface ApiKeyRowProps {
  item: ApiKeyItem
  busy_id: number | null
  on_toggle: (id: number) => void
  on_delete: (id: number) => void
}

export const ApiKeyRow = memo(function ApiKeyRow({
  item,
  busy_id,
  on_toggle,
  on_delete
}: ApiKeyRowProps) {
  const [confirming_delete, set_confirming_delete] = useState(false)
  const is_busy = busy_id === item.id

  return (
    <tr className="list-row key-card-row">
      <td className="cell-identity" data-label="名称与前缀">
        <div className="identity-head">
          <div className="row-primary">{item.name || `密钥 #${item.id}`}</div>
          <span
            className={
              (item.enabled ? 'status-badge badge-healthy' : 'status-badge badge-disabled') +
              ' mobile-only-badge'
            }
          >
            <span className="status-dot" />
            {item.enabled ? '已启用' : '已禁用'}
          </span>
        </div>
        <div className="row-sub mono">{item.prefix}</div>
      </td>
      <td className="cell-status" data-label="状态">
        <span className={item.enabled ? 'status-badge badge-healthy' : 'status-badge badge-disabled'}>
          <span className="status-dot" />
          {item.enabled ? '已启用' : '已禁用'}
        </span>
      </td>
      <td className="mono cell-meta-left" data-label="使用计数">
        <div className="cell-value">
          <div className="row-primary">{item.use_count} 次</div>
          <div className="row-sub">最近 {format_timestamp(item.last_used_at)}</div>
        </div>
      </td>
      <td className="mono cell-meta-right" data-label="创建时间">
        <div className="cell-value">
          <div>{format_timestamp(item.created_at)}</div>
          <div className="row-sub">签发时间</div>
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
                on_delete(item.id)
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
          <div className="row-actions row-actions-2">
            <button
              type="button"
              className="btn btn-sm"
              disabled={is_busy}
              onClick={() => on_toggle(item.id)}
            >
              {item.enabled ? '禁用' : '启用'}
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
