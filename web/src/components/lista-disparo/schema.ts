import { z } from 'zod'

export const listaDeDisparoCreateSchema = z.object({
  numero: z.string().trim().min(10).max(20),
  nome: z.string().trim().max(120).default(''),
  instagram: z.string().trim().regex(/^@[a-zA-Z0-9._]{1,30}$/).or(z.literal('')).default(''),
})
export type ListaDeDisparoCreate = z.infer<typeof listaDeDisparoCreateSchema>

export const listaDeDisparoPatchSchema = z.object({
  numero: z.string().trim().min(10).max(20).optional(),
  nome: z.string().trim().max(120).optional(),
  instagram: z.string().trim().regex(/^@[a-zA-Z0-9._]{1,30}$/).or(z.literal('')).optional(),
  observacao: z.string().max(2000).optional(),
})
export type ListaDeDisparoPatch = z.infer<typeof listaDeDisparoPatchSchema>