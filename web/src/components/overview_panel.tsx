import { PageHeader } from './data_table/controls'
import { useEffect, useState } from 'react'
import { Boxes, CircleAlert, Clock3, Copy, History, RefreshCw, Server } from 'lucide-react'
import { toast } from 'sonner'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ApiError, get_overview } from '../api_client'
import { copy_text } from '../format_utils'
import type { OverviewData } from '../types'

interface OverviewPanelProps {
  on_unauthorized: () => void
}

function ServiceMetrics({ data }: { data: OverviewData }) {
  const metrics = [
    { label: '服务端口', icon: Server, value: data.port, detail: `监听地址 ${data.addr}` },
    { label: '可用模型', icon: Boxes, value: data.models.length, detail: `默认模型 ${data.default_model || '未指定'}` },
    { label: '请求超时', icon: Clock3, value: data.request_timeout || '—', detail: `最多尝试 ${data.max_attempts || 1} 次` },
    { label: '会话有效期', icon: History, value: data.session_ttl || '—', detail: data.session_reuse ? '已开启会话复用' : '未开启会话复用' },
  ]

  return (
    <dl className='grid grid-cols-2 overflow-hidden rounded-xl border bg-card @4xl/content:grid-cols-4'>
      {metrics.map(({ label, icon: Icon, value, detail }) => (
        <div key={label} className='min-w-0 p-4 odd:border-e max-sm:px-3 @max-4xl/content:[&:nth-child(-n+2)]:border-b @4xl/content:border-e @4xl/content:p-5 @4xl/content:last:border-e-0'>
          <dt className='flex items-center justify-between gap-2 text-sm text-muted-foreground'>
            {label}<Icon className='size-4 shrink-0' />
          </dt>
          <dd className='mt-2 text-2xl font-semibold tracking-tight tabular-nums [overflow-wrap:anywhere]'>{value}</dd>
          <dd className='mt-1 text-xs text-muted-foreground [overflow-wrap:anywhere]'>{detail}</dd>
        </div>
      ))}
    </dl>
  )
}

function ServicePolicies({ data }: { data: OverviewData }) {
  const policies = [
    ['严格家宽隔离', data.proxy_strict_isolation],
    ['后台自动续期', data.auto_refresh_enabled],
    ['续期巡检间隔', data.auto_refresh_interval],
    ['提前刷新窗口', data.refresh_before],
    ['保留历史会话', data.keep_sessions],
    ['收尾等待时长', data.complete_grace],
  ] as const

  return (
    <Card className='col-span-1 min-w-0 @4xl/content:col-span-3'>
      <CardHeader>
        <CardTitle>代理与会话策略</CardTitle>
      </CardHeader>
      <CardContent>
        <dl className='divide-y text-sm'>
          {policies.map(([label, value]) => (
            <div key={label} className='flex items-center justify-between gap-3 py-3 first:pt-0 last:pb-0'>
              <dt className='text-muted-foreground'>{label}</dt>
              <dd className='font-medium tabular-nums'>
                {typeof value === 'boolean' ? (
                  <Badge variant={value ? 'secondary' : 'outline'}>
                    <span className={value ? 'size-1.5 rounded-full bg-emerald-500' : 'size-1.5 rounded-full bg-muted-foreground'} />
                    {value ? '已开启' : '未开启'}
                  </Badge>
                ) : value || '—'}
              </dd>
            </div>
          ))}
        </dl>
      </CardContent>
    </Card>
  )
}

async function copy_value(content: string) {
  if (await copy_text(content)) toast.success('已复制到剪贴板')
  else toast.error('复制失败，请手动复制')
}

function ApiExamples({ data }: { data: OverviewData }) {
  const [active_example, set_active_example] = useState('cURL')
  const example_model = data.default_model || data.models[0] || 'smart'
  const examples = [
    {
      language: 'cURL',
      code: [
        `curl ${data.base_url}/chat/completions \\`,
        '  -H "Content-Type: application/json" \\',
        '  -H "Authorization: Bearer YOUR_API_KEY" \\',
        `  -d '{"model":"${example_model}","messages":[{"role":"user","content":"你好"}],"stream":true}'`,
      ].join('\n'),
    },
    {
      language: 'Python',
      code: [
        'from openai import OpenAI',
        '',
        'client = OpenAI(',
        `    base_url="${data.base_url}",`,
        '    api_key="YOUR_API_KEY",',
        ')',
        'resp = client.chat.completions.create(',
        `    model="${example_model}",`,
        '    messages=[{"role": "user", "content": "你好"}],',
        ')',
        'print(resp.choices[0].message.content)',
      ].join('\n'),
    },
  ]

  return (
    <Card className='col-span-1 min-w-0 @4xl/content:col-span-4'>
      <CardHeader className='gap-3'>
        <CardTitle>接入示例</CardTitle>
        <div className='flex min-w-0 items-center justify-between gap-2 rounded-md border ps-3'>
          <code className='text-sm [overflow-wrap:anywhere]'>{data.base_url}</code>
          <Button variant='ghost' size='icon' aria-label='复制接口地址' onClick={() => copy_value(data.base_url)}>
            <Copy />
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        <Tabs value={active_example} onValueChange={set_active_example} className='gap-3'>
          <div className='flex items-center justify-between gap-2'>
            <TabsList aria-label='调用方式'>
            {examples.map(({ language }) => (
              <TabsTrigger key={language} value={language}>{language}</TabsTrigger>
            ))}
            </TabsList>
            <Button size='sm' variant='ghost' onClick={() => {
              const example = examples.find(({ language }) => language === active_example)
              if (example) void copy_value(example.code)
            }}><Copy />复制</Button>
          </div>
          {examples.map(({ language, code }) => (
            <TabsContent key={language} value={language} className='min-w-0'>
              <pre className='max-h-72 min-h-40 overflow-auto rounded-md bg-muted/60 p-4 text-xs leading-6 whitespace-pre'><code>{code}</code></pre>
            </TabsContent>
          ))}
        </Tabs>
      </CardContent>
    </Card>
  )
}

function ModelList({ data }: { data: OverviewData }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>模型列表</CardTitle>
      </CardHeader>
      <CardContent className='flex flex-wrap gap-2'>
        {data.models.length ? data.models.map((model) => (
          <Badge key={model} variant={model === data.default_model ? 'default' : 'outline'} className='max-w-full py-1 whitespace-normal [overflow-wrap:anywhere]'>
            {model}{model === data.default_model ? ' 默认' : ''}
          </Badge>
        )) : <p className='text-sm text-muted-foreground'>暂无可用模型</p>}
      </CardContent>
    </Card>
  )
}

export function OverviewPanel({ on_unauthorized }: OverviewPanelProps) {
  const [data, set_data] = useState<OverviewData | null>(null)
  const [loading, set_loading] = useState(true)
  const [error_msg, set_error_msg] = useState('')
  const [reload, set_reload] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    set_loading(true)
    set_error_msg('')
    get_overview(controller.signal)
      .then((result) => {
        if (!controller.signal.aborted) set_data(result)
      })
      .catch((error) => {
        if (controller.signal.aborted) return
        if (error instanceof ApiError && error.status === 401) on_unauthorized()
        else set_error_msg(error instanceof Error ? error.message : '加载服务概览失败')
      })
      .finally(() => {
        if (!controller.signal.aborted) set_loading(false)
      })
    return () => controller.abort()
  }, [on_unauthorized, reload])

  return (
    <div className='space-y-5'>
      <PageHeader title='系统概览'>
        <Button variant='outline' disabled={loading} onClick={() => set_reload((value) => value + 1)}>
          <RefreshCw className={loading ? 'motion-safe:animate-spin' : ''} />刷新
        </Button>
      </PageHeader>
      {error_msg ? (
        <Alert variant='destructive'>
          <CircleAlert />
          <AlertDescription>{error_msg}</AlertDescription>
        </Alert>
      ) : null}
      {loading && !data ? (
        <div role='status' aria-label='正在加载服务概览' className='grid grid-cols-2 gap-4 @4xl/content:grid-cols-4'>
          {[0, 1, 2, 3].map((index) => <Skeleton key={index} className='h-28' />)}
          <Skeleton className='col-span-full h-80' />
        </div>
      ) : null}
      {data ? (
        <div className='space-y-4'>
          <ServiceMetrics data={data} />
          <div className='grid grid-cols-1 gap-4 @4xl/content:grid-cols-7'>
            <ApiExamples data={data} />
            <ServicePolicies data={data} />
          </div>
          <ModelList data={data} />
        </div>
      ) : null}
    </div>
  )
}
