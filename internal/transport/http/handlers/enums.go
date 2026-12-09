package handlers

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/agenciabs7/kommohub/api/gen"
)

// Tradução entre os enums do banco e os do contrato.
//
// Os dois vocabulários não coincidem, e é de propósito: o banco descreve o que
// aconteceu (`expired`, `error`), o contrato descreve o que o painel mostra
// (`invalid`, `unreachable`). Traduzir num lugar só — com teste de cobertura
// nos dois sentidos — é o que impede a API de emitir um valor que o cliente
// TypeScript, gerado do mesmo contrato, não sabe ler.
//
// Um cast direto de string compilaria e passaria em revisão, e só quebraria no
// navegador do cliente.

// statusKommo mapeia accounts.kommo_status para o enum do contrato.
var statusKommo = map[string]gen.KommoStatus{
	"not_configured": gen.KommoStatusNotConfigured,
	"connected":      gen.KommoStatusOk,
	"expired":        gen.KommoStatusInvalid,     // o CRM recusou o token
	"error":          gen.KommoStatusUnreachable, // não deu para falar com o CRM
}

// statusWhatsApp mapeia accounts.whatsapp_status para o enum do contrato.
//
// O banco tem um `error` que o contrato não tem. Colapsa em `disconnected`
// porque, para quem opera, o efeito é o mesmo: as mensagens não saem.
// A CHECK de whatsapp_instances.status só permite connected/disconnected/waiting
// (schema/producao/001_schema_v1.sql) — "waiting_qr" nunca existiu como valor
// possível na coluna. Com a chave errada, toda instância aguardando o QR ser
// lido caía no default (Disconnected): a tela de contas mostrava "desconectado"
// para um número que só precisava de uma leitura de QR, achatando dois estados
// bem diferentes num só — encontrado ao construir a demonstração de
// multiconta, onde o estado "aguardando" precisava aparecer distinto.
var statusWhatsApp = map[string]gen.WhatsappStatus{
	"disconnected": gen.Disconnected,
	"waiting":      gen.Waiting,
	"connected":    gen.Connected,
}

// StatusKommoDoContrato traduz, caindo em "não configurado" no desconhecido —
// um valor novo no banco não pode virar resposta inválida para o cliente.
func StatusKommoDoContrato(bruto string) gen.KommoStatus {
	if s, ok := statusKommo[bruto]; ok {
		return s
	}
	return gen.KommoStatusNotConfigured
}

// StatusWhatsAppDoContrato traduz, caindo em "desconectado" no desconhecido.
func StatusWhatsAppDoContrato(bruto string) gen.WhatsappStatus {
	if s, ok := statusWhatsApp[bruto]; ok {
		return s
	}
	return gen.Disconnected
}

// statusConversa traduz o status do domínio (que espelha o banco v1, em
// português) para o enum do contrato (em inglês). O banco guarda "ia"; o
// contrato e o cliente TypeScript, gerados juntos, esperam "ai". Um cast direto
// emitiria "ia" e a tela quebraria ao procurar o estilo do badge — foi
// exatamente o que aconteceu contra os dados reais.
var statusConversa = map[string]gen.ConversationStatus{
	"ia":      gen.ConversationStatusAi,
	"handoff": gen.ConversationStatusHandoff,
	"human":   gen.ConversationStatusHuman,
	"paused":  gen.ConversationStatusPaused,
	"closed":  gen.ConversationStatusClosed,
}

// StatusConversaDoContrato traduz, caindo em "ai" no desconhecido — um status
// novo no banco não pode virar um valor que o cliente não sabe renderizar.
func StatusConversaDoContrato(bruto string) gen.ConversationStatus {
	if s, ok := statusConversa[bruto]; ok {
		return s
	}
	return gen.ConversationStatusAi
}

// StatusConversaParaBanco é a inversa de StatusConversaDoContrato: o filtro
// chega em inglês ("ai") e a coluna do banco está em português ("ia"). Sem
// isto, filtrar por "ai" não casaria nada.
func StatusConversaParaBanco(doContrato string) string {
	if doContrato == string(gen.ConversationStatusAi) {
		return "ia"
	}
	return doContrato
}

// ---------------------------------------------------------------- catálogo

// entidadeDoContrato traduz custom_fields.entity / tags.entity para o enum.
// O v1 já guarda em inglês; a tradução existe para não emitir um valor
// desconhecido se aparecer algo fora do enum.
func entidadeDoContrato(bruto string) gen.EntityType {
	switch bruto {
	case "contact", "contato":
		return gen.EntityTypeContact
	case "company", "empresa":
		return gen.EntityTypeCompany
	default:
		return gen.EntityTypeLead
	}
}

// fieldTypeDoContrato mapeia o tipo de campo do banco (que pode vir no
// vocabulário do Kommo) para o enum do contrato. É a lacuna 13 do plano:
// nunca deixar o rótulo em português vazar como valor.
func fieldTypeDoContrato(bruto string) gen.FieldType {
	// Uma normalização só (tipoCanonicoCampo) para o contrato e para a gravação
	// no Kommo: quando as duas divergiam, a tela dizia "texto" num campo de data
	// e o PATCH ia com o formato errado.
	switch tipoCanonicoCampo(bruto) {
	case "number":
		return gen.FieldTypeNumber
	case "select":
		return gen.FieldTypeSelect
	case "multiselect":
		return gen.FieldTypeMultiselect
	case "date":
		return gen.FieldTypeDate
	case "datetime":
		return gen.FieldTypeDatetime
	default:
		return gen.FieldTypeText
	}
}

// syncStateDoContrato traduz o estado de sincronização.
func syncStateDoContrato(bruto string) gen.SyncState {
	switch bruto {
	case "synced", "sincronizado":
		return gen.SyncStateSynced
	case "pending", "pendente":
		return gen.SyncStatePending
	default:
		return gen.SyncStateLocal
	}
}

// ---------------------------------------------------------------- inteligência e plataforma

func triggerTypeDoContrato(bruto string) gen.TriggerType {
	// O v1 já usa o mesmo vocabulário em português do contrato.
	switch gen.TriggerType(bruto) {
	case gen.TriggerTypeMensagemRecebida, gen.TriggerTypeMensagemEnviada,
		gen.TriggerTypeLeadCriado, gen.TriggerTypeEtapaAlterada,
		gen.TriggerTypeSemResposta, gen.TriggerTypeAgendado,
		gen.TriggerTypePeriodico, gen.TriggerTypeResponderLead,
		gen.TriggerTypeComentarioInstagram, gen.TriggerTypeLeadAguardandoEquipe:
		return gen.TriggerType(bruto)
	default:
		return gen.TriggerTypeMensagemRecebida
	}
}

// sentimentoDoContrato normaliza o que o MODELO escreveu. Ele responde em texto
// livre e alterna entre "pos", "Positivo" e "POSITIVO"; comparar cru fazia tudo
// que não fosse minúsculo virar "neu" e o painel mostrar neutro para conversa
// visivelmente boa ou ruim.
func sentimentoDoContrato(bruto string) gen.Sentiment {
	switch semAcento(strings.ToLower(strings.TrimSpace(bruto))) {
	case "pos", "positivo", "positive":
		return gen.Sentiment("pos")
	case "neg", "negativo", "negative":
		return gen.Sentiment("neg")
	default:
		return gen.Sentiment("neu")
	}
}

// auditStatusDoContrato normaliza caixa e acento pelo mesmo motivo do
// sentimento. O padrão continua "ok": status ilegível não inventa violação — mas
// as notas da auditoria seguem gravadas, então nada se perde.
func auditStatusDoContrato(bruto string) gen.AuditStatus {
	switch semAcento(strings.ToLower(strings.TrimSpace(bruto))) {
	case "ok", "conforme":
		return gen.AuditStatusOk
	case "alerta", "alert", "aviso":
		return gen.AuditStatusAlerta
	case "violacao", "violation", "breach":
		return gen.AuditStatusViolacao
	default:
		return gen.AuditStatusOk
	}
}

func enrollmentStatusDoContrato(bruto string) gen.EnrollmentStatus {
	switch bruto {
	case "stopped", "parada", "parado":
		return gen.EnrollmentStatusStopped
	case "done", "concluida", "concluída":
		return gen.EnrollmentStatusDone
	default:
		return gen.EnrollmentStatusActive
	}
}

func enrollmentStopReasonDoContrato(bruto string) gen.EnrollmentStopReason {
	switch bruto {
	case "replied", "respondeu":
		return gen.EnrollmentStopReason("replied")
	case "stage_changed", "mudou_etapa":
		return gen.EnrollmentStopReason("stage_changed")
	case "opt_out", "optout":
		return gen.EnrollmentStopReason("opt_out")
	case "completed", "concluida":
		return gen.EnrollmentStopReason("completed")
	case "manual":
		return gen.EnrollmentStopReason("manual")
	case "cadence_deleted":
		return gen.EnrollmentStopReason("cadence_deleted")
	default:
		return ""
	}
}

func categoriaDoContrato(bruto string) gen.NotificationCategory {
	switch bruto {
	case "erro":
		return gen.NotificationCategoryErro
	case "handoff":
		return gen.NotificationCategoryHandoff
	case "lead":
		return gen.NotificationCategoryLead
	default:
		return gen.NotificationCategorySistema
	}
}

func nivelDoContrato(bruto string) gen.NotificationLevel {
	switch bruto {
	case "erro":
		return gen.NotificationLevelErro
	case "alerta":
		return gen.NotificationLevelAlerta
	case "sucesso":
		return gen.NotificationLevelSucesso
	default:
		return gen.NotificationLevelInfo
	}
}

// secoesDoDigest lê o jsonb report_sections do v1. Aceita objeto {chave:bool}
// e cai nas seções padrão (todas ligadas) se vazio.
func secoesDoDigest(raw []byte) []gen.DigestSection {
	todas := []gen.DigestSection{
		gen.DigestSectionNumeros, gen.DigestSectionSentimento,
		gen.DigestSectionAuditoria, gen.DigestSectionDestaques, gen.DigestSectionProblemas,
	}
	if len(raw) == 0 {
		return todas
	}
	m := map[string]bool{}
	if err := jsonUnmarshal(raw, &m); err != nil || len(m) == 0 {
		return todas
	}
	var out []gen.DigestSection
	for _, sec := range todas {
		if lig, ok := m[string(sec)]; !ok || lig {
			out = append(out, sec)
		}
	}
	return out
}

// hhParaHora extrai a hora (0-23) de um "HH:MM" ou de um inteiro.
func hhParaHora(v string) int32 {
	if len(v) >= 2 {
		h := 0
		for _, c := range v[:2] {
			if c < '0' || c > '9' {
				return 19
			}
			h = h*10 + int(c-'0')
		}
		if h >= 0 && h <= 23 {
			return int32(h)
		}
	}
	return 19
}

// ---------------------------------------------------------------- utilidades

func quandoContrato(t pgtype.Timestamptz) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	return t.Time
}

func jsonUnmarshal(raw []byte, v any) error { return json.Unmarshal(raw, v) }

// intervaloOpcional converte os filtros de data do contrato em limites de
// tempo para a query. Sem limite inferior = início dos tempos; sem limite
// superior = fim do dia informado ou um futuro distante.
func intervaloOpcional(from *openapi_types.Date, to *openapi_types.Date) (time.Time, time.Time) {
	desde := time.Time{}
	ate := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	if from != nil {
		desde = from.Time
	}
	if to != nil {
		ate = to.Add(24 * time.Hour)
	}
	return desde, ate
}
