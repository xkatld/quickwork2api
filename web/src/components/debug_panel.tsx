import { memo, useCallback, useEffect, useRef, useState } from 'react'
import { Activity, Download, Eraser, FileText, MessageSquareText, Play, Radio, RotateCw, Square } from 'lucide-react'
import { ApiError, get_overview } from '../api_client'
import { ACTIONS, ERRORS, EVENTS, STAGES, export_debug, run_debug } from '../debug_client'
import type { DebugInput, DebugRun, DebugTrace } from '../debug_client'
import '../styles/debug.css'

const STATES = {
  idle: ['待测试', 'disabled'], running: ['测试中', 'warn'], success: ['已完成', 'healthy'],
  failed: ['失败', 'danger'], cancelled: ['已停止', 'disabled']
}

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
    <section className="debug-editor" aria-label="调试请求">
      <div className="debug-options">
        <label className="debug-field">
          模型
          <select className="select" value={model} disabled={running || !model}
            onChange={(event) => set_model(event.target.value)}>
            {!model ? <option value="">{model_error ? '加载失败' : '正在加载...'}</option> : null}
            {models.map((name) => <option key={name} value={name}>{name}</option>)}
          </select>
        </label>
        <div className="debug-field">
          响应模式
          <div className="debug-mode" role="group" aria-label="响应模式">
            <button type="button" disabled={running} aria-pressed={stream} onClick={() => set_stream(true)}>
              <Radio size={14} />流式
            </button>
            <button type="button" disabled={running} aria-pressed={!stream} onClick={() => set_stream(false)}>
              <FileText size={14} />普通
            </button>
          </div>
        </div>
      </div>
      {model_error ? (
        <button type="button" className="btn btn-sm" onClick={() => {
          set_model_error(false)
          set_reload((value) => value + 1)
        }}><RotateCw size={14} />重新加载模型</button>
      ) : null}
      <label className="debug-field">
        <span>推理密钥 <span className="debug-note">可选，仅保留在当前页面</span></span>
        <input ref={secret} type="password" autoComplete="off" spellCheck={false} className="input"
          disabled={running} placeholder="启用推理鉴权时填写" />
      </label>
      <label className="debug-field">
        测试输入
        <textarea className="textarea" rows={5} disabled={running} value={prompt}
          onChange={(event) => set_prompt(event.target.value)} placeholder="例如：用一句话介绍你自己。"
          onKeyDown={(event) => {
            if (event.key === 'Enter' && (event.ctrlKey || event.metaKey) && !event.nativeEvent.isComposing) {
              event.preventDefault()
              start()
            }
          }} />
      </label>
      <div className="header-actions">
        <button type="button" className="btn btn-primary" disabled={running || !model || !prompt.trim()}
          onClick={start}><Play size={14} />开始测试</button>
        <button type="button" className="btn btn-danger" disabled={!running} onClick={on_stop}>
          <Square size={14} />停止
        </button>
        <button type="button" className="btn" disabled={running} onClick={clear}><Eraser size={15} />清空</button>
      </div>
    </section>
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
  const usage = run?.usage
  const timings = run?.timings
  const span = run?.client_first_text_ms != null && run.client_last_text_ms != null
    ? run.client_last_text_ms - run.client_first_text_ms : undefined
  const waiting = run?.heartbeats ? `等待上游正文，已收到 ${run.heartbeats} 次保活` : '等待首字...'
  const total = usage?.total_tokens ?? (usage?.prompt_tokens != null && usage.completion_tokens != null
    ? usage.prompt_tokens + usage.completion_tokens : '—')

  useEffect(() => {
    if (!answer) follow.current = true
    const box = answer_box.current
    if (box && follow.current) box.scrollTop = box.scrollHeight
  }, [answer])

  return (
    <section className="debug-response" aria-label="实时回答">
      <div className="debug-heading">
        <h2><MessageSquareText size={16} />实时回答</h2>
        <span role="status" className={`status-badge badge-${badge}`}>
          <span className="status-dot" />{label}{run?.status ? ` ${run.status}` : ''}
        </span>
      </div>
      {run?.error ? <div role="alert" className="banner banner-error">
        {ERRORS[run.error]} <span className="mono">{run.error}</span>
      </div> : null}
      <div className="debug-answer" ref={answer_box} tabIndex={0} onScroll={({ currentTarget: box }) => {
        follow.current = box.scrollHeight - box.scrollTop - box.clientHeight < 32
      }}>
        {answer || <span className="debug-note">{!run ? '等待测试请求' : run.state === 'running' ? waiting : '未收到文本回答'}</span>}
      </div>
      <dl className="debug-stats tabular">
        <div><dt>浏览器首字</dt><dd>{duration(run?.client_first_text_ms)}</dd></div>
        <div><dt>总耗时</dt><dd>{duration(run?.client_total_ms ?? run?.total_ms)}</dd></div>
        <div><dt>正文分片</dt><dd>{run?.text_chunks ?? '—'}</dd></div>
        <div><dt>用量</dt><dd>{total} Token</dd></div>
      </dl>
      {run?.stream && timings ? <div className="debug-note tabular">
        上游首字 {duration(timings.first_ms)}　上游 {timings.upstream_count} 段　转发 {timings.sent_count} 段　浏览器接收跨度 {duration(span)}
        {timings.complete_only ? '　上游仅返回完整文本' : null}
      </div> : null}
      {usage ? <div className="debug-note tabular">输入 {usage.prompt_tokens ?? '—'} Token　输出 {usage.completion_tokens ?? '—'} Token</div> : null}
    </section>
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
    <section className="debug-timeline" aria-label="事件轨迹">
      <div className="debug-heading">
        <h2><Activity size={16} />事件轨迹</h2>
        <span className="debug-note">相对时间</span>
      </div>
      <ol className="debug-events tabular">
        {trace?.map((item, index) => {
          const prev = trace[index - 1]?.ms ?? 0
          return (
            <li key={index} data-stage={item.stage}>
              <span className="mono">+{duration(item.ms)}</span>
              <strong>{STAGES[item.stage]}</strong>
              <span>{trace_details(item)}</span>
              <span className="debug-ruler" aria-hidden="true">
                <i style={{ left: `${100 * prev / scale}%`, width: `${100 * (item.ms - prev) / scale}%` }} />
              </span>
            </li>
          )
        })}
        {state && show_end && end_ms != null ? (
          <li data-stage={state}>
            <span className="mono">+{duration(end_ms)}</span><strong>{STATES[state][0]}</strong>
          </li>
        ) : null}
      </ol>
      {!trace?.length && end_ms == null ? <div className="debug-note">{state ? '正在等待服务响应...' : '暂无事件'}</div> : null}
    </section>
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
    <div className="main-container debug-panel">
      <header className="page-header">
        <h1 className="page-title">调试测试</h1>
        <button type="button" className="btn" disabled={!run || running} onClick={() => run && export_debug(run)}>
          <Download size={15} />导出脱敏 JSON
        </button>
      </header>
      <div className="surface-panel debug-workbench">
        <DebugEditor running={running} on_start={start} on_stop={stop} on_clear={clear} on_unauthorized={on_unauthorized} />
        <DebugResponse run={run} />
        <DebugTimeline trace={run?.trace} state={run?.state} end_ms={running ? undefined : run?.total_ms} />
      </div>
    </div>
  )
}
