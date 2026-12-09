package protocolo

// Manifesto é o que um serviço diz de si. O núcleo lê na partida e guarda por
// alguns minutos: é daqui que saem o card do catálogo no painel e as regras
// do canal — o núcleo não tem uma linha de código específica de plataforma
// no caminho de envio, ele aplica o que o manifesto declara.
type Manifesto struct {
	Slug        string      `json:"slug"`
	Nome        string      `json:"nome"`
	Descricao   string      `json:"descricao"`
	Versao      string      `json:"versao"`
	Capacidades Capacidades `json:"capacidades"`
}

// Capacidades do serviço. Canal nil: a integração não traz conversas.
type Capacidades struct {
	Canal    *Canal `json:"canal,omitempty"`
	Leads    bool   `json:"leads"`
	Catalogo bool   `json:"catalogo"`
}

// Canal descreve as conversas que a integração traz. Uma conversa pode ter
// threads de tipos diferentes (no Mercado Livre: as perguntas de cada anúncio
// e o chat de cada pedido), cada uma com as suas regras.
type Canal struct {
	Threads []TipoDeThread `json:"threads"`
}

// Thread devolve as regras de um tipo de thread.
func (c *Canal) Thread(tipo string) (TipoDeThread, bool) {
	if c == nil {
		return TipoDeThread{}, false
	}
	for _, t := range c.Threads {
		if t.Tipo == tipo {
			return t, true
		}
	}
	return TipoDeThread{}, false
}

// TipoDeThread são as regras de resposta de um tipo de thread.
type TipoDeThread struct {
	Tipo string `json:"tipo"`
	// Publica: todo mundo vê a resposta (a pergunta do anúncio). O painel
	// avisa e a IA escreve sabendo disso.
	Publica bool `json:"publica"`
	// RespostaUnica: a thread aceita UMA resposta, que não se edita. A
	// resposta da IA, que normalmente sai em várias bolhas, vai inteira.
	RespostaUnica bool `json:"resposta_unica"`
	// UmaMensagemPorVez: a thread aceita várias respostas, mas uma mensagem
	// por vez — a resposta da IA também vai inteira, numa mensagem só (no
	// Mercado Livre, o agente que intermedeia o pós-venda recusa a segunda).
	UmaMensagemPorVez bool `json:"uma_mensagem_por_vez"`
	// MaxCaracteres por mensagem; 0 é sem limite conhecido.
	MaxCaracteres int `json:"max_caracteres"`
	// SoLatin1: a plataforma recusa o que passa de U+00FF (emoji, aspas
	// curvas). O núcleo troca ou remove antes de mandar.
	SoLatin1    bool `json:"so_latin1"`
	AceitaMidia bool `json:"aceita_midia"`
	// EmpresaInicia: a empresa pode falar primeiro. Falso, a thread só
	// aceita resposta depois que o cliente escreveu.
	EmpresaInicia bool `json:"empresa_inicia"`
	// Automacoes: regras e cadências podem mandar mensagem nesta thread.
	Automacoes bool `json:"automacoes"`
}
