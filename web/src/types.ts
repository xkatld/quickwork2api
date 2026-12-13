export type NavTab = 'accounts' | 'proxies' | 'keys' | 'overview' | 'debug'

export type AccountFilter = 'all' | 'healthy' | 'expiring' | 'expired' | 'disabled'

export interface AuthStatus {
  initialized: boolean
  authenticated: boolean
  username?: string
}

export interface AccountItem {
  id: number
  email: string
  display_name: string
  provider: string
  build_stage: string
  region: string
  expires_at: number
  last_used_at: number
  use_count: number
  disabled: boolean
  last_error: string
  proxy_id: number
  proxy_label: string
}

export interface OAuthStartPayload {
  provider: string
  stage: string
  region?: string
  proxy_id?: number
}

export interface OAuthStartResponse {
  flow_id: string
  discovery_url: string
  redirect_uri?: string
  status?: string
  message?: string
}

export interface OAuthSubmitPayload {
  flow_id: string
  callback_url: string
}

export interface OAuthSubmitResponse {
  status: 'need_authorize' | 'completed' | string
  discovery_url?: string
  redirect_uri?: string
  message?: string
  account?: AccountItem
}

export interface StaticKeyInfo {
  prefix: string
  source?: string
}

export interface ApiKeyItem {
  id: number
  name: string
  prefix: string
  enabled: boolean
  use_count: number
  last_used_at: number
  created_at: number
}

export interface KeysListResponse {
  static_keys: StaticKeyInfo[]
  dynamic_keys: ApiKeyItem[]
}

export interface CreateKeyResponse {
  key: ApiKeyItem
  plaintext: string
}

export interface OverviewData {
  addr: string
  port: string
  models: string[]
  default_model: string
  session_reuse: boolean
  session_ttl: string
  keep_sessions: boolean
  request_timeout: string
  refresh_before: string
  max_attempts: number
  base_url: string
  auto_refresh_enabled: boolean
  auto_refresh_interval: string
  complete_grace: string
  proxy_strict_isolation: boolean
}

export interface RefreshAllResult {
  total: number
  failed: number
}

export interface ProxyItem {
  id: number
  name: string
  masked_url: string
  enabled: boolean
  bound_count: number
  last_latency_ms: number
  last_checked_at: number
  last_error: string
  created_at?: number
  updated_at?: number
}

export interface ProxyImportFailure {
  line: string
  error: string
}

export interface ProxyBatchImportResult {
  total: number
  imported: number
  skipped: number
  failed: ProxyImportFailure[]
  proxies: ProxyItem[]
}

export interface ProxyTestSummary {
  proxies: ProxyItem[]
  passed: number
  failed: number
}

export interface ProxyAssignResult {
  assigned: number
  total_accounts?: number
  skipped?: number
  message?: string
}
