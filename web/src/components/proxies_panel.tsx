import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { Gauge, ListChecks, Network, Plus, Trash2 } from 'lucide-react'
import type { RowSelectionState, Table } from '@tanstack/react-table'
import {
  ApiError,
  assign_proxies,
  batch_import_proxies,
  delete_failed_proxies,
  delete_proxy,
  list_proxies,
  test_proxies,
  toggle_proxy
} from '../api_client'
import type { ProxyBatchImportResult, ProxyItem } from '../types'
import { ConfirmDialog, PageHeader, set_feedback } from './data_table/controls'
import { DataTable } from './data_table/data_table'
import { is_failed, PROXY_FIELDS, ProxyActions, proxy_name } from './proxy_row'
import { Button } from './ui/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from './ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from './ui/dropdown_menu'
import { Label } from './ui/label'
import { Textarea } from './ui/textarea'

interface ProxiesPanelProps {
  on_unauthorized: () => void
}

interface BatchProps {
  selected: ProxyItem[]
  busy: boolean
  retesting: boolean
  retest: (ids: number[]) => void
  remove: (ids: number[], skipped: number) => void
}

function SelectFailed({ table, busy }: { table: Table<ProxyItem>; busy: boolean }) {
  const failed = table.getFilteredRowModel().rows.filter((row) => is_failed(row.original))
  return (
    <Button variant='outline' size='sm' disabled={busy || !failed.length}
        onClick={() => table.setRowSelection(Object.fromEntries(failed.map((row) => [row.id, true])))}>
        <ListChecks />全选异常
    </Button>
  )
}

function BatchActions({ selected, busy, retesting, retest, remove }: BatchProps) {
  const [confirming, set_confirming] = useState(false)
  const deletable = selected.filter((item) => is_failed(item) && item.bound_count === 0)
  const skipped = selected.length - deletable.length

  return (
    <>
      <Button variant='outline' size='sm' disabled={busy} onClick={() => retest(selected.map((row) => row.id))}>
        <Gauge />{retesting ? '复测中' : '复测选中'}
      </Button>
      <Button variant='destructive' size='sm' disabled={busy || !deletable.length} onClick={() => set_confirming(true)}>
        <Trash2 />删除失败项 {deletable.length}
      </Button>
      {confirming && (
        <ConfirmDialog title={`删除 ${deletable.length} 条失败代理？`}
          detail={`仅删除测速失败且未绑定账号的代理，跳过 ${skipped} 条。删除后无法恢复。`}
          disabled={busy || !deletable.length} close={() => set_confirming(false)}
          confirm={() => remove(deletable.map((item) => item.id), skipped)} />
      )}
    </>
  )
}

export function ProxiesPanel({ on_unauthorized }: ProxiesPanelProps) {
  const [selection, set_selection] = useState<RowSelectionState>({})
  const [proxies, set_proxies] = useState<ProxyItem[]>([])
  const [loading, set_loading] = useState(true)
  const [busy_id, set_busy_id] = useState<number | null>(null)
  const [testing, set_testing] = useState<'all' | 'selected' | 'one' | null>(null)
  const [confirm_assign, set_confirm_assign] = useState(false)
  const [deleting, set_deleting] = useState(false)
  const [assigning, set_assigning] = useState(false)
  const [importing, set_importing] = useState(false)
  const [import_open, set_import_open] = useState(false)
  const [import_text, set_import_text] = useState('')
  const [import_result, set_import_result] = useState<ProxyBatchImportResult | null>(null)

  const load_proxies = useCallback(
    async (signal?: AbortSignal) => {
      set_loading(true)
      try {
        const items = await list_proxies(signal)
        set_proxies(items)
      } catch (err) {
        if (signal?.aborted) {
          return
        }
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '加载代理列表失败'
        })
      } finally {
        if (!signal?.aborted) {
          set_loading(false)
        }
      }
    },
    [on_unauthorized]
  )

  useEffect(() => {
    const controller = new AbortController()
    void load_proxies(controller.signal)
    return () => controller.abort()
  }, [load_proxies])

  const busy = loading || testing !== null || assigning || importing || deleting || busy_id !== null
  const enabled_count = proxies.filter((item) => item.enabled).length

  async function handle_batch_import(event: FormEvent) {
    event.preventDefault()
    if (busy) return
    if (!import_text.trim()) {
      set_feedback({ kind: 'warn', text: '请先粘贴至少一条代理地址' })
      return
    }
    set_importing(true)
    try {
      const result = await batch_import_proxies(import_text)
      set_import_result(result)
      if (result.imported > 0) {
        set_import_text('')
      }
      if (result.failed.length > 0) {
        set_import_open(true)
      } else if (result.imported > 0) {
        set_import_open(false)
      }
      await load_proxies()
      set_feedback({
        kind: result.failed.length > 0 ? 'warn' : 'success',
        text: `批量导入完成：成功 ${result.imported} 条，重复跳过 ${result.skipped} 条，失败 ${result.failed.length} 条`
      })
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_feedback({
        kind: 'error',
        text: err instanceof Error ? err.message : '批量导入代理失败'
      })
    } finally {
      set_importing(false)
    }
  }

  async function handle_batch_delete(deletable_ids: number[], protected_count: number) {
    if (busy || !deletable_ids.length) return
    set_deleting(true)
    try {
      const result = await delete_failed_proxies(deletable_ids)
      set_proxies(result.proxies)
      set_selection({})
      const skipped = protected_count + result.skipped
      set_feedback({
        kind: skipped ? 'warn' : 'success',
        text: `已删除 ${result.deleted} 条失败代理，跳过 ${skipped} 条${result.skipped ? '，部分节点状态已变化' : ''}`
      })
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_feedback({
        kind: 'error',
        text: err instanceof Error ? err.message : '批量删除代理失败'
      })
    } finally {
      set_deleting(false)
    }
  }

  async function handle_assign(mode: 'unassigned' | 'all') {
    set_assigning(true)
    try {
      const res = await assign_proxies(mode)
      await load_proxies()
      const action_label = mode === 'all' ? '全部重新均衡分配' : '未绑定账号均衡分配'
      set_feedback({
        kind: 'success',
        text: res.message || `${action_label}完成，已更新 ${res.assigned} 个账号`
      })
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      set_feedback({
        kind: 'error',
        text: err instanceof Error ? err.message : '分配家宽代理失败'
      })
    } finally {
      set_assigning(false)
    }
  }

  const run_test = useCallback(
    async (mode: 'all' | 'selected' | 'one', ids?: number[]) => {
      if (mode !== 'all' && !ids?.length) return
      set_testing(mode)
      try {
        const summary = await test_proxies(ids)
        const rows = summary.proxies.length ? summary.proxies : await list_proxies()
        const by_id = new Map(rows.map((item) => [item.id, item]))
        const { skipped } = summary
        if (ids) {
          const requested = new Set(ids)
          set_proxies((prev) => prev.map((row) =>
            requested.has(row.id) ? by_id.get(row.id) ?? row : row
          ))
        } else {
          set_proxies(rows)
        }
        set_selection((previous) => {
          const next = { ...previous }
          for (const key of Object.keys(previous)) {
            const id = Number(key)
            if (mode === 'one' && id !== ids?.[0]) continue
            const row = by_id.get(id)
            if (skipped || !row || !is_failed(row)) delete next[key]
          }
          return next
        })
        if (mode === 'one' && ids) {
          const target = by_id.get(ids[0])
          const message = skipped || !target
            ? '状态已变化，请重新测速'
            : summary.failed ? `测速失败：${target.last_error}` : `测速通过，延迟 ${target.last_latency_ms} ms`
          set_feedback({
            kind: skipped || !target || summary.failed ? 'warn' : 'success',
            text: `代理 #${ids[0]} ${message}`
          })
          return
        }
        const label = mode === 'all' ? '全部测速' : '选中复测'
        set_feedback({
          kind: summary.failed || skipped ? 'warn' : 'success',
          text: `${label}完成：通过 ${summary.passed} 条，失败 ${summary.failed} 条${skipped ? `，跳过 ${skipped} 条，请重新选择` : ''}`
        })
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_selection({})
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '代理测速失败'
        })
      } finally {
        set_testing(null)
      }
    },
    [on_unauthorized]
  )

  const handle_toggle = useCallback(
    async (id: number) => {
      set_busy_id(id)
      try {
        const updated = await toggle_proxy(id)
        if (updated) {
          set_proxies((prev) => prev.map((row) => (row.id === id ? updated : row)))
        } else {
          set_proxies((prev) =>
            prev.map((row) => (row.id === id ? { ...row, enabled: !row.enabled } : row))
          )
        }
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '切换代理状态失败'
        })
      } finally {
        set_busy_id(null)
      }
    },
    [on_unauthorized]
  )

  const handle_delete = useCallback(
    async (id: number) => {
      set_busy_id(id)
      try {
        await delete_proxy(id)
        set_proxies((prev) => prev.filter((row) => row.id !== id))
        set_feedback({ kind: 'success', text: `代理 #${id} 已删除` })
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          on_unauthorized()
          return
        }
        set_feedback({
          kind: 'error',
          text: err instanceof Error ? err.message : '删除代理失败'
        })
      } finally {
        set_busy_id(null)
      }
    },
    [on_unauthorized]
  )

  return (
    <div className='space-y-5'>
      <PageHeader title='家宽代理'>
        <Button variant='outline' disabled={busy || !proxies.length} onClick={() => void run_test('all')}>
          <Gauge />{testing === 'all' ? '测速中' : '全部测速'}
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant='outline' disabled={busy || !enabled_count}><Network />{assigning ? '分配中' : '分配代理'}</Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align='end'>
            <DropdownMenuItem onSelect={() => void handle_assign('unassigned')}>分配未绑定账号</DropdownMenuItem>
            <DropdownMenuItem onSelect={() => set_confirm_assign(true)}>全部重新均衡分配</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        <Button disabled={busy} onClick={() => set_import_open(true)}><Plus />批量导入</Button>
      </PageHeader>
      <DataTable data={proxies} fields={PROXY_FIELDS} name={proxy_name} busy={busy} loading={loading}
        placeholder='搜索代理名称或地址' selection={[selection, set_selection]}
        actions={(item) => (
          <ProxyActions item={item} test={(id) => void run_test('one', [id])} busy={busy} on_toggle={handle_toggle} on_delete={handle_delete} />
        )}
        empty_action={{ label: '批量导入', run: () => set_import_open(true) }}
        toolbar={(table) => <SelectFailed table={table} busy={busy} />}
        tools={(selected) => (
          <BatchActions selected={selected} busy={busy} retesting={testing === 'selected'}
            retest={(ids) => void run_test('selected', ids)} remove={handle_batch_delete} />
        )}
      />
      {confirm_assign && (
        <ConfirmDialog title='重新分配全部账号？' detail='现有代理绑定将重新分配。' action='重新分配'
          disabled={busy || !enabled_count} confirm={() => void handle_assign('all')} close={() => set_confirm_assign(false)} />
      )}
      <Dialog open={import_open} onOpenChange={(open) => {
        if (importing) return
        set_import_open(open)
        if (!open) set_import_result(null)
      }}>
        <DialogContent aria-describedby={undefined} className='sm:max-w-xl'>
          <DialogHeader><DialogTitle>批量导入代理</DialogTitle></DialogHeader>
          <form className='space-y-5' onSubmit={handle_batch_import}>
            <div className='space-y-2'>
              <Label htmlFor='proxy-list'>代理地址，每行一条</Label>
              <Textarea id='proxy-list' className='min-h-40 font-mono' value={import_text} disabled={busy}
                spellCheck={false} onChange={(event) => set_import_text(event.target.value)}
                placeholder={'http://user:pass@ip:port\nip:port:user:pass\nip:port\nsocks5://user:pass@ip:port'} />
            </div>
            {import_result && import_result.failed.length > 0 && (
              <div className='max-h-36 space-y-1 overflow-y-auto text-sm break-all text-destructive' role='alert'>
                {import_result.failed.map(({ line, error }, index) => (
                  <div key={index}>{line && `${line}：`}{error}</div>
                ))}
              </div>
            )}
            <DialogFooter>
              <Button type='button' variant='outline' disabled={importing} onClick={() => { set_import_open(false); set_import_result(null) }}>取消</Button>
              <Button type='submit' disabled={busy || !import_text.trim()}>{importing ? '导入中' : '确认导入'}</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  )
}
