// Package account modela a conta de um cliente e sua ligação com o CRM.
package account

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// KommoClient fala com o CRM de uma conta.
//
// Duas restrições moldam esta interface e ambas vêm de dor real observada na v1:
//
// A primeira é o limite de cerca de 7 requisições por segundo por conta. Por isso
// nada aqui é chamado dentro de um request HTTP do painel — todo método roda no
// worker, atrás do token bucket de ratelimit.KommoPorConta.
//
// A segunda é que o token expira e ninguém avisa. Quando isso acontece na v1, as
// escritas falham em silêncio, os seletores de automação aparecem vazios e o
// cliente descobre pelo lead que não foi atendido. Daí ErrTokenRecusado ser um
// erro nomeado: ele vira notificação, não só linha de log.
// Usuario é alguém da equipe no CRM — o destino possível de um direcionamento.
type Usuario struct {
	ExternoID int64
	Nome      string
	Email     string
}

type KommoClient interface {
	// Testar valida o token contra o CRM e devolve um retrato da conta.
	// É o que o wizard de conexão chama antes de gravar qualquer coisa —
	// token recusado não é persistido.
	Testar(ctx context.Context) (Retrato, error)

	ListarFunis(ctx context.Context) ([]Funil, error)
	ListarEtapas(ctx context.Context, funilExternoID int64) ([]Etapa, error)
	ListarCampos(ctx context.Context, entidade Entidade) ([]Campo, error)
	ListarTags(ctx context.Context, entidade Entidade) ([]Tag, error)

	// Buscar consulta leads ou contatos em tempo real, paginado.
	// O painel não guarda cópia disto: o CRM é a fonte da verdade.
	BuscarLeads(ctx context.Context, termo string, pagina int) (Pagina[Lead], error)
	BuscarContatos(ctx context.Context, termo string, pagina int) (Pagina[Contato], error)

	// LeadPorID lê um único card, com o contato principal e a data de criação.
	// É o ponto de partida da regra do "card mais antigo".
	LeadPorID(ctx context.Context, leadExternoID int64) (Lead, error)

	// LeadsDoContato lista todos os cards de um contato. Junto com LeadPorID,
	// permite escolher o card ORIGINAL (o mais antigo) em vez de uma cópia
	// "Autolead" — o que evita duplicar dados ao mover etapa, preencher campo ou
	// aplicar tag. Ver CardMaisAntigo.
	LeadsDoContato(ctx context.Context, contatoExternoID int64) ([]Lead, error)

	// CamposDoLead lê o que a ficha do card tem HOJE (id do campo → valores).
	// Serve ao diagnóstico: "o campo está errado" só se responde comparando o que
	// está gravado com o que a IA extrairia.
	CamposDoLead(ctx context.Context, leadExternoID int64) (map[int64][]string, error)

	// CriarLead abre um card novo com o contato embutido (nome + telefone).
	// Só deve ser chamado quando a resolução por telefone NÃO achou card nenhum
	// — criar sem checar foi exatamente o que encheu o CRM de cópias "Autolead".
	CriarLead(ctx context.Context, nome, telefone string) (int64, error)

	// CriarLeadCom é o CriarLead que já nasce no lugar certo: funil, etapa e
	// campos vão na MESMA chamada. Mesma regra de uso — só quando a resolução
	// por telefone não achou card nenhum. Recusa de dados (4xx) volta como
	// ErrDadosRecusados: nada foi criado, e dá para tentar o CriarLead simples.
	CriarLeadCom(ctx context.Context, novo NovoLead) (int64, error)

	CriarFunil(ctx context.Context, nome string) (int64, error)
	RenomearFunil(ctx context.Context, externoID int64, nome string) error
	ApagarFunil(ctx context.Context, externoID int64) error

	// DefinirFunilPrincipal marca um funil como o padrão da conta no Kommo. É
	// para ONDE cai todo lead criado sem funil explícito — inclusive os que o
	// próprio Kommo cria por conta própria (formulário, anúncio, integração
	// nativa), que não passam pelo nosso CriarLead. Corrigir aqui corrige a
	// entrada inteira, não só o nosso caminho.
	DefinirFunilPrincipal(ctx context.Context, externoID int64) error

	CriarEtapa(ctx context.Context, funilExternoID int64, nome string, ordem int) (int64, error)
	AtualizarEtapa(ctx context.Context, externoID int64, nome string, ordem int) error
	ApagarEtapa(ctx context.Context, externoID int64) error

	CriarCampo(ctx context.Context, entidade Entidade, nome string, tipo TipoCampo) (int64, error)
	AtualizarCampo(ctx context.Context, externoID int64, nome string, obrigatorio bool) error
	ApagarCampo(ctx context.Context, externoID int64) error

	// As três escritas que o agente de IA faz durante uma conversa.
	// MoverCard avança o card de etapa DENTRO do funil em que ele está: manda só
	// status_id, e o Kommo recusa status de outro pipeline. Trocar o card de funil
	// é decisão do time, não da IA — mandar pipeline_id junto arrastaria cards
	// entre funis e desfaria a organização do CRM.
	MoverCard(ctx context.Context, leadExternoID, etapaExternaID int64) error
	PreencherCampo(ctx context.Context, leadExternoID, campoExternoID int64, valor any) error
	// PreencherCampoDoContato é o PreencherCampo dos campos de CONTATO (CPF,
	// data de nascimento): no Kommo eles moram no contato, não no card, e o id
	// de um não serve no outro — o CRM recusa com 400.
	PreencherCampoDoContato(ctx context.Context, contatoExternoID, campoExternoID int64, valor any) error
	// AdicionarTelefoneAoContato grava o telefone no campo padrão PHONE do
	// contato — o do lead do Instagram, que nasce sem número e o informa na
	// conversa. É no PHONE que a busca por telefone o acha depois.
	AdicionarTelefoneAoContato(ctx context.Context, contatoExternoID int64, telefone string) error

	// AtribuirResponsavel passa o card para outro usuário do CRM. É o
	// direcionamento: o lead cai na fila de quem trabalha, em vez de ficar com
	// quem o atendeu por acaso — ou com o robô do token.
	AtribuirResponsavel(ctx context.Context, leadExternoID, usuarioExternoID int64) error

	// ListarUsuarios lê a equipe do CRM para os seletores de responsável. Leitura
	// ao vivo: gente entra e sai do time sem avisar, e um espelho velho ofereceria
	// na tela quem já não trabalha lá.
	ListarUsuarios(ctx context.Context) ([]Usuario, error)

	// CriarNota escreve uma nota no histórico do card. É onde o resumo da
	// conversa fica visível para quem abre o lead no CRM e não tem o painel
	// aberto do lado — o vendedor lê a nota, não a nossa tela.
	CriarNota(ctx context.Context, leadExternoID int64, texto string) error

	// NotasDoLead lê as notas já existentes no card (mais novas primeiro). É o que
	// permite não repetir uma nota que já está lá.
	NotasDoLead(ctx context.Context, leadExternoID int64, limite int) ([]string, error)
	AdicionarTag(ctx context.Context, leadExternoID int64, tag string) error

	// RemoverTag tira UMA tag e mantém as outras. Existe como método próprio, e
	// não como "atualizar tags", porque o Kommo trata a lista como substituição:
	// quem remove precisa reenviar todo o resto, e deixar essa costura na mão de
	// cada chamador é como se apaga sem querer a classificação do time.
	RemoverTag(ctx context.Context, leadExternoID int64, tag string) error

	// TarefasDoLead lista as tarefas presas ao card. Ler antes de criar é o que
	// impede a automação de empilhar tarefa na agenda de alguém a cada reentrega
	// da fila — que entrega ao menos uma vez, por definição.
	TarefasDoLead(ctx context.Context, leadExternoID int64, apenasAbertas bool) ([]Tarefa, error)

	// CriarTarefa abre uma tarefa no card e devolve o id no CRM.
	CriarTarefa(ctx context.Context, t NovaTarefa) (int64, error)

	// ConcluirTarefa fecha a tarefa. O resultado é OBRIGATÓRIO: o Kommo recusa
	// concluir sem texto, e a recusa vem como um 400 genérico.
	ConcluirTarefa(ctx context.Context, tarefaExternoID int64, resultado string) error

	// RegistrarWebhook aponta o CRM para a nossa URL de eventos
	// (lead criado, etapa alterada), que alimenta as automações.
	RegistrarWebhook(ctx context.Context, url string, eventos []string) error
}

// Tarefa é uma tarefa do CRM presa a um card.
type Tarefa struct {
	ExternoID int64
	Texto     string
	// TipoID é o tipo no Kommo: 1 é contato e 2 é reunião nas contas novas, mas a
	// conta pode ter criado outros — por isso é número, não enum nosso.
	TipoID int64
	Prazo  time.Time
	// Criada é quando a tarefa nasceu no CRM — responde "a tarefa acabou de ser
	// criada?" sem depender de o prazo dizer alguma coisa sobre isso.
	Criada      time.Time
	Concluida   bool
	Responsavel int64
}

// NovaTarefa é o pedido de criação. Prazo é hora absoluta porque quem calcula o
// "daqui a N minutos" é a ação da automação, no momento em que ela roda.
type NovaTarefa struct {
	LeadExternoID int64
	Texto         string
	Prazo         time.Time
	TipoID        int64 // 0 deixa o Kommo usar o padrão da conta
	Responsavel   int64 // 0 deixa com o usuário do token
}

// Retrato é o que o teste de conexão devolve — os números que o wizard mostra
// para o usuário confirmar que conectou a conta certa.
type Retrato struct {
	Nome       string
	Subdominio string
	Usuarios   int
	Leads      int
}

// Entidade é o tipo de registro no CRM.
//
// Em inglês de propósito: na v1 estes valores trafegam como rótulo em português
// e são testados por regex em outra tela (lacuna 13 do plano). O que o usuário
// lê é responsabilidade da camada de i18n, não do modelo.
type Entidade string

const (
	EntidadeLead    Entidade = "lead"
	EntidadeContato Entidade = "contact"
	EntidadeEmpresa Entidade = "company"
)

// TipoCampo é o tipo de um campo personalizado.
type TipoCampo string

const (
	CampoTexto        TipoCampo = "text"
	CampoNumero       TipoCampo = "number"
	CampoSelecao      TipoCampo = "select"
	CampoMultiSelecao TipoCampo = "multiselect"
	CampoData         TipoCampo = "date"
	CampoDataHora     TipoCampo = "datetime"
)

// EhData diz se o campo serve de âncora para um gatilho agendado.
//
// A v1 decide isso com a regex /data|date/i sobre o rótulo em português — o que
// funciona por acidente e quebra no primeiro tipo novo que contenha "data".
func (t TipoCampo) EhData() bool {
	return t == CampoData || t == CampoDataHora
}

// SyncState é o estado de sincronização de uma entidade espelhada do CRM.
type SyncState string

const (
	Sincronizado SyncState = "synced"  // igual ao CRM
	Pendente     SyncState = "pending" // alterado aqui, ainda não empurrado
	SoLocal      SyncState = "local"   // criado aqui, ainda não existe no CRM
)

// Entidades espelhadas. O ExternoID é nulo enquanto o registro só existe aqui.

type Funil struct {
	ID        uuid.UUID
	ExternoID *int64
	Nome      string
	Ordem     int
	SyncState SyncState
}

type Etapa struct {
	ID        uuid.UUID
	FunilID   uuid.UUID
	ExternoID *int64
	Nome      string
	Cor       string
	Ordem     int
	SyncState SyncState
}

type Campo struct {
	ID          uuid.UUID
	ExternoID   *int64
	Entidade    Entidade
	Nome        string
	Tipo        TipoCampo
	Obrigatorio bool
	// PreenchidoPelaIA e InstrucaoExtracao são a funcionalidade que distingue o
	// produto: a IA lê a conversa, extrai o valor descrito na instrução e grava
	// no card do CRM.
	PreenchidoPelaIA  bool
	InstrucaoExtracao string
	SyncState         SyncState
}

type Tag struct {
	ID        uuid.UUID
	ExternoID *int64
	Entidade  Entidade
	Nome      string
}

// Lead e Contato são retratos do CRM, não entidades nossas — por isso carregam
// o id externo e não têm uuid local.
type Lead struct {
	ExternoID int64
	Nome      string
	Funil     string
	Etapa     string
	// FunilExternoID/EtapaExternaID são o pipeline_id/status_id crus do Kommo.
	// Vêm SEMPRE preenchidos, mesmo quando Funil/Etapa (os nomes) não vêm: é por
	// eles que se descobre onde o card está sem depender de uma segunda chamada
	// ao CRM — o espelho local (pipelines/pipeline_stages) traduz o id no nome.
	FunilExternoID int64
	EtapaExternaID int64
	Valor          int64 // em centavos
	Tags           []string
	// ResponsavelExternoID é o usuário do Kommo dono do card. É para ele que vai
	// a tarefa criada por automação: tarefa na agenda do usuário da integração
	// (que é robô) não é vista por ninguém.
	ResponsavelExternoID int64
	// Criado é a data de criação no Kommo. Entre os cards de um mesmo contato, o
	// de menor Criado é o original — o alvo correto das ações (regra do card mais
	// antigo, que evita duplicar dados em cópias "Autolead").
	Criado     time.Time
	Atualizado time.Time
	// ContatoID é o contato principal do card, quando conhecido (0 se não veio na
	// resposta). É por ele que se chega aos demais cards do mesmo contato.
	ContatoID int64
}

type Contato struct {
	ExternoID  int64
	Nome       string
	Telefone   string
	Email      string
	Tags       []string
	Atualizado time.Time
}

// Pagina é o resultado paginado de uma busca no CRM.
type Pagina[T any] struct {
	Itens   []T
	TemMais bool
	Pagina  int
}

// Erros que o resto do sistema trata de formas distintas.
var (
	// ErrTokenRecusado é o 401 do CRM. Não adianta retentar: alguém precisa
	// reconectar a conta. Dispara a notificação de erro de sincronização e o
	// chip vermelho no topo do painel.
	ErrTokenRecusado = errors.New("o Kommo recusou o token desta conta")

	// ErrIndisponivel é falha de rede ou 5xx — recuperável, vale retentar.
	ErrIndisponivel = errors.New("o Kommo está inacessível")

	// ErrLimiteExcedido é o 429. O token bucket deveria evitar; se chegou aqui,
	// o limite mudou ou algo escapou do limitador.
	ErrLimiteExcedido = errors.New("limite de requisições do Kommo atingido")

	// ErrSemPermissaoKommo é o 403: o dono do token não tem a permissão no CRM.
	// Nem retry nem reconectar resolvem — alguém libera o acesso lá dentro.
	ErrSemPermissaoKommo = errors.New("o usuário do token não tem permissão no Kommo")

	// ErrNaoEncontrado é o registro que sumiu do CRM — apagado por lá enquanto
	// existia aqui. A sincronização resolve marcando como local.
	ErrNaoEncontrado = errors.New("registro não existe mais no Kommo")

	// ErrDadosRecusados é o 400/422: o Kommo leu o pedido e disse não. Ao
	// contrário de um timeout, é certeza de que nada foi gravado — é o que
	// torna seguro tentar de novo por outro caminho sem duplicar o card.
	ErrDadosRecusados = errors.New("o Kommo recusou")
)

// NovoLead é o card a abrir com CriarLeadCom. Funil e etapa zerados deixam o
// Kommo escolher (a entrada do funil principal). Campos (do card) e
// CamposDoContato vão por id externo, com o valor já no formato do tipo (o
// mesmo de PreencherCampo); o e-mail vai no campo padrão EMAIL do contato.
type NovoLead struct {
	Nome     string
	Telefone string
	// Instagram é o @ (sem a arroba) do lead que chegou pelo Direct. Ele não
	// tem telefone: o card nasce com o nome e o @, e o número entra no contato
	// quando o lead o informar.
	Instagram string
	// Apelido identifica quem chegou por uma plataforma que também não dá
	// telefone — "joao.compras88 no Mercado Livre". Como o @, é o que torna o
	// card achável até o número aparecer.
	Apelido         string
	Email           string
	FunilExternoID  int64
	EtapaExternaID  int64
	Campos          map[int64]any
	CamposDoContato map[int64]any
}
