import { useState, type FormEvent } from 'react'
import { Check, Copy, Loader2 } from 'lucide-react'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { ApiError, create_key } from '../api_client'
import { copy_text } from '../format_utils'
import type { ApiKeyItem, CreateKeyResponse } from '../types'

interface CreateKeyModalProps {
  on_close: () => void
  on_created: (created_key: ApiKeyItem) => void
  on_unauthorized: () => void
}

export function CreateKeyModal({ on_close, on_created, on_unauthorized }: CreateKeyModalProps) {
  const [created, set_created] = useState<CreateKeyResponse | null>(null)
  const [submitting, set_submitting] = useState(false)
  const [error_msg, set_error_msg] = useState('')
  const [copied, set_copied] = useState(false)

  async function handle_submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (submitting || created) return
    const name = String(new FormData(event.currentTarget).get('name') ?? '').trim()
    if (!name) {
      set_error_msg('请输入密钥名称')
      return
    }
    set_error_msg('')
    set_submitting(true)
    try {
      set_created(await create_key(name))
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_error_msg(err instanceof Error ? err.message : '创建密钥失败')
    } finally {
      set_submitting(false)
    }
  }

  async function handle_copy() {
    if (!created) return
    const ok = await copy_text(created.plaintext)
    set_copied(ok)
    set_error_msg(ok ? '' : '复制失败，请手动选中并复制密钥')
  }

  function handle_finish() {
    if (submitting) return
    if (created) on_created(created.key)
    else on_close()
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open) handle_finish() }}>
      <DialogContent className='sm:max-w-md' {...(!created && { 'aria-describedby': undefined })} showCloseButton={!submitting}>
        <DialogHeader>
          <DialogTitle>{created ? '密钥已创建' : '创建密钥'}</DialogTitle>
          {created && <DialogDescription>密钥仅显示一次，请在关闭前复制保存。</DialogDescription>}
        </DialogHeader>
        {error_msg ? (
          <Alert variant='destructive'>
            <AlertDescription>{error_msg}</AlertDescription>
          </Alert>
        ) : null}
        {created ? (
          <>
            <code className='rounded-md border bg-muted p-3 text-sm break-all select-all'>
              {created.plaintext}
            </code>
            <DialogFooter>
              <Button variant='outline' onClick={handle_finish}>完成</Button>
              <Button onClick={handle_copy} autoFocus>
                {copied ? <Check /> : <Copy />}
                {copied ? '已复制' : '复制密钥'}
              </Button>
            </DialogFooter>
          </>
        ) : (
          <form className='grid gap-5' onSubmit={handle_submit}>
            <div className='grid gap-2'>
              <Label htmlFor='new-key-name'>密钥名称</Label>
              <Input
                id='new-key-name'
                name='name'
                placeholder='例如 生产网关'
                disabled={submitting}
                autoFocus
                required
              />
            </div>
            <DialogFooter>
              <Button type='button' variant='outline' onClick={handle_finish} disabled={submitting}>
                取消
              </Button>
              <Button type='submit' disabled={submitting}>
                {submitting ? <Loader2 className='animate-spin' /> : null}
                生成密钥
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
