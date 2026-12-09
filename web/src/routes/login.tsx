import { zodResolver } from '@hookform/resolvers/zod'
import { createRoute, Link, redirect, useNavigate } from '@tanstack/react-router'
import { useState, type ReactNode } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { BrandMark } from '@/components/layout/brand-mark'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { authStore, login } from '@/lib/auth'
import { rootRoute } from '@/routes/root'
import { loginSearchSchema } from '@/routes/search'

/** Chaves de erro do formulário — o zod guarda a chave, não o texto. */
type FormMessageKey =
  | 'auth.emailRequired'
  | 'auth.emailInvalid'
  | 'auth.passwordRequired'

const loginFormSchema = z.object({
  email: z
    .string()
    .min(1, 'auth.emailRequired' satisfies FormMessageKey)
    .email('auth.emailInvalid' satisfies FormMessageKey),
  // Só presença: o tamanho mínimo é regra do CADASTRO. Validar tamanho aqui
  // barraria no cliente uma senha antiga perfeitamente válida.
  password: z
    .string()
    .min(1, 'auth.passwordRequired' satisfies FormMessageKey),
})

type LoginForm = z.infer<typeof loginFormSchema>

/**
 * O `redirect` já passou pela regex do schema (só caminho interno). O cast é
 * necessário porque o TanStack Router tipa `to` contra as rotas conhecidas e
 * este valor só existe em runtime.
 */
const asRoutePath = (value: string | undefined) =>
  (value ?? '/dashboard') as '/dashboard'

export const loginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/login',
  validateSearch: loginSearchSchema,
  beforeLoad: ({ search }) => {
    // Já autenticado: não faz sentido ver o login.
    if (authStore.isAuthenticated()) {
      throw redirect({ to: asRoutePath(search.redirect) })
    }
  },
  component: LoginPage,
})

function LoginPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const search = loginRoute.useSearch()
  const [serverError, setServerError] = useState<string | null>(null)

  const {
    register,
    handleSubmit,
    formState: { errors, isSubmitting },
  } = useForm<LoginForm>({
    resolver: zodResolver(loginFormSchema),
    defaultValues: { email: '', password: '' },
  })

  const onSubmit = handleSubmit(async (values) => {
    setServerError(null)
    try {
      await login(values.email, values.password)
      await navigate({ to: asRoutePath(search.redirect) })
    } catch {
      // Mensagem genérica de propósito: não revelamos se o e-mail existe.
      setServerError(t('auth.invalidCredentials'))
    }
  })

  const emailError = errors.email?.message as FormMessageKey | undefined
  const passwordError = errors.password?.message as FormMessageKey | undefined

  return (
    <div className="flex min-h-dvh items-center justify-center bg-muted/40 p-4">
      <div className="flex w-full max-w-sm flex-col gap-6 rounded-lg border border-border bg-card p-6 shadow-sm">
        <div className="flex flex-col items-center gap-2 text-center">
          <BrandMark />
          <h1 className="text-lg font-semibold tracking-tight">
            {t('auth.title')}
          </h1>
          <p className="text-callout text-muted-foreground">
            {t('auth.subtitle')}
          </p>
        </div>

        {/*
          Lacuna 21: o v1 não usava <form> — sem autofill de gerenciador de
          senha, sem `autocomplete`, sem submit por Enter. Aqui é form de
          verdade, com os tokens de autocomplete que o navegador espera.
        */}
        <form onSubmit={onSubmit} noValidate className="flex flex-col gap-4">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="email">{t('auth.email')}</Label>
            <Input
              id="email"
              type="email"
              autoComplete="username"
              placeholder={t('auth.emailPlaceholder')}
              aria-invalid={Boolean(emailError)}
              {...register('email')}
            />
            {emailError ? <FieldError>{t(emailError)}</FieldError> : null}
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="password">{t('auth.password')}</Label>
            <Input
              id="password"
              type="password"
              autoComplete="current-password"
              placeholder={t('auth.passwordPlaceholder')}
              aria-invalid={Boolean(passwordError)}
              {...register('password')}
            />
            {passwordError ? <FieldError>{t(passwordError)}</FieldError> : null}
          </div>

          {serverError ? <FieldError>{serverError}</FieldError> : null}

          <Button type="submit" disabled={isSubmitting}>
            {isSubmitting ? t('auth.submitting') : t('auth.submit')}
          </Button>
        </form>

        {/*
          Lacunas 20, 22 e 31: nada de credenciais pré-preenchidas no bundle,
          nada de rodapé "protótipo navegável · dados fictícios", e nem
          "Esqueci minha senha" nem "Manter conectado" aparecem enquanto forem
          decorativos — as duas voltam na fase 1, com reset por e-mail real.
        */}
        <p className="text-center text-callout text-muted-foreground">
          {t('auth.noAccount')}{' '}
          <Link
            to="/cadastro"
            className="font-semibold text-foreground underline underline-offset-2"
          >
            {t('auth.goSignup')}
          </Link>
        </p>
      </div>
    </div>
  )
}

function FieldError({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="text-callout font-medium text-destructive">
      {children}
    </p>
  )
}
