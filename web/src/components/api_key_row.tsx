import { format_timestamp } from '../format_utils'
import type { ApiKeyItem } from '../types'
import { Usage } from './data_table/controls'
import { enabled_field, type Field } from './data_table/data_table'

export function key_name(item: ApiKeyItem) {
  return item.name || `密钥 #${item.id}`
}

export const KEY_FIELDS: Field<ApiKeyItem>[] = [
  {
    title: '密钥名称', value: (item) => `${key_name(item)} ${item.prefix}`,
    render: (item) => (
      <div className='max-w-72 space-y-1'>
        <div className='truncate font-medium' title={key_name(item)}>{key_name(item)}</div>
        <div className='font-mono text-xs break-all whitespace-normal text-muted-foreground select-all'>{item.prefix}</div>
      </div>
    ),
  },
  enabled_field<ApiKeyItem>(),
  { title: '调用次数', value: (item) => item.use_count, render: (item) => <Usage item={item} /> },
  { title: '创建时间', value: (item) => item.created_at, render: (item) => format_timestamp(item.created_at) },
]
