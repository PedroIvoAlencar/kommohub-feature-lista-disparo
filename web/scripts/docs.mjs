// Monta a documentação pública da API em dist/docs, a partir do contrato.
//
// Entra no recorte o que um sistema de fora pode chamar: as operações que
// declaram apiKeyAuth (as mesmas que o servidor libera para chave — ele lê a
// marca do mesmo contrato) e as marcadas com x-doc-publica, como o webhook de
// automação. O resto da API é do painel e não aparece.
//
// Roda depois do vite build. O contrato mora fora de web/: no Dockerfile do
// painel ele é copiado para /api, e DOCS_OBRIGATORIA=1 faz a falta dele
// derrubar o build em vez de publicar um painel sem /docs.

import { copyFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { parse } from 'yaml'

const aqui = dirname(fileURLToPath(import.meta.url))
const origem = process.env.DOCS_SPEC ?? resolve(aqui, '../../api/openapi.yaml')
const destino = resolve(aqui, '../dist/docs')

if (!existsSync(origem)) {
  const msg = `docs: contrato não encontrado em ${origem}`
  if (process.env.DOCS_OBRIGATORIA === '1') {
    console.error(`${msg} — o build exige a documentação (DOCS_OBRIGATORIA=1).`)
    process.exit(1)
  }
  console.warn(`${msg}; /docs não foi gerada.`)
  process.exit(0)
}

const spec = parse(readFileSync(origem, 'utf8'))
const METODOS = ['get', 'put', 'post', 'delete', 'patch', 'head', 'options', 'trace']

const aceitaChave = (op) => (op.security ?? []).some((exigencia) => 'apiKeyAuth' in exigencia)
const ehPublica = (op) => aceitaChave(op) || op['x-doc-publica'] === true

// ---------------------------------------------------------------- operações

const paths = {}
for (const [caminho, item] of Object.entries(spec.paths)) {
  const novo = {}
  for (const metodo of METODOS) {
    const op = item[metodo]
    if (!op || !ehPublica(op)) continue
    // Na doc pública só existe a chave: o JWT é do painel. Os textos internos
    // (lacunas da v1, detalhes do painel) dão lugar aos x-doc-resumo e
    // x-doc-descricao quando a operação os tem; as marcas x-doc-* são
    // instrução para este script e não chegam ao leitor.
    const publica = { ...op, security: aceitaChave(op) ? [{ apiKeyAuth: [] }] : [] }
    if (op['x-doc-resumo']) publica.summary = op['x-doc-resumo']
    if (op['x-doc-descricao']) publica.description = op['x-doc-descricao']
    for (const chave of Object.keys(publica)) {
      if (chave.startsWith('x-doc-')) delete publica[chave]
    }
    novo[metodo] = publica
  }
  if (Object.keys(novo).length === 0) continue
  if (item.parameters) novo.parameters = item.parameters
  paths[caminho] = novo
}

// ---------------------------------------------------------------- componentes

// Só entram os componentes alcançáveis a partir das operações escolhidas — o
// contrato inteiro tem centenas de schemas que nada aqui usa.
const componentes = {}
const visitados = new Set()
const pendentes = []

function coletarRefs(no) {
  if (Array.isArray(no)) return no.forEach(coletarRefs)
  if (!no || typeof no !== 'object') return
  for (const [chave, valor] of Object.entries(no)) {
    if (chave === '$ref' && typeof valor === 'string' && valor.startsWith('#/components/')) {
      if (!visitados.has(valor)) {
        visitados.add(valor)
        pendentes.push(valor)
      }
    } else {
      coletarRefs(valor)
    }
  }
}

coletarRefs(paths)
while (pendentes.length > 0) {
  const ref = pendentes.pop()
  const [, , tipo, nome] = ref.split('/')
  const valor = spec.components?.[tipo]?.[nome]
  if (valor === undefined) throw new Error(`docs: ${ref} não existe no contrato`)
  componentes[tipo] ??= {}
  componentes[tipo][nome] = valor
  coletarRefs(valor)
}
componentes.securitySchemes = { apiKeyAuth: spec.components.securitySchemes.apiKeyAuth }

// ---------------------------------------------------------------- tags

const tagsUsadas = new Set(
  Object.values(paths).flatMap((item) =>
    METODOS.flatMap((m) => (item[m]?.tags ?? [])),
  ),
)
// As tags do contrato descrevem o painel inteiro (reordenação de etapas,
// pausar e assumir, histórico de execuções). Aqui cada seção diz só o que a
// chave alcança; o x-displayName é o nome que o Scalar mostra.
const SECOES = {
  pipelines: ['Funis e etapas', 'Funis e etapas da conta — de onde vem o `stage_id` para cadastrar ou mover um lead.'],
  fields: ['Campos e tags', 'Campos personalizados e tags. Use o `id` do campo em `fields` ao cadastrar ou editar.'],
  leads: ['Leads', 'Quem chegou pelo WhatsApp ou Instagram, por planilha ou cadastrado à mão. Lead e contato são a mesma pessoa, uma por telefone.'],
  contacts: ['Contatos', 'As mesmas pessoas de Leads, na visão de contato.'],
  conversations: ['Conversas e mensagens', 'Conversas de WhatsApp e Instagram, o histórico delas e o envio de mensagens.'],
  automations: ['Automações', 'As automações da conta, inclusive a URL exclusiva de cada uma.'],
  webhooks: ['Disparo de automação', 'Disparo de uma automação pela URL exclusiva dela, sem chave de API.'],
}
const tags = (spec.tags ?? [])
  .filter((t) => tagsUsadas.has(t.name))
  .map((t) =>
    SECOES[t.name]
      ? { name: t.name, 'x-displayName': SECOES[t.name][0], description: SECOES[t.name][1] }
      : t,
  )

// ---------------------------------------------------------------- guia

// {{BASE_URL}} é trocado no navegador pelo endereço da própria página + /api:
// cada instalação serve a sua /docs, e o exemplo já sai com o endereço certo.
const guia = readFileSync(resolve(aqui, 'docs-guia.md'), 'utf8')

const publica = {
  openapi: spec.openapi,
  info: {
    title: 'API do KommoHub',
    version: spec.info.version,
    description: guia,
  },
  servers: [{ url: '/api', description: 'Esta instalação' }],
  security: [{ apiKeyAuth: [] }],
  tags,
  paths,
  components: componentes,
}

mkdirSync(destino, { recursive: true })
writeFileSync(resolve(destino, 'openapi.json'), JSON.stringify(publica))
// O pacote não exporta o bundle do navegador no "exports"; o caminho é o do
// arquivo instalado, que a versão fixa no package.json garante.
copyFileSync(
  resolve(aqui, '../node_modules/@scalar/api-reference/dist/browser/standalone.js'),
  resolve(destino, 'scalar.js'),
)
copyFileSync(resolve(aqui, 'docs-index.html'), resolve(destino, 'index.html'))

const total = Object.values(paths).reduce(
  (n, item) => n + METODOS.filter((m) => item[m]).length,
  0,
)
console.log(`docs: ${total} operações em dist/docs (${Object.keys(componentes.schemas ?? {}).length} schemas)`)
