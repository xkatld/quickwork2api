import { useState, type ComponentProps, type FormEvent, type ReactNode } from 'react'
import { Eye, EyeOff, Layers, Loader2, LogIn, UserPlus } from 'lucide-react'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { ApiError, login_admin, setup_admin } from '../api_client'

interface LoginViewProps {
  initialized: boolean
  on_authenticated: () => void
}

function AuthLayout({ children }: { children: ReactNode }) {
  return (
    <main className='grid min-h-svh place-items-center bg-muted/30'>
      <div className='mx-auto flex w-full max-w-md flex-col justify-center gap-6 px-4 py-8 sm:p-8'>
        <div className='flex items-center justify-center'>
          <div className='me-2 flex size-9 items-center justify-center rounded-lg bg-primary text-primary-foreground'>
            <Layers className='size-5' />
          </div>
          <h1 className='text-xl font-semibold tracking-tight'>QuickWork 2API</h1>
        </div>
        {children}
      </div>
    </main>
  )
}

function PasswordInput({ disabled, ...props }: Omit<ComponentProps<typeof Input>, 'type'>) {
  const [show_password, set_show_password] = useState(false)

  return (
    <div className='relative rounded-md'>
      <Input
        type={show_password ? 'text' : 'password'}
        className='pe-9'
        disabled={disabled}
        {...props}
      />
      <Button
        type='button'
        size='icon'
        variant='ghost'
        disabled={disabled}
        className='absolute inset-e-1 top-1/2 size-6 -translate-y-1/2 rounded-md text-muted-foreground'
        onClick={() => set_show_password((visible) => !visible)}
      >
        {show_password ? <Eye size={18} /> : <EyeOff size={18} />}
        <span className='sr-only'>{show_password ? '隐藏密码' : '显示密码'}</span>
      </Button>
    </div>
  )
}

function UserAuthForm({ initialized, on_authenticated }: LoginViewProps) {
  const [submitting, set_submitting] = useState(false)
  const [error_msg, set_error_msg] = useState('')
  const SubmitIcon = initialized ? LogIn : UserPlus

  async function handle_submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (submitting) return
    const data = new FormData(event.currentTarget)
    const username = String(data.get('username') ?? '').trim()
    const password = String(data.get('password') ?? '')
    if (password.length < 8) {
      set_error_msg('密码长度不能少于 8 位')
      return
    }
    if (!initialized && password !== data.get('confirm_password')) {
      set_error_msg('两次输入的密码不一致')
      return
    }

    set_error_msg('')
    set_submitting(true)
    try {
      const authenticate = initialized ? login_admin : setup_admin
      await authenticate(password, username)
      on_authenticated()
    } catch (err) {
      set_error_msg(err instanceof ApiError ? err.message : '请求失败，请检查服务是否正常运行')
    } finally {
      set_submitting(false)
    }
  }

  return (
    <form onSubmit={handle_submit} className='grid gap-4'>
      <div className='grid gap-2'>
        <Label htmlFor='login-username'>用户名</Label>
        <Input
          id='login-username'
          name='username'
          autoComplete='username'
          defaultValue='admin'
          disabled={submitting}
          required
        />
      </div>
      <div className='grid gap-2'>
        <Label htmlFor='login-password'>密码</Label>
        <PasswordInput
          id='login-password'
          name='password'
          autoComplete={initialized ? 'current-password' : 'new-password'}
          placeholder={initialized ? '请输入密码' : '至少 8 位字符'}
          disabled={submitting}
          required
        />
      </div>
      {!initialized ? (
        <div className='grid gap-2'>
          <Label htmlFor='login-confirm-password'>确认密码</Label>
          <PasswordInput
            id='login-confirm-password'
            name='confirm_password'
            autoComplete='new-password'
            placeholder='再次输入密码'
            disabled={submitting}
            required
          />
        </div>
      ) : null}
      {error_msg ? (
        <Alert variant='destructive'>
          <AlertDescription>{error_msg}</AlertDescription>
        </Alert>
      ) : null}
      <Button type='submit' className='mt-2' disabled={submitting}>
        {submitting ? <Loader2 className='animate-spin' /> : <SubmitIcon />}
        {initialized ? '登录' : '创建管理员并登录'}
      </Button>
    </form>
  )
}

export function LoginView(props: LoginViewProps) {
  return (
    <AuthLayout>
      <Card className='w-full max-w-sm self-center py-6'>
        <CardHeader>
          <CardTitle className='text-lg font-semibold tracking-tight'>
            {props.initialized ? '管理员登录' : '初始化管理员账号'}
          </CardTitle>
        </CardHeader>
        <CardContent>
          <UserAuthForm {...props} />
        </CardContent>
      </Card>
    </AuthLayout>
  )
}
