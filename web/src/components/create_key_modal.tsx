import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { ApiError, create_key } from '../api_client'
import { copy_text } from '../format_utils'
import type { ApiKeyItem } from '../types'

interface CreateKeyModalProps {
  on_close: () => void
  on_created: (created_key: ApiKeyItem) => void
  on_unauthorized: () => void
}

export function CreateKeyModal({
  on_close,
  on_created,
  on_unauthorized
}: CreateKeyModalProps) {
  const [name, set_name] = useState('')
  const [submitting, set_submitting] = useState(false)
  const [error_msg, set_error_msg] = useState('')
  const [plaintext, set_plaintext] = useState('')
  const [created_item, set_created_item] = useState<ApiKeyItem | null>(null)
  const [copied, set_copied] = useState(false)

  async function handle_submit(event: FormEvent) {
    event.preventDefault()
    const trimmed = name.trim()
    if (!trimmed) {
      set_error_msg('请输入密钥名称')
      return
    }
    set_error_msg('')
    set_submitting(true)
    try {
      const res = await create_key(trimmed)
      set_plaintext(res.plaintext)
      set_created_item(res.key)
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_error_msg(err instanceof Error ? err.message : '创建 API Key 失败')
    } finally {
      set_submitting(false)
    }
  }

  async function handle_copy() {
    const ok = await copy_text(plaintext)
    set_copied(ok)
  }

  const handle_finish = useCallback(() => {
    if (created_item) {
      on_created(created_item)
    } else {
      on_close()
    }
  }, [created_item, on_created, on_close])

  useEffect(() => {
    function handle_keydown(event: KeyboardEvent) {
      if (event.key === 'Escape' && !submitting) {
        handle_finish()
      }
    }
    window.addEventListener('keydown', handle_keydown)
    return () => window.removeEventListener('keydown', handle_keydown)
  }, [submitting, handle_finish])

  return (
    <div
      className="modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="新建 API Key"
      onClick={() => {
        if (!submitting) {
          handle_finish()
        }
      }}
    >
      <div className="modal-panel" onClick={(e) => e.stopPropagation()}>
        <div className="sheet-handle" aria-hidden="true" />
        <div className="panel-header">
          <h2 className="panel-title">{plaintext ? '密钥已创建' : '新建 API Key'}</h2>
          <button type="button" className="btn btn-sm" onClick={handle_finish} disabled={submitting}>
            关闭
          </button>
        </div>

        <div className="panel-body">
          {error_msg ? <div className="banner banner-error">{error_msg}</div> : null}

          {plaintext ? (
            <div>
              <div className="banner banner-info">
                明文密钥仅在此处展示一次，关闭后无法再次查看，请立即复制保存。
              </div>
              <div className="code-box">{plaintext}</div>
              <div className="sheet-actions-row">
                <button type="button" className="btn btn-primary" onClick={handle_copy}>
                  {copied ? '已复制到剪贴板' : '复制明文密钥'}
                </button>
                <button type="button" className="btn" onClick={handle_finish}>
                  完成
                </button>
              </div>
            </div>
          ) : (
            <form onSubmit={handle_submit}>
              <div className="form-field">
                <label className="form-label" htmlFor="new-key-name">
                  密钥名称
                </label>
                <input
                  id="new-key-name"
                  className="input"
                  type="text"
                  value={name}
                  onChange={(e) => set_name(e.target.value)}
                  placeholder="例如 cursor-client 或 prod-gateway"
                  autoFocus
                  required
                />
                <div className="form-hint">用于区分不同客户端或调用方的使用计数。</div>
              </div>
              <div className="sheet-actions-row sheet-actions-end">
                <button type="button" className="btn" onClick={on_close} disabled={submitting}>
                  取消
                </button>
                <button type="submit" className="btn btn-primary" disabled={submitting}>
                  {submitting ? '正在创建...' : '生成密钥'}
                </button>
              </div>
            </form>
          )}
        </div>
      </div>
    </div>
  )
}
