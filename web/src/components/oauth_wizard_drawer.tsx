import { useState, type FormEvent } from 'react'
import { Check, Copy, Loader2 } from 'lucide-react'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Textarea } from '@/components/ui/textarea'
import { ApiError, start_oauth, submit_oauth } from '../api_client'
import { PROVIDER_LABELS, STAGE_LABELS, copy_text } from '../format_utils'
import type { OAuthStartResponse, ProxyItem } from '../types'

interface OAuthWizardDrawerProps {
  proxies?: ProxyItem[]
  on_close: () => void
  on_completed: () => void
  on_unauthorized: () => void
}

interface SelectFieldProps {
  id: string
  label: string
  options: [string, string][]
  value: string
  on_change: (value: string) => void
  disabled: boolean
}

function SelectField({ id, label, options, value, on_change, disabled }: SelectFieldProps) {
  return (
    <div className='grid gap-2'>
      <Label htmlFor={id}>{label}</Label>
      <Select value={value} onValueChange={on_change} disabled={disabled}>
        <SelectTrigger className='w-full' id={id}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {options.map(([key, text]) => (
            <SelectItem key={key} value={key}>{text}</SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

function normalize_oauth_hint(message: string | undefined, fallback: string) {
  const trimmed = message?.trim()
  return trimmed && /[\u4e00-\u9fa5]/.test(trimmed) ? trimmed : fallback
}

export function OAuthWizardDrawer({
  proxies = [],
  on_close,
  on_completed,
  on_unauthorized,
}: OAuthWizardDrawerProps) {
  const [provider, set_provider] = useState('social')
  const [stage, set_stage] = useState('prod')
  const [region, set_region] = useState('')
  const [proxy_id, set_proxy_id] = useState('0')
  const [flow, set_flow] = useState<OAuthStartResponse | null>(null)
  const [configuring, set_configuring] = useState(true)
  const [callback_url, set_callback_url] = useState('')
  const [copied, set_copied] = useState(false)
  const [loading, set_loading] = useState(false)
  const [error_msg, set_error_msg] = useState('')

  const proxy_options: [string, string][] = [['0', '直连，不使用代理']]
  for (const proxy of proxies) {
    if (proxy.enabled) {
      proxy_options.push([String(proxy.id), proxy.name || proxy.masked_url || `代理 ${proxy.id}`])
    }
  }

  function show_authorization(next_flow: OAuthStartResponse, fallback: string) {
    set_flow({ ...next_flow, message: normalize_oauth_hint(next_flow.message, fallback) })
    set_callback_url('')
    set_copied(false)
    set_configuring(false)
  }

  async function generate_link() {
    const response = await start_oauth({
      provider,
      stage,
      region: region.trim() || undefined,
      proxy_id: Number(proxy_id) > 0 ? Number(proxy_id) : undefined,
    })
    show_authorization(response, '在浏览器中打开授权链接并登录，再粘贴跳转后的完整地址。')
  }

  async function submit_callback(current: OAuthStartResponse) {
    const response = await submit_oauth({
      flow_id: current.flow_id,
      callback_url: callback_url.trim(),
    })
    if (response.status === 'completed') {
      on_completed()
      return
    }
    if (response.status === 'need_authorize') {
      show_authorization({
        flow_id: current.flow_id,
        discovery_url: response.discovery_url || current.discovery_url,
        redirect_uri: response.redirect_uri || current.redirect_uri,
        message: response.message,
      }, '需要二次授权。请打开更新后的链接，完成授权后粘贴最终回调地址。')
      return
    }
    set_flow({ ...current, message: response.message || `当前状态：${response.status}` })
  }

  async function handle_submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (loading) return
    if (!configuring && !callback_url.trim()) {
      set_error_msg('请粘贴回调地址')
      return
    }
    set_error_msg('')
    set_loading(true)
    try {
      if (configuring || !flow) await generate_link()
      else await submit_callback(flow)
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        on_unauthorized()
        return
      }
      const fallback = configuring ? '生成授权链接失败' : '提交回调地址失败'
      set_error_msg(err instanceof Error ? err.message : fallback)
    } finally {
      set_loading(false)
    }
  }

  async function handle_copy_url() {
    if (!flow) return
    const ok = await copy_text(flow.discovery_url)
    set_copied(ok)
    set_error_msg(ok ? '' : '复制失败，请手动选中并复制链接')
  }

  function change_step() {
    if (!flow) {
      on_close()
      return
    }
    set_error_msg('')
    set_configuring(!configuring)
  }

  return (
    <Sheet open onOpenChange={(open) => { if (!open && !loading) on_close() }}>
      <SheetContent className='w-full gap-0 sm:max-w-md'>
        <SheetHeader className='border-b px-6 py-5 pe-10'>
          <SheetTitle>{configuring ? '1 / 2　配置账号' : '2 / 2　完成授权'}</SheetTitle>
          <SheetDescription aria-live='polite' className={configuring ? 'sr-only' : undefined}>
            {configuring ? '添加账号' : flow?.message}
          </SheetDescription>
        </SheetHeader>
        <form onSubmit={handle_submit} className='flex min-h-0 flex-1 flex-col'>
          <div className='flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto p-5 sm:p-6'>
            {configuring || !flow ? (
              <>
                <SelectField
                  id='oauth-provider'
                  label='账号类型'
                  options={Object.entries(PROVIDER_LABELS)}
                  value={provider}
                  on_change={set_provider}
                  disabled={loading}
                />
                <SelectField
                  id='oauth-stage'
                  label='环境'
                  options={Object.entries(STAGE_LABELS)}
                  value={stage}
                  on_change={set_stage}
                  disabled={loading}
                />
                <div className='grid gap-2'>
                  <Label htmlFor='oauth-region'>区域前缀</Label>
                  <Input
                    id='oauth-region'
                    value={region}
                    onChange={(event) => set_region(event.target.value)}
                    placeholder='例如 us-east-1'
                    disabled={loading}
                    aria-describedby='region-hint'
                  />
                  <p id='region-hint' className='text-sm text-muted-foreground'>
                    可选，个人社交账号无需填写。
                  </p>
                </div>
                <SelectField
                  id='oauth-proxy'
                  label='家宽代理'
                  options={proxy_options}
                  value={proxy_id}
                  on_change={set_proxy_id}
                  disabled={loading}
                />
              </>
            ) : (
              <>
                <div className='grid gap-2'>
                  <div className='flex items-center justify-between'>
                    <Label htmlFor='oauth-link'>授权链接</Label>
                    <Button type='button' variant='outline' size='sm' onClick={handle_copy_url} disabled={loading}>
                      {copied ? <Check /> : <Copy />}
                      {copied ? '已复制' : '复制链接'}
                    </Button>
                  </div>
                  <Textarea
                    id='oauth-link'
                    className='field-sizing-fixed h-24 resize-none bg-muted font-mono text-xs break-all select-all'
                    value={flow.discovery_url}
                    onFocus={(event) => event.currentTarget.select()}
                    readOnly
                  />
                </div>
                <div className='grid gap-2'>
                  <Label htmlFor='oauth-callback-url'>回调地址</Label>
                  <Textarea
                    id='oauth-callback-url'
                    className='field-sizing-fixed h-28 font-mono text-sm break-all'
                    value={callback_url}
                    onChange={(event) => set_callback_url(event.target.value)}
                    placeholder='粘贴浏览器跳转后的完整地址'
                    disabled={loading}
                    spellCheck={false}
                  />
                  {flow.redirect_uri ? (
                    <p className='text-xs break-all text-muted-foreground select-all'>预期回调地址：{flow.redirect_uri}</p>
                  ) : null}
                </div>
              </>
            )}
            {error_msg ? (
              <Alert variant='destructive'>
                <AlertDescription>{error_msg}</AlertDescription>
              </Alert>
            ) : null}
          </div>
          <SheetFooter className='flex-row flex-wrap justify-end border-t px-5 pb-[max(1rem,env(safe-area-inset-bottom))] sm:px-6'>
            <Button type='button' variant='outline' onClick={change_step} disabled={loading}>
              {flow ? configuring ? '返回授权' : '修改配置' : '取消'}
            </Button>
            <Button type='submit' disabled={loading || (!configuring && !callback_url.trim())}>
              {loading ? <Loader2 className='animate-spin' /> : null}
              {configuring ? flow ? '重新生成授权链接' : '生成授权链接' : '提交回调地址'}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
