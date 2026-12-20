import { Cross2Icon } from '@radix-ui/react-icons'
import type { Table } from '@tanstack/react-table'
import { ArrowDown, ArrowUp, ArrowUpDown, Search } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '../ui/dropdown_menu'
import { DataTableFacetedFilter } from './faceted_filter'
import { DataTableViewOptions } from './view_options'

interface Filter {
  title: string
  options: string[]
  quick?: boolean
}

interface ToolbarProps<T> {
  table: Table<T>
  placeholder: string
  filters: Filter[]
  children?: React.ReactNode
}

function QuickFilters<T>({ table, filter }: { table: Table<T>; filter: Filter }) {
  const column = table.getColumn(filter.title)
  if (!column) return null
  const counts = column.getFacetedUniqueValues()
  const selected = column.getFilterValue() as string[] | undefined
  const total = column.getFacetedRowModel().rows.length
  return (
    <div role='group' aria-label={filter.title} className='flex gap-4 overflow-x-auto border-b sm:gap-6 [scrollbar-width:thin]'>
      {['', ...filter.options].map((value) => {
        const active = value ? Boolean(selected?.includes(value)) : !selected?.length
        return (
          <button key={value} type='button' aria-pressed={active}
            className='flex shrink-0 items-center gap-2 border-b-2 border-transparent px-0.5 pb-2.5 text-sm text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-offset-[-2px] aria-pressed:border-primary aria-pressed:font-medium aria-pressed:text-foreground'
            onClick={() => column.setFilterValue(value && !active ? [value] : undefined)}>
            {value || '全部'}
            <span className='rounded bg-muted px-1.5 py-0.5 text-xs tabular-nums'>{value ? counts.get(value) ?? 0 : total}</span>
          </button>
        )
      })}
    </div>
  )
}

function MobileSort<T>({ table }: { table: Table<T> }) {
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <Button variant='outline' size='icon' aria-label='排序' className='size-8 @3xl/content:hidden'><ArrowUpDown /></Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align='end'>
        {table.getVisibleLeafColumns().filter((column) => column.getCanSort()).map((column) => (
          <DropdownMenuItem key={column.id} onSelect={() => column.toggleSorting(column.getIsSorted() === 'asc')}>
            {column.id}
            {column.getIsSorted() === 'asc' && <ArrowUp className='ms-auto' />}
            {column.getIsSorted() === 'desc' && <ArrowDown className='ms-auto' />}
          </DropdownMenuItem>
        ))}
        {table.getState().sorting.length > 0 && <DropdownMenuItem onSelect={() => table.resetSorting()}>取消排序</DropdownMenuItem>}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function DataTableToolbar<T>({ table, placeholder, filters, children }: ToolbarProps<T>) {
  const { columnFilters: column_filters, globalFilter: keyword } = table.getState()
  const quick = filters.find((filter) => filter.quick)
  return (
    <>
      {quick && <QuickFilters table={table} filter={quick} />}
      <div className='flex flex-wrap items-center gap-2'>
        <div className='relative w-full @lg/content:w-64'>
          <Search className='pointer-events-none absolute start-2.5 top-2 size-4 text-muted-foreground' />
          <Input type='search' aria-label={placeholder} placeholder={placeholder} value={keyword ?? ''}
            onChange={(event) => table.setGlobalFilter(event.target.value)} className='h-8 ps-8' />
        </div>
        {filters.filter((filter) => !filter.quick).map(({ title, options }) => (
          <DataTableFacetedFilter key={title} column={table.getColumn(title)} title={title}
            options={options.map((value) => ({ value, label: value }))} />
        ))}
        {(column_filters.length > 0 || keyword) && (
          <Button variant='ghost' size='sm' onClick={() => { table.resetColumnFilters(); table.setGlobalFilter('') }}>
            重置<Cross2Icon />
          </Button>
        )}
        <div className='ms-auto flex flex-wrap items-center gap-2'>
          {children}
          <MobileSort table={table} />
          <DataTableViewOptions table={table} />
        </div>
      </div>
    </>
  )
}
