import { useState, type ReactNode } from 'react'
import { Ellipsis, Power, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { format_timestamp } from '@/format_utils'
import { Badge } from '../ui/badge'
import { Button } from '../ui/button'
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent,
  AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from '../ui/alert_dialog'
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger,
} from '../ui/dropdown_menu'

export function set_feedback(result: { kind: 'success' | 'warn' | 'error'; text: string }) {
  const notify = result.kind === 'warn' ? toast.warning : toast[result.kind]
  notify(result.text)
}

export function PageHeader({ title, children }: { title: string; children: ReactNode }) {
  return (
    <header className='flex flex-wrap items-center justify-between gap-3'>
      <h1 className='text-2xl font-bold tracking-tight'>{title}</h1>
      <div className='flex flex-wrap items-center gap-2 max-sm:[&_button]:px-2.5'>{children}</div>
    </header>
  )
}

const TONES = {
  ok: 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400',
  warn: 'bg-amber-500/10 text-amber-800 dark:text-amber-300',
  error: 'bg-destructive/10 text-destructive',
  muted: 'bg-muted text-muted-foreground',
}

export function StatusBadge({ tone, children }: { tone: keyof typeof TONES; children: ReactNode }) {
  return (
    <Badge variant='secondary' className={TONES[tone]}>
      <span className='size-1.5 rounded-full bg-current' />{children}
    </Badge>
  )
}

export function Usage({ item }: { item: { use_count: number; last_used_at: number } }) {
  return (
    <div className='space-y-1 tabular-nums'>
      <div>{item.use_count.toLocaleString()} 次</div>
      <div className='text-xs text-muted-foreground'>最近使用 {format_timestamp(item.last_used_at)}</div>
    </div>
  )
}

interface ConfirmProps {
  title: string
  detail: string
  confirm: () => void
  close: () => void
  disabled?: boolean
  action?: string
}

export function ConfirmDialog({ title, detail, confirm, close, disabled, action = '确认删除' }: ConfirmProps) {
  return (
    <AlertDialog open onOpenChange={(open) => { if (!open) close() }}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className='break-all'>{title}</AlertDialogTitle>
          <AlertDialogDescription>{detail}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>取消</AlertDialogCancel>
          <AlertDialogAction disabled={disabled} onClick={confirm} className='bg-destructive text-white hover:bg-destructive/90'>
            {action}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

export function QuickAction({ label, busy, run, children }: {
  label: string
  busy: boolean
  run: () => void
  children: ReactNode
}) {
  return (
    <Button variant='ghost' size='icon' className='size-8' aria-label={label} title={label} disabled={busy} onClick={run}>
      {children}
    </Button>
  )
}

export interface RowHandlers {
  busy: boolean
  on_toggle: (id: number) => void
  on_delete: (id: number) => void
}

interface ActionProps extends RowHandlers {
  id: number
  name: string
  enabled: boolean
  children?: ReactNode
}

export function RowActions({ id, name, enabled, busy, on_toggle, on_delete, children }: ActionProps) {
  const [deleting, set_deleting] = useState(false)
  return (
    <div className='flex items-center justify-end gap-1'>
      {children}
      <DropdownMenu modal={false}>
        <DropdownMenuTrigger asChild>
          <Button variant='ghost' size='icon' className='size-8' disabled={busy} aria-label={`${name} 操作`}>
            <Ellipsis />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align='end'>
          <DropdownMenuItem onSelect={() => on_toggle(id)}><Power />{enabled ? '禁用' : '启用'}</DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem variant='destructive' onSelect={() => set_deleting(true)}><Trash2 />删除</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {deleting && (
        <ConfirmDialog title={`删除${name}？`} detail='删除后无法恢复。' disabled={busy}
          close={() => set_deleting(false)} confirm={() => on_delete(id)} />
      )}
    </div>
  )
}
