import { zodResolver } from '@hookform/resolvers/zod'
import { createRoute, redirect, useNavigate, Link } from '@tanstack/react-router'
import { useState, type ReactNode } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { BrandMark } from '@/components/layout/brand-mark'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { authStore, cadastrar, AuthError } from '@/lib/auth'
import { rootRoute } from '@/routes/root'

/** Chaves de erro do formulário — o zod guarda a chave, não o texto. */
type FormMessageKey =
  | 'signup.nameRequired'
  | 'signup.companyRequired'
  | 'signup.emailRequired'
  | 'signup.emailInvalid'
  | 'signup.passwordTooShort'

/**
 * O mínimo de 12 caracteres espelha `acesso.SenhaMinima` no servidor e o
 * `minLength` do contrato. Divergir aqui faria o formulário aceitar o que a API
 * recusa — e o erro chegaria como falha genérica, sem apontar o campo.
 */
const SENHA_MINIMA = 12

const cadastroFormSchema = z.object({
  name: z.string().trim().min(1, 'signup.nameRequired' satisfies FormMessageKey),
  company: z
    .string()
    .trim()
    .min(1, 'signup.companyRequired' satisfies FormMessageKey),
  email: z
    .string()
    .min(1, 'signup.emailRequired' satisfies FormMessageKey)
    .email('signup.emailInvalid' satisfies FormMessageKey),
  password: z
    .string()
    .min(SENHA_MINIMA, 'signup.passwordTooShort' satisfies FormMessageKey),
})

type CadastroForm = z.infer<typeof cadastroFormSchema>

export const cadastroRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/cadastro',
  beforeLoad: () => {
    // Já autenticado: não faz sentido ver o cadastro.
    if (authStore.isAuthenticated()) {
      throw redirect({ to: '/dashboard' })
    }
  },
  component: CadastroPage,
})

function CadastroPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [serverError, setServerError] = useState<string | null>(null)
  const [verSenha, setVerSenha] = useState(false)

  const [tamanhoSenha, setTamanhoSenha] = useState(0)

  const {
    register,
    handleSubmit,
    formState: { errors, isSubmitting },
  } = useForm<CadastroForm>({
    resolver: zodResolver(cadastroFormSchema),
    defaultValues: { name: '', company: '', email: '', password: '' },
  })

  // O tamanho vem do onChange do próprio campo, e não de `watch`: watch não é
  // memoizável e obriga a re-renderizar o formulário inteiro a cada tecla.
  const campoSenha = register('password')
  const senhaSuficiente = tamanhoSenha >= SENHA_MINIMA

  const onSubmit = handleSubmit(async (values) => {
    setServerError(null)
    try {
      await cadastrar(values)
      await navigate({ to: '/dashboard' })
    } catch (erro) {
      // 409 é "e-mail recusado" — a mesma frase que o servidor usa, e ela não
      // diz se o e-mail já existe. Qualquer outro status é falha nossa.
      setServerError(
        erro instanceof AuthError && erro.status === 409
          ? t('signup.rejected')
          : t('signup.failed'),
      )
    }
  })

  const nameError = errors.name?.message as FormMessageKey | undefined
  const companyError = errors.company?.message as FormMessageKey | undefined
  const emailError = errors.email?.message as FormMessageKey | undefined
  const passwordError = errors.password?.message as FormMessageKey | undefined

  return (
    <div className="min-h-dvh bg-background">
      <div className="mx-auto grid min-h-dvh w-full max-w-5xl grid-cols-1 items-stretch gap-0 lg:grid-cols-[minmax(0,1fr)_minmax(0,0.9fr)]">
        {/* ---------------------------------------------------- formulário */}
        <div className="flex flex-col justify-center px-6 py-12 sm:px-10">
          <div className="mx-auto w-full max-w-sm">
            <BrandMark comNome className="mb-8" />

            <h1 className="text-2xl font-bold tracking-tight">
              {t('signup.title')}
            </h1>
            <p className="mt-1.5 text-body text-muted-foreground">
              {t('signup.subtitle')}
            </p>

            {/*
              Form de verdade, com os tokens de autocomplete que o gerenciador
              de senha espera — `new-password` e não `current-password`, senão
              ele preenche a senha de outra conta em vez de sugerir uma nova.
            */}
            <form onSubmit={onSubmit} noValidate className="mt-7 flex flex-col gap-4">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="name">{t('signup.name')}</Label>
                <Input
                  id="name"
                  autoComplete="name"
                  autoFocus
                  placeholder={t('signup.namePlaceholder')}
                  aria-invalid={Boolean(nameError)}
                  {...register('name')}
                />
                {nameError ? <FieldError>{t(nameError)}</FieldError> : null}
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="company">{t('signup.company')}</Label>
                <Input
                  id="company"
                  autoComplete="organization"
                  placeholder={t('signup.companyPlaceholder')}
                  aria-invalid={Boolean(companyError)}
                  {...register('company')}
                />
                {companyError ? (
                  <FieldError>{t(companyError)}</FieldError>
                ) : null}
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="email">{t('signup.email')}</Label>
                <Input
                  id="email"
                  type="email"
                  autoComplete="username"
                  placeholder={t('signup.emailPlaceholder')}
                  aria-invalid={Boolean(emailError)}
                  {...register('email')}
                />
                {emailError ? <FieldError>{t(emailError)}</FieldError> : null}
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="password">{t('signup.password')}</Label>
                <div className="relative">
                  <Input
                    id="password"
                    type={verSenha ? 'text' : 'password'}
                    autoComplete="new-password"
                    className="pr-16"
                    placeholder={t('signup.passwordPlaceholder')}
                    aria-invalid={Boolean(passwordError)}
                    aria-describedby="dica-senha"
                    {...campoSenha}
                    onChange={(e) => {
                      void campoSenha.onChange(e)
                      setTamanhoSenha(e.target.value.length)
                    }}
                  />
                  <button
                    type="button"
                    onClick={() => setVerSenha((v) => !v)}
                    className="absolute inset-y-0 right-0 px-3 text-caption font-medium text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring rounded-r-md"
                  >
                    {verSenha ? t('signup.hidePassword') : t('signup.showPassword')}
                  </button>
                </div>
                {passwordError ? (
                  <FieldError>{t(passwordError)}</FieldError>
                ) : (
                  <p
                    id="dica-senha"
                    className={
                      senhaSuficiente
                        ? 'text-callout font-medium text-success'
                        : 'text-callout text-muted-foreground'
                    }
                  >
                    {senhaSuficiente
                      ? t('signup.passwordOk')
                      : t('signup.passwordHint')}
                  </p>
                )}
              </div>

              {serverError ? <FieldError>{serverError}</FieldError> : null}

              <Button type="submit" disabled={isSubmitting} className="mt-1">
                {isSubmitting ? t('signup.submitting') : t('signup.submit')}
              </Button>
            </form>

            <p className="mt-5 text-callout text-muted-foreground">
              {t('signup.haveAccount')}{' '}
              <Link
                to="/login"
                className="font-medium text-foreground underline underline-offset-2"
              >
                {t('signup.signIn')}
              </Link>
            </p>

            {/*
              A garantia que responde ao medo real de quem compra: não é a IA
              responder mal, é ela não saber a hora de parar.
            */}
            <p className="mt-8 border-t border-border pt-5 text-callout leading-relaxed text-muted-foreground">
              {t('signup.safety')}
            </p>
          </div>
        </div>

        {/* ------------------------------------------------------- promessa
            Some no celular: numa tela pequena, o que importa é o formulário, e
            empurrar a promessa para cima dele afastaria o campo do polegar. */}
        <aside className="hidden flex-col justify-center border-l border-border bg-muted/40 px-10 py-12 lg:flex">
          <span className="inline-flex w-fit items-center rounded-full bg-primary-subtle px-2.5 py-1 text-caption font-medium text-primary">
            {t('signup.trialBadge')}
          </span>

          <h2 className="mt-5 text-title font-bold tracking-tight">
            {t('signup.promiseTitle')}
          </h2>
          <p className="mt-2 max-w-[38ch] text-body leading-relaxed text-muted-foreground">
            {t('signup.promiseLead')}
          </p>

          <h3 className="mt-9 text-caption font-medium text-muted-foreground">
            {t('signup.stepsTitle')}
          </h3>
          <ol className="mt-4 flex flex-col gap-4">
            <Passo n={1} titulo={t('signup.step1')} detalhe={t('signup.step1Detail')} />
            <Passo n={2} titulo={t('signup.step2')} detalhe={t('signup.step2Detail')} />
            <Passo n={3} titulo={t('signup.step3')} detalhe={t('signup.step3Detail')} />
          </ol>

          <p className="mt-8 max-w-[40ch] rounded-lg border border-border bg-card px-4 py-3 text-callout leading-relaxed text-muted-foreground">
            {t('signup.soloNote')}
          </p>
        </aside>
      </div>
    </div>
  )
}

function Passo({
  n,
  titulo,
  detalhe,
}: {
  n: number
  titulo: string
  detalhe: string
}) {
  return (
    <li className="flex gap-3">
      <span className="mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-border bg-card text-caption font-semibold tabular-nums text-muted-foreground">
        {n}
      </span>
      <div>
        <p className="text-body font-semibold leading-snug">{titulo}</p>
        <p className="mt-0.5 max-w-[36ch] text-callout leading-relaxed text-muted-foreground">
          {detalhe}
        </p>
      </div>
    </li>
  )
}

function FieldError({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="text-callout font-medium text-destructive">
      {children}
    </p>
  )
}
