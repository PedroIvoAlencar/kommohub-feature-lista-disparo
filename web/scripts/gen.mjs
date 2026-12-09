#!/usr/bin/env node
/**
 * `npm run gen` — regenera o cliente TypeScript a partir de ../api/openapi.yaml.
 *
 * A spec é escrita pelo time de backend e pode ainda não existir no repositório.
 * Sem esta guarda, `npm run gen` explodiria com um erro de leitura de arquivo em
 * qualquer clone novo (e no CI). Com ela, o comando é sempre seguro de rodar.
 */
import { spawnSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const spec = fileURLToPath(new URL('../../api/openapi.yaml', import.meta.url))

if (!existsSync(spec)) {
  console.warn(
    `\n⚠  api/openapi.yaml ainda não existe.\n` +
      `   O cliente em src/api/gen/ não foi regenerado.\n` +
      `   Rode \`npm run gen\` de novo assim que a spec estiver no repositório.\n`,
  )
  process.exit(0)
}

const result = spawnSync(
  process.platform === 'win32' ? 'npx.cmd' : 'npx',
  ['orval', '--config', 'orval.config.ts'],
  { stdio: 'inherit' },
)

process.exit(result.status ?? 1)
