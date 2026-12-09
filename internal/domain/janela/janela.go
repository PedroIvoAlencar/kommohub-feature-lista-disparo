// Package janela decide se ainda dá para mandar mensagem a um lead pelo canal
// dele, e com que marca.
//
// Por que existe: no WhatsApp pelo uazapi não há janela — quem limita é o
// ritmo. No Instagram a regra é da Meta e é dura: a empresa não inicia
// conversa; mensagem automática só até 24 horas depois da última fala do lead;
// uma pessoa pode responder até 7 dias depois, com a marca HUMAN_AGENT. Fora
// disso a API recusa — e insistir não é só inútil, conta contra a conta do
// cliente. A regra mora aqui, pura, para a fila, o painel e o turno
// perguntarem a mesma coisa.
package janela

import "time"

// Canal é por onde a conversa fala.
type Canal string

const (
	WhatsApp  Canal = "whatsapp"
	Instagram Canal = "instagram"
)

const (
	// Automatica é quanto a janela da mensagem automática (IA, automação,
	// cadência) fica aberta depois da última fala do lead no Instagram.
	Automatica = 24 * time.Hour
	// Humana é o prazo da resposta de uma pessoa no Instagram, com HUMAN_AGENT.
	Humana = 7 * 24 * time.Hour
)

// Resultado é a resposta para um envio.
type Resultado struct {
	Pode bool
	// TagHumana: o envio precisa da marca HUMAN_AGENT (resposta de pessoa
	// depois das primeiras 24 horas).
	TagHumana bool
	// FechaEm é quando este tipo de envio deixa de ser possível. Zero: não
	// fecha (canal sem janela).
	FechaEm time.Time
	// Motivo diz por que não pode, para a pessoa ler. Vazio quando pode.
	Motivo string
}

// Pode responde se o envio sai agora. ultimaFalaDoLead zero quer dizer que o
// lead nunca escreveu; humano separa a resposta do atendente da automática.
func Pode(c Canal, ultimaFalaDoLead time.Time, humano bool, agora time.Time) Resultado {
	if c != Instagram {
		return Resultado{Pode: true}
	}
	if ultimaFalaDoLead.IsZero() {
		return Resultado{Motivo: "No Instagram a empresa não inicia conversa: só dá para responder depois que o lead escrever no Direct."}
	}
	automatica, humana := Fechamentos(c, ultimaFalaDoLead)
	switch {
	case agora.Before(automatica):
		return Resultado{Pode: true, FechaEm: automatica}
	case !humano:
		return Resultado{FechaEm: automatica, Motivo: "A janela de 24 horas do Instagram fechou: o lead precisa escrever de novo."}
	case agora.Before(humana):
		return Resultado{Pode: true, TagHumana: true, FechaEm: humana}
	default:
		return Resultado{FechaEm: humana, Motivo: "Passaram 7 dias da última mensagem do lead. No Instagram só dá para responder quando ele escrever de novo."}
	}
}

// Fechamentos devolve até quando a mensagem automática e a resposta humana
// podem sair. Zeros quando o canal não tem janela ou o lead nunca escreveu —
// é o que a tela mostra no indicador da conversa.
func Fechamentos(c Canal, ultimaFalaDoLead time.Time) (automatica, humana time.Time) {
	if c != Instagram || ultimaFalaDoLead.IsZero() {
		return time.Time{}, time.Time{}
	}
	return ultimaFalaDoLead.Add(Automatica), ultimaFalaDoLead.Add(Humana)
}
