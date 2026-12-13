import type {
  AccountItem,
  ApiKeyItem,
  AuthStatus,
  CreateKeyResponse,
  KeysListResponse,
  OAuthStartPayload,
  OAuthStartResponse,
  OAuthSubmitPayload,
  OAuthSubmitResponse,
  OverviewData,
  ProxyAssignResult,
  ProxyBatchImportResult,
  ProxyImportFailure,
  ProxyItem,
  ProxyTestSummary,
  RefreshAllResult,
  StaticKeyInfo
} from './types'

export class ApiError extends Error {
  status: number

  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

const WRITE_METHODS = new Set(['POST', 'PUT', 'PATCH', 'DELETE'])

async function api_fetch<T>(path: string, init: RequestInit = {}): Promise<T> {
  const method = (init.method ?? 'GET').toUpperCase()
  const headers = new Headers(init.headers)
  if (WRITE_METHODS.has(method)) {
    headers.set('X-Requested-With', 'fetch')
  }
  if (init.body !== undefined && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }

  const response = await fetch(path, {
    ...init,
    method,
    headers,
    credentials: 'same-origin'
  })

  const raw_text = await response.text()
  let parsed: unknown = null
  if (raw_text) {
    try {
      parsed = JSON.parse(raw_text)
    } catch {
      parsed = null
    }
  }

  if (!response.ok) {
    const err_obj = parsed as Record<string, unknown> | null
    const nested_err =
      err_obj && err_obj.error && typeof err_obj.error === 'object'
        ? (err_obj.error as Record<string, unknown>)
        : null
    const message =
      (nested_err && typeof nested_err.message === 'string' && nested_err.message) ||
      (err_obj && typeof err_obj.error === 'string' && err_obj.error) ||
      (err_obj && typeof err_obj.message === 'string' && err_obj.message) ||
      raw_text ||
      `请求失败 ${response.status}`
    throw new ApiError(response.status, message)
  }

  return parsed as T
}

function normalize_account(raw: Record<string, unknown>): AccountItem {
  const disabled_val =
    typeof raw.disabled === 'boolean'
      ? raw.disabled
      : typeof raw.enabled === 'boolean'
        ? !raw.enabled
        : false

  return {
    id: Number(raw.id ?? 0),
    email: String(raw.email ?? ''),
    display_name: String(raw.display_name ?? ''),
    provider: String(raw.provider ?? ''),
    build_stage: String(raw.build_stage ?? raw.stage ?? ''),
    region: String(raw.region ?? ''),
    expires_at: Number(raw.expires_at ?? 0),
    last_used_at: Number(raw.last_used_at ?? 0),
    use_count: Number(raw.use_count ?? 0),
    disabled: disabled_val,
    last_error: String(raw.last_error ?? ''),
    proxy_id: Number(raw.proxy_id ?? 0),
    proxy_label: String(raw.proxy_label ?? '')
  }
}

function normalize_proxy(raw: Record<string, unknown>): ProxyItem {
  const enabled_val =
    typeof raw.enabled === 'boolean'
      ? raw.enabled
      : typeof raw.disabled === 'boolean'
        ? !raw.disabled
        : true

  return {
    id: Number(raw.id ?? 0),
    name: String(raw.name ?? ''),
    masked_url: String(raw.masked_url ?? raw.url ?? ''),
    enabled: enabled_val,
    bound_count: Number(raw.bound_count ?? raw.account_count ?? 0),
    last_latency_ms: Number(raw.latency_ms ?? raw.last_latency_ms ?? 0),
    last_checked_at: Number(raw.last_checked_at ?? raw.last_tested_at ?? 0),
    last_error: String(raw.last_error ?? ''),
    created_at: raw.created_at !== undefined ? Number(raw.created_at) : undefined,
    updated_at: raw.updated_at !== undefined ? Number(raw.updated_at) : undefined
  }
}

function normalize_api_key(raw: Record<string, unknown>): ApiKeyItem {
  const enabled_val =
    typeof raw.enabled === 'boolean'
      ? raw.enabled
      : typeof raw.disabled === 'boolean'
        ? !raw.disabled
        : true

  return {
    id: Number(raw.id ?? 0),
    name: String(raw.name ?? ''),
    prefix: String(raw.key_prefix ?? raw.prefix ?? raw.masked_key ?? ''),
    enabled: enabled_val,
    use_count: Number(raw.use_count ?? 0),
    last_used_at: Number(raw.last_used_at ?? 0),
    created_at: Number(raw.created_at ?? 0)
  }
}

export async function get_auth_status(signal?: AbortSignal): Promise<AuthStatus> {
  const data = await api_fetch<Record<string, unknown>>('/admin/api/auth/status', { signal })
  return {
    initialized: Boolean(data.initialized ?? data.has_admin ?? false),
    authenticated: Boolean(data.authenticated ?? data.logged_in ?? false),
    username: typeof data.username === 'string' ? data.username : undefined
  }
}

export async function setup_admin(password: string, username?: string): Promise<void> {
  await api_fetch<unknown>('/admin/api/auth/setup', {
    method: 'POST',
    body: JSON.stringify({ password, username: username || 'admin' })
  })
}

export async function login_admin(password: string, username?: string): Promise<void> {
  await api_fetch<unknown>('/admin/api/auth/login', {
    method: 'POST',
    body: JSON.stringify({ password, username: username || 'admin' })
  })
}

export async function logout_admin(): Promise<void> {
  await api_fetch<unknown>('/admin/api/auth/logout', {
    method: 'POST',
    body: JSON.stringify({})
  })
}

export async function change_admin_password(
  current_password: string,
  new_password: string
): Promise<void> {
  await api_fetch<unknown>('/admin/api/auth/password', {
    method: 'POST',
    body: JSON.stringify({
      current_password,
      old_password: current_password,
      new_password
    })
  })
}

export async function list_accounts(signal?: AbortSignal): Promise<AccountItem[]> {
  const data = await api_fetch<unknown>('/admin/api/accounts', { signal })
  const list = Array.isArray(data)
    ? data
    : Array.isArray((data as Record<string, unknown>)?.accounts)
      ? ((data as Record<string, unknown>).accounts as unknown[])
      : Array.isArray((data as Record<string, unknown>)?.items)
        ? ((data as Record<string, unknown>).items as unknown[])
        : []
  return list.map((item) => normalize_account(item as Record<string, unknown>))
}

export async function refresh_account(id: number): Promise<AccountItem | null> {
  const data = await api_fetch<Record<string, unknown> | null>(`/admin/api/accounts/${id}/refresh`, {
    method: 'POST',
    body: JSON.stringify({})
  })
  if (data && typeof data.id !== 'undefined') {
    return normalize_account(data)
  }
  if (data && data.account && typeof data.account === 'object') {
    return normalize_account(data.account as Record<string, unknown>)
  }
  return null
}

export async function refresh_all_accounts(): Promise<RefreshAllResult> {
  const data = await api_fetch<Record<string, unknown> | null>('/admin/api/accounts/refresh-all', {
    method: 'POST',
    body: JSON.stringify({})
  })
  const results = Array.isArray(data?.results) ? data.results : []
  let failed = 0
  for (const item of results) {
    if (
      item &&
      typeof item === 'object' &&
      'error' in item &&
      Boolean((item as Record<string, unknown>).error)
    ) {
      failed += 1
    }
  }
  return {
    total: results.length,
    failed
  }
}

export async function toggle_account(id: number): Promise<AccountItem | null> {
  const data = await api_fetch<Record<string, unknown> | null>(`/admin/api/accounts/${id}/toggle`, {
    method: 'POST',
    body: JSON.stringify({})
  })
  if (data && typeof data.id !== 'undefined') {
    return normalize_account(data)
  }
  if (data && data.account && typeof data.account === 'object') {
    return normalize_account(data.account as Record<string, unknown>)
  }
  return null
}

export async function delete_account(id: number): Promise<void> {
  await api_fetch<unknown>(`/admin/api/accounts/${id}`, {
    method: 'DELETE'
  })
}

export async function start_oauth(payload: OAuthStartPayload): Promise<OAuthStartResponse> {
  const data = await api_fetch<Record<string, unknown>>('/admin/api/accounts/oauth/start', {
    method: 'POST',
    body: JSON.stringify(payload)
  })
  return {
    flow_id: String(data.flow_id ?? data.session_id ?? ''),
    discovery_url: String(data.discovery_url ?? data.authorize_url ?? data.url ?? ''),
    redirect_uri: typeof data.redirect_uri === 'string' ? data.redirect_uri : undefined,
    status: typeof data.status === 'string' ? data.status : undefined,
    message: typeof data.message === 'string' ? data.message : undefined
  }
}

export async function submit_oauth(payload: OAuthSubmitPayload): Promise<OAuthSubmitResponse> {
  const data = await api_fetch<Record<string, unknown>>('/admin/api/accounts/oauth/submit', {
    method: 'POST',
    body: JSON.stringify({
      flow_id: payload.flow_id,
      callback_url: payload.callback_url
    })
  })
  return {
    status: String(data.status ?? ''),
    discovery_url:
      typeof data.discovery_url === 'string'
        ? data.discovery_url
        : typeof data.authorize_url === 'string'
          ? data.authorize_url
          : typeof data.url === 'string'
            ? data.url
            : undefined,
    redirect_uri: typeof data.redirect_uri === 'string' ? data.redirect_uri : undefined,
    message: typeof data.message === 'string' ? data.message : undefined,
    account:
      data.account && typeof data.account === 'object'
        ? normalize_account(data.account as Record<string, unknown>)
        : undefined
  }
}

export async function list_keys(signal?: AbortSignal): Promise<KeysListResponse> {
  const data = await api_fetch<Record<string, unknown>>('/admin/api/keys', { signal })
  const raw_static = Array.isArray(data.static_keys) ? data.static_keys : []
  const static_keys: StaticKeyInfo[] = raw_static.map((item) => {
    if (typeof item === 'string') {
      return { prefix: item, source: 'config.json' }
    }
    const obj = item as Record<string, unknown>
    return {
      prefix: String(obj.prefix ?? obj.masked ?? ''),
      source: typeof obj.source === 'string' ? obj.source : 'config.json'
    }
  })

  const raw_dynamic = Array.isArray(data.dynamic_keys)
    ? data.dynamic_keys
    : Array.isArray(data.keys)
      ? data.keys
      : Array.isArray(data.items)
        ? data.items
        : []

  return {
    static_keys,
    dynamic_keys: raw_dynamic.map((item) => normalize_api_key(item as Record<string, unknown>))
  }
}

export async function create_key(name: string): Promise<CreateKeyResponse> {
  const data = await api_fetch<Record<string, unknown>>('/admin/api/keys', {
    method: 'POST',
    body: JSON.stringify({ name })
  })
  const raw_key =
    data.key && typeof data.key === 'object'
      ? (data.key as Record<string, unknown>)
      : data
  return {
    key: normalize_api_key(raw_key),
    plaintext: String(data.plaintext_key ?? data.plaintext ?? data.raw_key ?? data.token ?? '')
  }
}

export async function toggle_key(id: number): Promise<ApiKeyItem | null> {
  const data = await api_fetch<Record<string, unknown> | null>(`/admin/api/keys/${id}/toggle`, {
    method: 'POST',
    body: JSON.stringify({})
  })
  if (data && typeof data.id !== 'undefined') {
    return normalize_api_key(data)
  }
  if (data && data.key && typeof data.key === 'object') {
    return normalize_api_key(data.key as Record<string, unknown>)
  }
  return null
}

export async function delete_key(id: number): Promise<void> {
  await api_fetch<unknown>(`/admin/api/keys/${id}`, {
    method: 'DELETE'
  })
}

export async function get_overview(signal?: AbortSignal): Promise<OverviewData> {
  const data = await api_fetch<Record<string, unknown>>('/admin/api/overview', { signal })
  const service =
    data.service && typeof data.service === 'object'
      ? (data.service as Record<string, unknown>)
      : data
  const addr = String(service.addr ?? data.addr ?? ':8080')
  const colon_idx = addr.lastIndexOf(':')
  const raw_host = colon_idx >= 0 ? addr.slice(0, colon_idx).trim() : addr.trim()
  const raw_port = colon_idx >= 0 ? addr.slice(colon_idx + 1).trim() : ''
  const port = String(service.port ?? data.port ?? (raw_port || '8080'))
  const host =
    !raw_host || raw_host === '0.0.0.0' || raw_host === '::' || raw_host === '[::]'
      ? '127.0.0.1'
      : raw_host
  const computed_base_url = `http://${host}:${port}/v1`
  const raw_base_url =
    typeof service.base_url === 'string' && service.base_url
      ? service.base_url
      : typeof data.base_url === 'string' && data.base_url
        ? data.base_url
        : computed_base_url
  const models_source = Array.isArray(service.models)
    ? service.models
    : Array.isArray(data.models)
      ? data.models
      : []
  return {
    addr,
    port,
    models: models_source.map(String),
    default_model: String(service.default_model ?? data.default_model ?? ''),
    session_reuse: Boolean(service.session_reuse ?? data.session_reuse ?? false),
    session_ttl: String(service.session_ttl ?? data.session_ttl ?? ''),
    keep_sessions: Boolean(service.keep_sessions ?? data.keep_sessions ?? false),
    request_timeout: String(service.request_timeout ?? data.request_timeout ?? ''),
    refresh_before: String(service.refresh_before ?? data.refresh_before ?? ''),
    max_attempts: Number(service.max_attempts ?? data.max_attempts ?? 0),
    base_url: raw_base_url,
    auto_refresh_enabled: Boolean(
      service.auto_refresh_enabled ?? data.auto_refresh_enabled ?? false
    ),
    auto_refresh_interval: String(
      service.auto_refresh_interval ?? data.auto_refresh_interval ?? ''
    ),
    complete_grace: String(service.complete_grace ?? data.complete_grace ?? ''),
    proxy_strict_isolation: Boolean(
      service.proxy_strict_isolation ?? data.proxy_strict_isolation ?? false
    )
  }
}

export async function list_proxies(signal?: AbortSignal): Promise<ProxyItem[]> {
  const data = await api_fetch<unknown>('/admin/api/proxies', { signal })
  const list = Array.isArray(data)
    ? data
    : Array.isArray((data as Record<string, unknown>)?.proxies)
      ? ((data as Record<string, unknown>).proxies as unknown[])
      : Array.isArray((data as Record<string, unknown>)?.items)
        ? ((data as Record<string, unknown>).items as unknown[])
        : []
  return list.map((item) => normalize_proxy(item as Record<string, unknown>))
}

export async function batch_import_proxies(raw_text: string): Promise<ProxyBatchImportResult> {
  const data = await api_fetch<Record<string, unknown>>('/admin/api/proxies/batch', {
    method: 'POST',
    body: JSON.stringify({
      raw: raw_text,
      text: raw_text
    })
  })
  const raw_proxies = Array.isArray(data.proxies) ? data.proxies : []
  const proxies = raw_proxies.map((item) => normalize_proxy(item as Record<string, unknown>))
  const raw_failed = Array.isArray(data.failed)
    ? data.failed
    : Array.isArray(data.errors)
      ? data.errors
      : []
  const failed: ProxyImportFailure[] = raw_failed.map((item) => {
    if (typeof item === 'string') {
      return { line: '', error: item }
    }
    const obj = item as Record<string, unknown>
    return {
      line: String(obj.line ?? obj.raw ?? obj.input ?? ''),
      error: String(obj.reason ?? obj.error ?? obj.message ?? '格式无效')
    }
  })
  const imported = Number(data.imported ?? data.created ?? data.added ?? proxies.length)
  const skipped = Number(data.skipped ?? data.duplicates ?? 0)
  const total = Number(data.total ?? imported + skipped + failed.length)
  return {
    total,
    imported,
    skipped,
    failed,
    proxies
  }
}

function validate_proxy_ids(ids: number[]) {
  if (!ids.length || ids.some((id) => !Number.isSafeInteger(id) || id <= 0)) {
    throw new Error('请选择有效的代理节点')
  }
}

export async function delete_failed_proxies(ids: number[]) {
  validate_proxy_ids(ids)
  const data = await api_fetch<{
    deleted: number
    skipped: number
    proxies: Record<string, unknown>[]
  }>('/admin/api/proxies/delete-failed', {
    method: 'POST',
    body: JSON.stringify({ ids })
  })
  return {
    deleted: data.deleted,
    skipped: data.skipped,
    proxies: data.proxies.map(normalize_proxy)
  }
}

export async function test_proxies(ids?: number[]): Promise<ProxyTestSummary & { skipped: number }> {
  if (ids) validate_proxy_ids(ids)
  const data = await api_fetch<Record<string, unknown>>('/admin/api/proxies/test', {
    method: 'POST',
    body: JSON.stringify({ ids: ids ?? [] })
  })
  const raw_proxies = Array.isArray(data?.proxies) ? data.proxies : []
  const proxies = raw_proxies.map((item) => normalize_proxy(item as Record<string, unknown>))
  const passed = Number(data?.passed ?? 0)
  const failed = Number(data?.failed ?? 0)
  return {
    proxies,
    passed,
    failed,
    skipped: Number(data?.skipped ?? Math.max(0, (ids?.length ?? 0) - passed - failed))
  }
}

export async function assign_proxies(
  mode: 'unassigned' | 'all' = 'unassigned'
): Promise<ProxyAssignResult> {
  const data = await api_fetch<Record<string, unknown>>('/admin/api/proxies/assign', {
    method: 'POST',
    body: JSON.stringify({
      mode
    })
  })
  return {
    assigned: Number(data.assigned ?? data.updated ?? 0),
    total_accounts:
      data.total_accounts !== undefined ? Number(data.total_accounts) : undefined,
    skipped: data.skipped !== undefined ? Number(data.skipped) : undefined,
    message: typeof data.message === 'string' ? data.message : undefined
  }
}

export async function toggle_proxy(id: number): Promise<ProxyItem | null> {
  const data = await api_fetch<Record<string, unknown> | null>(`/admin/api/proxies/${id}/toggle`, {
    method: 'POST',
    body: JSON.stringify({})
  })
  if (data && typeof data.id !== 'undefined') {
    return normalize_proxy(data)
  }
  if (data && data.proxy && typeof data.proxy === 'object') {
    return normalize_proxy(data.proxy as Record<string, unknown>)
  }
  return null
}

export async function delete_proxy(id: number): Promise<void> {
  await api_fetch<unknown>(`/admin/api/proxies/${id}`, {
    method: 'DELETE'
  })
}

export async function bind_account_proxy(
  account_id: number,
  proxy_id: number
): Promise<AccountItem | null> {
  const data = await api_fetch<Record<string, unknown> | null>(
    `/admin/api/accounts/${account_id}/proxy`,
    {
      method: 'POST',
      body: JSON.stringify({ proxy_id })
    }
  )
  if (data && typeof data.id !== 'undefined') {
    return normalize_account(data)
  }
  if (data && data.account && typeof data.account === 'object') {
    return normalize_account(data.account as Record<string, unknown>)
  }
  return null
}
