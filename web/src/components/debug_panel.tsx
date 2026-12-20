import { PageHeader } from './data_table/controls'
import { memo, useCallback, useEffect, useRef, useState } from 'react'
import { Activity, CircleAlert, Copy, Download, Eraser, FileText, MessageSquareText, Play, Radio, RotateCw, Square } from 'lucide-react'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { ApiError, get_overview } from '../api_client'
import { ACTIONS, ERRORS, EVENTS, STAGES, export_debug, run_debug } from '../debug_client'
import type { DebugInput, DebugRun, DebugTrace } from '../debug_client'
import { toast } from 'sonner'
import { copy_text } from '../format_utils'
import '../styles/debug.css'

const STATES = {
  idle: ['待测试', 'bg-muted-foreground'],
  running: ['测试中', 'bg-amber-500 motion-safe:animate-pulse'],
  success: ['已完成', 'bg-emerald-500'],
  failed: ['失败', 'bg-destructive'],
  cancelled: ['已停止', 'bg-muted-foreground'],
} as const

const MODES = [
  { label: '流式', value: true, icon: Radio },
  { label: '普通', value: false, icon: FileText },
]

interface EditorProps {
  running: boolean
  on_unauthorized: () => void
  on_start: (input: DebugInput) => void
  on_stop: () => void
  on_clear: () => void
}

const DebugEditor = memo(function DebugEditor({
  running, on_start, on_stop, on_clear, on_unauthorized
}: EditorProps) {
  const [models, set_models] = useState<string[]>([])
  const [model, set_model] = useState('')
  const [model_error, set_model_error] = useState(false)
  const [reload, set_reload] = useState(0)
  const [stream, set_stream] = useState(true)
  const [prompt, set_prompt] = useState('')
  const secret = useRef<HTMLInputElement>(null)

  useEffect(() => {
    const controller = new AbortController()
    get_overview(controller.signal).then(({ default_model, models }) => {
      if (controller.signal.aborted) return
      const options = [...new Set([default_model, ...models].filter(Boolean))]
      if (!options.length) options.push('smart')
      set_models(options)
      set_model(options[0])
    }).catch((error) => {
      if (controller.signal.aborted) return
      if (error instanceof ApiError && error.status === 401) on_unauthorized()
      else set_model_error(true)
    })
    return () => controller.abort()
  }, [on_unauthorized, reload])

  function start() {
    if (running || !model || !prompt.trim()) return
    on_start({ model, stream, prompt, api_key: secret.current?.value.trim() ?? '' })
  }

  function clear() {
    if (secret.current) secret.current.value = ''
    set_prompt('')
    on_clear()
  }

  return (
    <Card className='col-span-1 min-w-0 @4xl/content:col-span-3' role='region' aria-label='调试请求'>
      <CardHeader>
        <CardTitle>调试请求</CardTitle>
      </CardHeader>
      <CardContent className='space-y-5'>
        <div className='grid gap-2'>
          <Label htmlFor='debug-model'>模型</Label>
          <Select value={model} disabled={running || !model} onValueChange={set_model}>
            <SelectTrigger id='debug-model' className='w-full min-w-0'>
              <SelectValue placeholder={model_error ? '加载失败' : '正在加载…'} />
            </SelectTrigger>
            <SelectContent>
              {models.map((name) => <SelectItem key={name} value={name}>{name}</SelectItem>)}
            </SelectContent>
          </Select>
          {model_error ? (
            <Button type='button' variant='outline' size='sm' onClick={() => {
              set_model_error(false)
              set_reload((value) => value + 1)
            }}>
              <RotateCw />重新加载模型
            </Button>
          ) : null}
        </div>
        <div className='grid gap-2'>
          <span id='debug-mode' className='text-sm leading-none font-medium'>响应模式</span>
          <div role='group' aria-labelledby='debug-mode' className='grid grid-cols-2 gap-1 rounded-lg bg-muted p-1'>
            {MODES.map(({ label, value, icon: Icon }) => (
              <Button key={label} type='button' size='sm' variant='ghost' disabled={running}
                aria-pressed={stream === value} onClick={() => set_stream(value)}
                className='text-muted-foreground aria-pressed:bg-background aria-pressed:text-foreground'>
                <Icon />{label}
              </Button>
            ))}
          </div>
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='debug-key' className='flex-wrap'>
            推理密钥<span className='text-xs font-normal text-muted-foreground'>可选</span>
          </Label>
          <Input id='debug-key' ref={secret} type='password' autoComplete='off' spellCheck={false}
            disabled={running} placeholder='启用推理鉴权时填写' />
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='debug-prompt'>测试输入</Label>
          <Textarea id='debug-prompt' className='min-h-28 resize-y [field-sizing:fixed]' rows={5} disabled={running}
            value={prompt} onChange={(event) => set_prompt(event.target.value)} placeholder='输入测试内容'
            onKeyDown={(event) => {
              if (event.key === 'Enter' && (event.ctrlKey || event.metaKey) && !event.nativeEvent.isComposing) {
                event.preventDefault()
                start()
              }
            }} />
        </div>
        <div className='flex flex-wrap justify-end gap-2'>
          {running ? (
            <Button type='button' variant='destructive' onClick={on_stop}><Square />停止</Button>
          ) : (
            <Button type='button' disabled={!model || !prompt.trim()} onClick={start}><Play />开始测试</Button>
          )}
          <Button type='button' variant='outline' disabled={running} onClick={clear}><Eraser />清空</Button>
        </div>
      </CardContent>
    </Card>
  )
})

function duration(ms?: number) {
  return ms === undefined ? '—' : `${ms} ms`
}

function DebugResponse({ run }: { run: DebugRun | null }) {
  const [label, badge] = STATES[run?.state ?? 'idle']
  const answer_box = useRef<HTMLDivElement>(null)
  const follow = useRef(true)
  const answer = run?.answer
  async function copy_answer() {
    if (!answer) return
    if (await copy_text(answer)) toast.success('回答已复制')
    else toast.error('复制失败')
  }
  const usage = run?.usage
  const timings = run?.timings
  const span = run?.client_first_text_ms != null && run.client_last_text_ms != null
    ? run.client_last_text_ms - run.client_first_text_ms : undefined
  const waiting = run?.heartbeats ? `等待首字，保活 ${run.heartbeats} 次` : '等待首字...'
  const total = usage?.total_tokens ?? (usage?.prompt_tokens != null && usage.completion_tokens != null
    ? usage.prompt_tokens + usage.completion_tokens : '—')

  useEffect(() => {
    if (!answer) follow.current = true
    const box = answer_box.current
    if (box && follow.current) box.scrollTop = box.scrollHeight
  }, [answer])

  const stats = [
    ['浏览器首字', duration(run?.client_first_text_ms)],
    ['总耗时', duration(run?.client_total_ms ?? run?.total_ms)],
    ['正文分片', run?.text_chunks ?? '—'],
    ['用量', `${total} Token`],
  ]
  const placeholder = !run ? '等待测试请求' : run.state === 'running' ? waiting : '未收到文本回答'

  return (
    <Card className='col-span-1 min-w-0 @4xl/content:col-span-4' role='region' aria-label='实时回答'>
      <CardHeader className='flex flex-wrap items-center justify-between gap-2'>
        <CardTitle className='flex items-center gap-2'><MessageSquareText className='size-4' />实时回答</CardTitle>
        {answer && <Button size='sm' className='ms-auto' variant='ghost' onClick={copy_answer}><Copy />复制</Button>}
        <Badge role='status' variant='outline' className='gap-1.5'>
          <span className={`size-1.5 rounded-full ${badge}`} />{label}{run?.status ? ` ${run.status}` : ''}
        </Badge>
      </CardHeader>
      <CardContent className='flex flex-1 flex-col gap-4'>
        {run?.error ? (
          <Alert variant='destructive'>
            <CircleAlert />
            <AlertDescription className='[overflow-wrap:anywhere]'>
              {ERRORS[run.error]} <code>{run.error}</code>
            </AlertDescription>
          </Alert>
        ) : null}
        <div className='debug-answer rounded-md border bg-muted/30 p-4 text-sm leading-6 outline-none focus-visible:ring-2 focus-visible:ring-ring'
          ref={answer_box} aria-label='回答内容' role='region' tabIndex={0} onScroll={({ currentTarget: box }) => {
            follow.current = box.scrollHeight - box.scrollTop - box.clientHeight < 32
          }}>
          {answer || <span className='text-muted-foreground'>{placeholder}</span>}
        </div>
        <dl className='grid grid-cols-2 gap-3 border-t pt-4 tabular-nums sm:grid-cols-4'>
          {stats.map(([title, value]) => (
            <div key={title}>
              <dt className='text-xs text-muted-foreground'>{title}</dt>
              <dd className='mt-1 text-sm font-semibold [overflow-wrap:anywhere]'>{value}</dd>
            </div>
          ))}
        </dl>
        {run?.stream && timings ? (
          <div className='flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground tabular-nums'>
            <span>上游首字 {duration(timings.first_ms)}</span>
            <span>上游 {timings.upstream_count} 段</span>
            <span>转发 {timings.sent_count} 段</span>
            <span>浏览器接收跨度 {duration(span)}</span>
            {timings.complete_only ? <span>上游仅返回完整文本</span> : null}
          </div>
        ) : null}
        {usage ? (
          <p className='text-xs text-muted-foreground tabular-nums'>
            输入 {usage.prompt_tokens ?? '—'} Token　输出 {usage.completion_tokens ?? '—'} Token
          </p>
        ) : null}
      </CardContent>
    </Card>
  )
}

function trace_details(item: DebugTrace) {
  return [
    item.event && EVENTS[item.event],
    item.attempt != null && `第 ${item.attempt} 次尝试`,
    item.account_id != null && `账号 ${item.account_id}`,
    item.proxy_id != null && `代理 ${item.proxy_id}`,
    item.status != null && `状态 ${item.status}`,
    item.count != null && `计数 ${item.count}`,
    item.bytes != null && `${item.bytes} 字节`,
    item.action && ACTIONS[item.action],
    item.code && `${ERRORS[item.code]} ${item.code}`
  ].filter(Boolean).join('　')
}

const DebugTimeline = memo(function DebugTimeline({ trace, end_ms, state }: {
  trace?: DebugTrace[], end_ms?: number, state?: DebugRun['state']
}) {
  const scale = Math.max(1, trace?.at(-1)?.ms ?? 0, end_ms ?? 0)
  const last_stage = trace?.at(-1)?.stage
  const show_end = state === 'cancelled' || (state === 'failed' && last_stage !== 'failed') || (state === 'success' && last_stage !== 'complete')
  return (
    <Card role='region' aria-label='事件轨迹'>
      <CardHeader className='flex items-center justify-between'>
        <CardTitle className='flex items-center gap-2'><Activity className='size-4' />事件轨迹</CardTitle>
        <span className='text-xs text-muted-foreground'>相对时间</span>
      </CardHeader>
      <CardContent>
        <ol className='debug-events divide-y text-xs text-muted-foreground tabular-nums'>
          {trace?.map((item, index) => {
            const prev = trace[index - 1]?.ms ?? 0
            return (
              <li key={index} data-stage={item.stage}>
                <span className='font-mono'>+{duration(item.ms)}</span>
                <strong>{STAGES[item.stage]}</strong>
                <span className='debug-detail'>{trace_details(item)}</span>
                <span className='debug-ruler' aria-hidden='true'>
                  <i style={{ left: `${100 * prev / scale}%`, width: `${100 * (item.ms - prev) / scale}%` }} />
                </span>
              </li>
            )
          })}
          {state && show_end && end_ms != null ? (
            <li data-stage={state}>
              <span className='font-mono'>+{duration(end_ms)}</span><strong>{STATES[state][0]}</strong>
            </li>
          ) : null}
        </ol>
        {!trace?.length && end_ms == null ? (
          <p className='text-sm text-muted-foreground'>{state ? '正在等待服务响应…' : '暂无事件'}</p>
        ) : null}
      </CardContent>
    </Card>
  )
})

export function DebugPanel({ on_unauthorized }: { on_unauthorized: () => void }) {
  const [run, set_run] = useState<DebugRun | null>(null)
  const active = useRef<AbortController | null>(null)
  const running = run?.state === 'running'

  useEffect(() => () => {
    active.current?.abort()
    active.current = null
  }, [])

  const start = useCallback((input: DebugInput) => {
    if (active.current) return
    const controller = new AbortController()
    active.current = controller
    void run_debug(input, controller.signal, (next) => {
      if (active.current !== controller) return
      if (next.state !== 'running') active.current = null
      set_run(next)
    }, on_unauthorized)
  }, [on_unauthorized])

  const stop = useCallback(() => active.current?.abort(), [])
  const clear = useCallback(() => set_run(null), [])

  return (
    <div className='space-y-5'>
      <PageHeader title='接口调试'>
        <Button type='button' variant='outline' disabled={!run || running} onClick={() => run && export_debug(run)}>
          <Download />导出脱敏记录
        </Button>
      </PageHeader>
      <div className='grid grid-cols-1 gap-4 @4xl/content:grid-cols-7'>
        <DebugEditor running={running} on_start={start} on_stop={stop} on_clear={clear} on_unauthorized={on_unauthorized} />
        <DebugResponse run={run} />
      </div>
      <DebugTimeline trace={run?.trace} state={run?.state} end_ms={running ? undefined : run?.total_ms} />
    </div>
  )
}
