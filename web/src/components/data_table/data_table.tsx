import { useEffect, useMemo, useState, type ReactNode } from 'react'
import {
  type ColumnDef, type ColumnFiltersState, type Table as TableInstance,
  type SortingState, type VisibilityState, type RowSelectionState,
  flexRender,
  getCoreRowModel,
  getFacetedRowModel,
  getFacetedUniqueValues,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
} from '@tanstack/react-table'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Copy, Plus, X } from 'lucide-react'
import { toast } from 'sonner'
import { copy_text } from '@/format_utils'
import { Button } from '../ui/button'
import { Checkbox } from '../ui/checkbox'
import { Skeleton } from '../ui/skeleton'
import { DataTableColumnHeader } from './column_header'
import { DataTablePagination } from './pagination'
import { DataTableToolbar } from './toolbar'
import { StatusBadge } from './controls'

export interface Field<T> {
  title: string
  value: (item: T) => string | number
  render?: (item: T) => ReactNode
  options?: string[]
  quick?: boolean
  compare?: (a: T, b: T) => number
}

export function enabled_field<T extends { enabled: boolean }>(): Field<T> {
  const value = (item: T) => item.enabled ? '已启用' : '已禁用'
  return {
    title: '状态', value, quick: true, options: ['已启用', '已禁用'],
    render: (item) => <StatusBadge tone={item.enabled ? 'ok' : 'muted'}>{value(item)}</StatusBadge>,
  }
}

interface DataTableProps<T> {
  data: T[]
  fields: Field<T>[]
  loading: boolean
  busy: boolean
  placeholder: string
  name: (item: T) => string
  actions: (item: T) => ReactNode
  empty_action: { label: string; run: () => void }
  toolbar?: (table: TableInstance<T>) => ReactNode
  tools?: (selected: T[]) => ReactNode
  selection?: [RowSelectionState, React.Dispatch<React.SetStateAction<RowSelectionState>>]
}

function make_columns<T>({ fields, actions, name, busy }: Pick<DataTableProps<T>, 'fields' | 'actions' | 'name' | 'busy'>): ColumnDef<T>[] {
  const columns = fields.map<ColumnDef<T>>(({ title, value, render, options, compare }, index) => ({
    id: title,
    accessorFn: value,
    enableHiding: index > 0,
    header: ({ column }) => <DataTableColumnHeader column={column} title={title} className='-ms-3' />,
    cell: ({ row }) => render ? render(row.original) : value(row.original),
    filterFn: options ? (row, id, values: string[]) => values.includes(String(row.getValue(id))) : 'includesString',
    sortingFn: compare ? (left, right) => compare(left.original, right.original) : 'auto',
  }))
  return [
    {
      id: 'select',
      header: ({ table }) => (
        <Checkbox aria-label='全选本页' disabled={busy || !table.getRowModel().rows.length}
          checked={table.getIsAllPageRowsSelected() || (table.getIsSomePageRowsSelected() && 'indeterminate')}
          onCheckedChange={(checked) => table.toggleAllPageRowsSelected(checked === true)} />
      ),
      cell: ({ row }) => (
        <Checkbox aria-label={`选择${name(row.original)}`} disabled={busy} checked={row.getIsSelected()}
          onCheckedChange={(checked) => row.toggleSelected(checked === true)} />
      ),
      enableSorting: false, enableHiding: false,
    },
    ...columns,
    {
      id: 'actions', header: () => <span className='block text-end text-muted-foreground'>操作</span>,
      cell: ({ row }) => actions(row.original), enableSorting: false, enableHiding: false,
    },
  ]
}

export function DataTable<T extends { id: number }>({
  data, fields, loading, busy, placeholder, name, actions, tools, toolbar, selection, empty_action,
}: DataTableProps<T>) {
  const local_selection = useState<RowSelectionState>({})
  const [row_selection, set_selection] = selection ?? local_selection
  const [column_filters, set_filters] = useState<ColumnFiltersState>([])
  const [keyword, set_keyword] = useState('')
  const [sorting, set_sorting] = useState<SortingState>([])
  const [visibility, set_visibility] = useState<VisibilityState>({})
  const columns = useMemo(() => make_columns({ fields, actions, name, busy }), [fields, actions, name, busy])
  const filters = fields.flatMap(({ title, options, quick }) => options?.length ? [{ title, options, quick }] : [])

  const table = useReactTable({
    data, columns,
    getRowId: (item) => String(item.id),
    autoResetPageIndex: false,
    state: { sorting, columnFilters: column_filters, globalFilter: keyword, rowSelection: row_selection, columnVisibility: visibility },
    onRowSelectionChange: set_selection,
    onColumnVisibilityChange: set_visibility,
    onSortingChange: set_sorting,
    onColumnFiltersChange: set_filters,
    onGlobalFilterChange: set_keyword,
    globalFilterFn: (row, id, query: string) => String(row.getValue(id)).toLowerCase().includes(query.trim().toLowerCase()),
    getPaginationRowModel: getPaginationRowModel(),
    getCoreRowModel: getCoreRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getFacetedRowModel: getFacetedRowModel(),
    getFacetedUniqueValues: getFacetedUniqueValues(),
  })

  const pages = table.getPageCount()
  const page = table.getState().pagination.pageIndex
  useEffect(() => {
    table.setPageIndex(0)
    table.resetRowSelection()
  }, [keyword, column_filters, table])
  useEffect(() => {
    if (page > 0 && page >= pages) table.setPageIndex(Math.max(0, pages - 1))
  }, [page, pages, table])

  const selected = table.getFilteredSelectedRowModel().rows.map((row) => row.original)
  const total = table.getFilteredRowModel().rows.length
  async function copy_selected() {
    const copied = await copy_text(selected.map(name).join('\n'))
    if (copied) toast.success(`已复制 ${selected.length} 条`)
    else toast.error('复制失败')
  }

  if (loading && !data.length) {
    return (
      <div className='space-y-3' aria-label='加载中' aria-busy>
        <Skeleton className='h-8 w-56' />
        {Array.from({ length: 5 }, (_, index) => <Skeleton key={index} className='h-14 w-full' />)}
      </div>
    )
  }
  return (
    <div className='flex min-w-0 flex-1 flex-col gap-4' aria-busy={loading}>
      {data.length > 0 && (
        <DataTableToolbar table={table} placeholder={placeholder} filters={filters}>
          {toolbar?.(table)}
        </DataTableToolbar>
      )}
      <div className='management-table overflow-hidden rounded-md border'>
        <Table>
          <TableHeader className='bg-muted/40'>
            {table.getHeaderGroups().map((header_group) => (
              <TableRow key={header_group.id} className='group/row'>
                {header_group.headers.map((header) => {
                  return (
                    <TableHead
                      key={header.id}
                      data-field={header.column.id}
                      colSpan={header.colSpan}
                      className='px-3 py-1 first:w-10 last:w-12'
                    >
                      {header.isPlaceholder
                        ? null
                        : flexRender(
                            header.column.columnDef.header,
                            header.getContext()
                          )}
                    </TableHead>
                  )
                })}
              </TableRow>
            ))}
          </TableHeader>
          <TableBody>
            {table.getRowModel().rows?.length ? (
              table.getRowModel().rows.map((row) => (
                <TableRow
                  key={row.id}
                  data-state={row.getIsSelected() && 'selected'}
                  className='group/row'
                >
                  {row.getVisibleCells().map((cell) => (
                    <TableCell
                      key={cell.id}
                      data-field={cell.column.id}
                      className='px-3 py-2 first:w-10 last:w-12'
                    >
                      {flexRender(
                        cell.column.columnDef.cell,
                        cell.getContext()
                      )}
                    </TableCell>
                  ))}
                </TableRow>
              ))
            ) : (
              <TableRow>
                <TableCell
                  colSpan={columns.length}
                  className='h-36 text-center'
                >
                  <div className='flex flex-col items-center gap-3 text-muted-foreground'>
                    {data.length ? '无匹配结果' : '暂无数据'}
                    {data.length ? (
                      <Button variant='outline' size='sm' onClick={() => { table.resetColumnFilters(); table.setGlobalFilter('') }}>清除筛选</Button>
                    ) : (
                      <Button variant='outline' size='sm' onClick={empty_action.run} disabled={busy}><Plus />{empty_action.label}</Button>
                    )}
                  </div>
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </div>
      {total > 0 && <DataTablePagination table={table} className='mt-auto' />}
      {selected.length > 0 && (
        <div role='toolbar' aria-label='批量操作'
          className='sticky bottom-3 z-20 mx-auto flex max-w-full flex-wrap items-center justify-center gap-2 rounded-xl border bg-popover p-2 text-sm text-popover-foreground shadow-lg'>
          <Button variant='ghost' size='icon' className='size-8' aria-label='清空选择' onClick={() => table.resetRowSelection()} disabled={busy}><X /></Button>
          <span className='me-1 tabular-nums' aria-live='polite'>已选 {selected.length} 条</span>
          {selected.length < total && (
            <Button variant='outline' size='sm' disabled={busy} onClick={() => table.toggleAllRowsSelected(true)}>全选结果</Button>
          )}
          <Button variant='outline' size='sm' onClick={copy_selected}><Copy />复制名称</Button>
          {tools?.(selected)}
        </div>
      )}
    </div>
  )
}
