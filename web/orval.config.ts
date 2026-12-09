import { fileURLToPath } from 'node:url'

import { defineConfig } from 'orval'

/**
 * O contrato OpenAPI é a fonte da verdade (PLANO-V2 §4.1): `oapi-codegen` gera o
 * lado Go, `orval` gera o lado TypeScript. Nada de cliente escrito à mão — foi
 * o drift entre os dois lados que produziu a maior parte dos bugs do v1.
 *
 * `../api/openapi.yaml` pode ainda não existir (está sendo escrito em paralelo).
 * Quem decide isso é `scripts/gen.mjs`, que só invoca o orval quando a spec
 * está no lugar — assim `npm run gen` nunca quebra o CI por ausência do arquivo.
 */
const SPEC = fileURLToPath(new URL('../api/openapi.yaml', import.meta.url))

export default defineConfig({
  kommohub: {
    input: {
      target: SPEC,
    },
    output: {
      mode: 'tags-split',
      target: './src/api/gen/endpoints',
      schemas: './src/api/gen/model',
      client: 'react-query',
      httpClient: 'fetch',
      clean: true,
      formatter: 'prettier',
      // Todo endpoint passa pelo mutator: baseUrl `/api`, credentials,
      // Authorization vindo do token em memória e refresh no 401.
      override: {
        mutator: {
          path: './src/api/http.ts',
          name: 'apiFetch',
        },
        query: {
          useQuery: true,
          useInfinite: true,
          useInfiniteQueryParam: 'page',
          signal: true,
        },
      },
    },
    hooks: {
      afterAllFilesWrite: 'prettier --write ./src/api/gen',
    },
  },
})
