export const STAGES = {
  upstream_event: '上游事件',
  request: '收到请求', account: '选择账号', connect: '连接上游', connected: '连接成功',
  sent: '已发送', first_event: '首个事件', first_text: '上游首字', retry: '重试',
  refresh: '刷新凭据', reset: '重置会话', failed: '请求失败', complete: '请求完成'
}

export const ACTIONS = {
  temporary: '稍后重试', refresh: '刷新凭据', next_account: '切换账号',
  new_session: '新建会话', correct_tool: '修正工具调用', stop: '停止'
}

export const EVENTS = {
  session_established: '会话已建立', connected: '上游已就绪', status: '更新状态',
  federate_auth_status: '认证状态', session_created: '已创建会话', message_start: '消息开始',
  task_list_update: '任务列表更新', runs_updated: '运行状态更新', title_generated: '生成标题',
  session_summary_updated: '会话摘要更新', keepalive: '上游保活', ping: '上游心跳',
  thinking_delta: '生成中', text_delta: '文本增量', text_complete: '完整文本', message_complete: '消息完成',
  tool_start: '启动工具', tool_progress: '工具运行中', tool_arguments: '工具参数就绪', tool_result: '工具返回结果',
  tool_call: '调用工具', tool_complete: '工具完成', turn_usage: '用量报告', turn_completed: '回合结束',
  turn_aborted: '回合中止', artifacts_saved: '保存生成文件', run_artifacts_saved: '运行文件已保存',
  invalid_json: '事件解析失败', empty_delta: '文本字段为空或格式未识别', error: '上游错误',
  session_error: '会话错误', stream_error: '流错误', turn_failed: '回合失败', other: '其他事件'
}

const SERVER_ERRORS = {
  first_output_timeout: '60 秒内未收到有效正文。',
  invalid_api_key: '推理密钥无效，请检查密钥是否正确且已启用。',
  invalid_request_error: '请求参数无效，请检查模型和输入。',
  upstream_session_unavailable: '没有可用会话，请检查账号状态。',
  request_too_large: '请求过长，请缩短输入。',
  image_upload_error: '图片上传失败，请检查输入。',
  upstream_timeout: '上游响应超时，请稍后重试。',
  upstream_error: '上游服务出错，请查看事件轨迹。',
  empty_response: '上游未返回内容。',
  connection_closed: '上游已断开连接。',
  invalid_session: '上游会话已失效。',
  refresh_failed: '账号凭据刷新失败。',
  proxy_error: '代理连接异常，请检查代理状态。',
  authentication_failed: '上游认证失败，请检查账号。',
  rate_limited: '请求过于频繁，请稍后重试。',
  turn_aborted: '上游已中止本轮对话。',
  connection_failed: '连接上游失败。',
  tool_error: '工具调用失败。',
  canceled: '请求已取消。'
}

export const ERRORS = {
  ...SERVER_ERRORS,
  request_failed: '请求失败，请检查服务状态。',
  network_error: '连接失败，请检查网络和服务状态。',
  stream_interrupted: '响应流中断，未收到结束事件。请重新测试。',
  invalid_event: '响应事件格式异常，请检查调试接口。'
}

type ErrorCode = keyof typeof ERRORS

export interface DebugTrace {
  stage: keyof typeof STAGES
  event?: keyof typeof EVENTS
  ms: number
  attempt?: number
  account_id?: number
  proxy_id?: number
  status?: number
  code?: ErrorCode
  action?: keyof typeof ACTIONS
  bytes?: number
  count?: number
}

interface Sample {
  ms: number
  bytes: number
}

export interface DebugRun {
  state: 'running' | 'success' | 'failed' | 'cancelled'
  model: string
  started_at: string
  request_id: string | null
  stream: boolean
  status?: number
  first_text_ms?: number
  client_first_text_ms?: number
  client_total_ms?: number
  client_last_text_ms?: number
  text_chunks: number
  heartbeats: number
  timings?: ReturnType<typeof read_timings>
  total_ms: number
  chunks: number
  chunk_samples?: (Sample & { text_bytes: number })[]
  usage?: { prompt_tokens?: number, completion_tokens?: number, total_tokens?: number }
  trace: DebugTrace[]
  error?: ErrorCode
  answer: string
}

export interface DebugInput {
  model: string
  stream: boolean
  prompt: string
  api_key: string
}

function allowed<T extends object>(list: T, value: unknown): value is keyof T {
  return typeof value === 'string' && Object.hasOwn(list, value)
}

function count(value: unknown) {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : undefined
}

function read_samples(raw: unknown): Sample[] {
  if (!Array.isArray(raw)) return []
  const samples: Sample[] = []
  for (const sample of raw.slice(0, 256)) {
    const ms = count(sample?.ms)
    const bytes = count(sample?.bytes)
    if (ms !== undefined && bytes !== undefined) samples.push({ ms, bytes })
  }
  return samples
}

function read_timings(data: Record<string, unknown>) {
  return {
    upstream: read_samples(data.upstream), sent: read_samples(data.sent),
    upstream_count: count(data.upstream_count), sent_count: count(data.sent_count),
    events_before_text: count(data.events_before_text), empty_deltas: count(data.empty_deltas),
    complete_only: data.complete_only === true,
    first_ms: count(data.first_ms), last_ms: count(data.last_ms)
  }
}

class InvalidEvent extends Error {}

function read_trace(data: Record<string, unknown>): DebugTrace {
  const ms = count(data.ms)
  if (!allowed(STAGES, data.stage) || ms === undefined) throw new InvalidEvent()
  return {
    stage: data.stage, ms, attempt: count(data.attempt), account_id: count(data.account_id),
    event: allowed(EVENTS, data.event) ? data.event : undefined,
    proxy_id: count(data.proxy_id), status: count(data.status), bytes: count(data.bytes),
    count: count(data.count), action: allowed(ACTIONS, data.action) ? data.action : undefined,
    code: allowed(SERVER_ERRORS, data.code) ? data.code : undefined
  }
}

async function* events(body: ReadableStream<Uint8Array>) {
  const reader = body.getReader()
  const decoder = new TextDecoder('utf-8', { fatal: true })
  let line = ''
  let skip_lf = false
  let event = ''
  let data: string[] = []
  let size = 0
  try {
    while (true) {
      const { done, value } = await reader.read()
      if (done) return
      const chunk = decoder.decode(value, { stream: true })
      if (!chunk) continue
      let start = skip_lf && chunk.startsWith('\n') ? 1 : 0
      skip_lf = chunk.endsWith('\r')
      const breaks = /\r\n|[\r\n]/g
      breaks.lastIndex = start
      let match
      while ((match = breaks.exec(chunk))) {
        line += chunk.slice(start, match.index)
        start = breaks.lastIndex
        size += line.length + 1
        if (size > 8 * 1024 * 1024) throw new InvalidEvent()
        if (!line) {
          if (data.length) yield { event, raw: data.join('\n') }
          event = ''
          data = []
          size = 0
        } else if (line.startsWith('event:')) {
          event = line.slice(6).trim()
        } else if (line.startsWith('data:') || line === 'data') {
          data.push(line.slice(line[5] === ' ' ? 6 : 5))
        }
        line = ''
      }
      line += chunk.slice(start)
      if (size + line.length > 8 * 1024 * 1024) throw new InvalidEvent()
    }
  } finally {
    void reader.cancel().catch(() => {})
    reader.releaseLock()
  }
}

function read_response(run: DebugRun, data: Record<string, unknown>, elapsed: number) {
  if (data.error != null) {
    const code = (data.error as { code?: unknown }).code
    run.error ??= allowed(SERVER_ERRORS, code) ? code : 'request_failed'
    return
  }
  const usage = data.usage as Record<string, unknown> | undefined
  if (usage) {
    run.usage = {
      prompt_tokens: count(usage.prompt_tokens), completion_tokens: count(usage.completion_tokens),
      total_tokens: count(usage.total_tokens)
    }
  }
  if (!Array.isArray(data.choices) && !usage) throw new InvalidEvent()
  const choice = Array.isArray(data.choices) ? data.choices[0] : undefined
  const text = choice?.delta?.content ?? choice?.message?.content
  if (typeof text === 'string' && text.length) {
    run.first_text_ms ??= elapsed
    run.client_first_text_ms ??= elapsed
    run.client_last_text_ms = elapsed
    run.text_chunks++
    run.answer += text
  }
  run.chunks++
}

export async function run_debug(
  input: DebugInput,
  signal: AbortSignal,
  update: (run: DebugRun) => void,
  on_unauthorized: () => void
) {
  const { model, stream, prompt, api_key } = input
  const run: DebugRun = {
    state: 'running', model, stream, started_at: new Date().toISOString(), request_id: null,
    total_ms: 0, chunks: 0, text_chunks: 0, heartbeats: 0, trace: [], answer: ''
  }
  const samples: NonNullable<DebugRun['chunk_samples']> = []
  const encoder = new TextEncoder()
  const started = performance.now()
  const elapsed = () => Math.round(performance.now() - started)
  const publish = () => update({ ...run, total_ms: elapsed() })
  publish()
  const timer = setInterval(publish, 500)
  let pending: number | undefined
  const render = () => {
    if (pending !== undefined) return
    pending = requestAnimationFrame(() => {
      pending = undefined
      publish()
    })
  }
  let connected = false
  try {
    const response = await fetch('/admin/api/debug/chat', {
      method: 'POST', credentials: 'same-origin', redirect: 'error', signal,
      headers: {
        'Content-Type': 'application/json', 'X-Requested-With': 'fetch', Accept: 'text/event-stream',
        ...(api_key ? { Authorization: `Bearer ${api_key}` } : {})
      },
      body: JSON.stringify({
        model, stream, messages: [{ role: 'user', content: prompt }],
        stream_options: { include_usage: true }
      })
    })
    if (!response.ok) {
      if (response.status === 401 && !signal.aborted) on_unauthorized()
      run.status = response.status
      run.error = 'request_failed'
      return
    }
    connected = true
    if (!response.body) throw new InvalidEvent()
    for await (const { event, raw } of events(response.body)) {
      if (signal.aborted) return
      if (event === 'heartbeat') {
        run.heartbeats++
        continue
      }
      if (event !== 'trace' && event !== 'response' && event !== 'end') continue
      if (event === 'response' && raw.trim() === '[DONE]') continue
      const data = JSON.parse(raw)
      if (!data || typeof data !== 'object' || Array.isArray(data)) throw new InvalidEvent()
      if (event === 'trace') {
        const trace = read_trace(data)
        if (trace.stage === 'request' && typeof data.request_id === 'string' && /^chatcmpl-[a-f0-9]{32}$/i.test(data.request_id)) {
          run.request_id = data.request_id
        }
        run.trace = [...run.trace, trace]
        if (trace.stage === 'first_text') run.first_text_ms = trace.ms
        if (trace.stage === 'failed') run.error = trace.code ?? run.error ?? 'request_failed'
        render()
      } else if (event === 'response') {
        const ms = elapsed()
        const offset = run.answer.length
        read_response(run, data, ms)
        if (data.error == null && samples.length < 256) {
          samples.push({ ms, bytes: encoder.encode(raw).length, text_bytes: encoder.encode(run.answer.slice(offset)).length })
        }
        if (offset === 0 && run.answer.length) publish()
        else render()
      } else {
        const status = count(data.status)
        const ms = count(data.ms)
        if (!status || status < 100 || status > 599 || ms === undefined || typeof data.request_id !== 'string') {
          throw new InvalidEvent()
        }
        run.status = status
        run.total_ms = ms
        if (data.timings) run.timings = read_timings(data.timings)
        if (/^chatcmpl-[a-f0-9]{32}$/i.test(data.request_id)) run.request_id = data.request_id
        if (status < 200 || status >= 300) run.error ??= 'request_failed'
        run.state = run.error ? 'failed' : 'success'
        return
      }
    }
    run.error = 'stream_interrupted'
  } catch (err) {
    run.error = err instanceof SyntaxError || err instanceof InvalidEvent
      ? 'invalid_event' : connected ? 'stream_interrupted' : 'network_error'
  } finally {
    clearInterval(timer)
    if (pending !== undefined) cancelAnimationFrame(pending)
    run.client_total_ms = elapsed()
    run.chunk_samples = samples
    if (run.state === 'running') {
      run.total_ms = elapsed()
      run.state = signal.aborted ? 'cancelled' : 'failed'
      if (signal.aborted) run.error = undefined
    }
    update(run)
  }
}

export function export_debug(run: DebugRun) {
  const { state, stream, status, first_text_ms, total_ms, chunks, usage, error, trace } = run
  const report = {
    model: /^[a-z0-9][a-z0-9._:/@+-]{0,127}$/i.test(run.model) ? run.model : null,
    started_at: run.started_at,
    request_id: run.request_id,
    state, stream, status, first_text_ms, total_ms, chunks, usage, error, trace,
    client_first_text_ms: run.client_first_text_ms, client_last_text_ms: run.client_last_text_ms,
    client_total_ms: run.client_total_ms, text_chunks: run.text_chunks, heartbeats: run.heartbeats,
    timings: run.timings,
    chunk_samples: run.chunk_samples
  }
  const blob = new Blob([JSON.stringify(report, null, 2)], { type: 'application/json' })
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = `debug-${Date.now()}.json`
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}
