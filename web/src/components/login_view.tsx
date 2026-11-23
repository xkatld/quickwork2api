import { useState, type FormEvent } from 'react'
import { ApiError, login_admin, setup_admin } from '../api_client'
import { BrandLogoIcon } from './nav_icons'

interface LoginViewProps {
  initialized: boolean
  on_authenticated: () => void
}

export function LoginView({ initialized, on_authenticated }: LoginViewProps) {
  const [username, set_username] = useState('admin')
  const [password, set_password] = useState('')
  const [confirm_password, set_confirm_password] = useState('')
  const [submitting, set_submitting] = useState(false)
  const [error_msg, set_error_msg] = useState('')

  async function handle_submit(event: FormEvent) {
    event.preventDefault()
    set_error_msg('')

    if (password.length < 8) {
      set_error_msg('密码长度不能少于 8 位')
      return
    }
    if (!initialized && password !== confirm_password) {
      set_error_msg('两次输入的密码不一致')
      return
    }

    set_submitting(true)
    try {
      if (initialized) {
        await login_admin(password, username.trim())
      } else {
        await setup_admin(password, username.trim())
      }
      on_authenticated()
    } catch (err) {
      if (err instanceof ApiError) {
        set_error_msg(err.message)
      } else {
        set_error_msg('请求失败，请检查服务是否正常运行')
      }
    } finally {
      set_submitting(false)
    }
  }

  return (
    <main className="login-stage">
      <section className="login-card">
        <div className="login-brand">
          <BrandLogoIcon size={30} />
          <div>
            <div className="login-brand-name">QuickWork 2API</div>
            <div className="login-brand-tag">管理控制台</div>
          </div>
        </div>
        <h1 className="page-title">
          {initialized ? '管理员身份验证' : '初始化管理员账号'}
        </h1>
        <p className="page-desc">
          {initialized
            ? '输入管理员凭据以管理上游账号池与 API 密钥。'
            : '首次启动需设置管理员密码，密码长度不少于 8 位。'}
        </p>

        {error_msg ? <div className="banner banner-error" style={{ marginTop: 14 }}>{error_msg}</div> : null}

        <form onSubmit={handle_submit} style={{ marginTop: 18 }}>
          <div className="form-field">
            <label className="form-label" htmlFor="login-username">
              管理员用户名
            </label>
            <input
              id="login-username"
              className="input"
              type="text"
              autoComplete="username"
              value={username}
              onChange={(e) => set_username(e.target.value)}
              required
            />
          </div>

          <div className="form-field">
            <label className="form-label" htmlFor="login-password">
              密码
            </label>
            <input
              id="login-password"
              className="input"
              type="password"
              autoComplete={initialized ? 'current-password' : 'new-password'}
              value={password}
              onChange={(e) => set_password(e.target.value)}
              placeholder="至少 8 位字符"
              required
            />
          </div>

          {!initialized ? (
            <div className="form-field">
              <label className="form-label" htmlFor="login-confirm-password">
                确认密码
              </label>
              <input
                id="login-confirm-password"
                className="input"
                type="password"
                autoComplete="new-password"
                value={confirm_password}
                onChange={(e) => set_confirm_password(e.target.value)}
                placeholder="再次输入密码"
                required
              />
            </div>
          ) : null}

          <button
            type="submit"
            className="btn btn-primary"
            style={{ width: '100%', marginTop: 8, minHeight: 42 }}
            disabled={submitting}
          >
            {submitting ? '正在提交...' : initialized ? '登录控制台' : '创建管理员并进入'}
          </button>
        </form>
      </section>
    </main>
  )
}
