// Package docs expõe ao código os arquivos de referência do repositório.
// O consumidor é o migrador: numa instalação nova (banco recém-criado, sem
// nenhuma tabela), ele carrega este retrato da v1 antes das migrations —
// elas são deltas sobre esse schema e não param em pé num banco vazio.
package docs

import _ "embed"

// SchemaProducaoV1 é o dump schema-only do banco da v1, o mesmo arquivo que o
// deploy/economico/schema.sh aplica na AWS. Quem muda o arquivo muda a base
// que toda instalação nova recebe.
//
//go:embed schema-producao-v1.sql
var SchemaProducaoV1 []byte
