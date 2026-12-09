package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/integracao"
	"github.com/agenciabs7/kommohub/internal/domain/janela"
	"github.com/agenciabs7/kommohub/internal/integracao/protocolo"
)

// A saída de uma conversa que veio por integração.
//
// Uma conversa do Mercado Livre não tem um destino só: tem fios (a pergunta de
// cada anúncio, o chat de cada venda), e cada fio tem as regras da plataforma
// — a pergunta é pública e aceita UMA resposta. A saída escolhe o fio ANTES de
// mandar e carrega as regras dele; quem envia (turno, painel, fila) adapta o
// texto por elas sem saber de que plataforma se trata. As regras vêm do
// manifesto do serviço: não há linha de código do Mercado Livre aqui.

var (
	// errIntegracaoSemDestino: a conversa perdeu a conta conectada (a
	// integração foi removida e reinstalada, a conta apagada).
	errIntegracaoSemDestino = errors.New("esta conversa não está mais ligada a uma conta conectada da integração")
	// errNadaAResponder: nenhum fio da conversa espera resposta.
	errNadaAResponder = errors.New("não há pergunta nem mensagem esperando resposta nesta conversa")
	// errFioFechado: o fio escolhido já foi respondido ou saiu do ar.
	errFioFechado = errors.New("esta pergunta já foi respondida ou não está mais no ar")
	// errAutomacaoNoFio: o fio não aceita mensagem de automação nem de cadência.
	errAutomacaoNoFio = errors.New("automações e cadências não respondem este tipo de conversa — só a IA (quando ligada) ou uma pessoa")
	// errIANoFio: há fio esperando, mas a IA está desligada em todos eles (a
	// pergunta pública tem interruptor próprio).
	errIANoFio = errors.New("a IA está desligada no que espera resposta nesta conversa")
	// errMidiaNoFio: o fio não aceita anexo.
	errMidiaNoFio = errors.New("esta conversa não aceita anexos, só texto")
	// errServicoSemRegras: o serviço da integração não respondeu o manifesto,
	// e sem as regras do fio não dá para saber como mandar.
	errServicoSemRegras = errors.New("o serviço da integração não respondeu agora; tente de novo em instantes")
)

// erroTextoLongo: a mensagem passa do limite do fio. Quem envia corta antes
// (o turno, a tela); isto é o que chega da automação com texto comprido.
type erroTextoLongo struct{ limite int }

func (e erroTextoLongo) Error() string {
	return fmt.Sprintf("a mensagem passa de %d caracteres, o limite desta conversa", e.limite)
}

// ehIntegracao: a conversa veio por um serviço de integração.
func ehIntegracao(conv dbv1.Conversation) bool {
	switch canalDaConversa(conv) {
	case janela.WhatsApp, janela.Instagram:
		return false
	}
	return true
}

// fioDaConversa é um fio com as regras que a plataforma impõe a ele.
type fioDaConversa struct {
	linha  dbv1.IntegracaoThread
	regras protocolo.TipoDeThread
}

// chave é o fio como as mensagens o guardam ("pergunta:13457").
func (f fioDaConversa) chave() string { return chaveDoFio(f.linha.Tipo, f.linha.Externo) }

func chaveDoFio(tipo, id string) string { return tipo + ":" + id }

// contexto é o que o fio cita (o anúncio).
func (f fioDaConversa) contexto() protocolo.Contexto {
	var c protocolo.Contexto
	_ = json.Unmarshal(f.linha.Contexto, &c)
	return c
}

// regrasDoFio lê no manifesto do serviço as regras de um tipo de fio.
func (s *Servidor) regrasDoFio(ctx context.Context, slug, tipo string) (protocolo.TipoDeThread, bool) {
	m, ok := s.manifestoDe(ctx, slug)
	if !ok {
		return protocolo.TipoDeThread{}, false
	}
	return m.Capacidades.Canal.Thread(tipo)
}

// aceita diz se o fio aceita mensagem de quem. A IA ainda passa pelo
// interruptor da conta conectada: o público (a pergunta do anúncio) e o
// privado (o chat da venda) ligam separados.
func (f fioDaConversa) aceita(quem quemEnvia, ic *dbv1.IntegracaoConta) bool {
	switch quem {
	case enviaAutomatico:
		return f.regras.Automacoes
	case enviaIA:
		if ic == nil {
			return false
		}
		if f.regras.Publica {
			return ic.IaEmPublico
		}
		return ic.IaAtiva
	}
	return true
}

// esperaResposta: o fio tem fala do cliente sem resposta nossa. A pergunta
// aberta espera por definição; o chat da venda espera quando o comprador
// falou depois da nossa última mensagem.
func (f fioDaConversa) esperaResposta() bool {
	if f.regras.RespostaUnica {
		return true
	}
	entrada, saida := f.linha.UltimaEntradaEm, f.linha.UltimaSaidaEm
	return entrada.Valid && (!saida.Valid || entrada.Time.After(saida.Time))
}

// fioDaResposta escolhe o fio que uma resposta vai responder. Com escolhido,
// é ele — e ele precisa estar esperando resposta. Sem, é o mais antigo que
// espera e que aceita quem manda: a pergunta parada há mais tempo é a que o
// comprador mais espera.
func (s *Servidor) fioDaResposta(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, quem quemEnvia, escolhido *protocolo.Thread) (fioDaConversa, error) {
	q := s.q()
	slug := string(canalDaConversa(conv))
	if escolhido != nil {
		linha, err := q.ThreadDaConversaV1(ctx, dbv1.ThreadDaConversaV1Params{
			ConversationID: conv.ID, AccountID: contaID, Tipo: escolhido.Tipo, Externo: escolhido.ID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return fioDaConversa{}, errFioFechado
		}
		if err != nil {
			return fioDaConversa{}, err
		}
		if linha.Status != "aberta" {
			return fioDaConversa{}, errFioFechado
		}
		regras, ok := s.regrasDoFio(ctx, slug, linha.Tipo)
		if !ok {
			return fioDaConversa{}, errServicoSemRegras
		}
		f := fioDaConversa{linha: linha, regras: regras}
		if !f.aceita(quem, s.contaDaIntegracaoParaIA(ctx, contaID, conv, quem)) {
			if quem == enviaIA {
				return fioDaConversa{}, errIANoFio
			}
			return fioDaConversa{}, errAutomacaoNoFio
		}
		return f, nil
	}
	abertos, err := q.ThreadsAbertasV1(ctx, dbv1.ThreadsAbertasV1Params{ConversationID: conv.ID, AccountID: contaID})
	if err != nil {
		return fioDaConversa{}, err
	}
	if len(abertos) == 0 {
		return fioDaConversa{}, errNadaAResponder
	}
	var candidatos []fioDaConversa
	recusou := false
	ic := s.contaDaIntegracaoParaIA(ctx, contaID, conv, quem)
	for _, linha := range abertos {
		regras, ok := s.regrasDoFio(ctx, slug, linha.Tipo)
		if !ok {
			return fioDaConversa{}, errServicoSemRegras
		}
		f := fioDaConversa{linha: linha, regras: regras}
		if !f.aceita(quem, ic) {
			// Recusado só conta se o fio esperava resposta: o motivo é o que
			// a pessoa precisa saber ("a IA está desligada nas perguntas").
			recusou = recusou || f.esperaResposta()
			continue
		}
		candidatos = append(candidatos, f)
	}
	if f, ok := primeiroQueEspera(candidatos); ok {
		return f, nil
	}
	// Ninguém esperando: a IA não puxa assunto. A equipe e a automação podem
	// falar no chat da venda mais recente — o comprador já escreveu nele.
	if quem != enviaIA {
		if f, ok := maisRecente(candidatos); ok {
			return f, nil
		}
	}
	switch {
	case recusou && quem == enviaIA:
		return fioDaConversa{}, errIANoFio
	case recusou && len(candidatos) == 0:
		return fioDaConversa{}, errAutomacaoNoFio
	}
	return fioDaConversa{}, errNadaAResponder
}

// contaDaIntegracaoParaIA lê os interruptores da conta conectada, só quando
// quem envia é a IA — é o único que depende deles.
func (s *Servidor) contaDaIntegracaoParaIA(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, quem quemEnvia) *dbv1.IntegracaoConta {
	if quem != enviaIA {
		return nil
	}
	ic, err := s.q().IntegracaoDaConversaV1(ctx, dbv1.IntegracaoDaConversaV1Params{ConversationID: conv.ID, AccountID: contaID})
	if err != nil {
		return nil
	}
	return &ic
}

// primeiroQueEspera escolhe entre os fios que esperam resposta: a pergunta
// do anúncio antes (pública, e quem pergunta compara vendedores pela
// demora), depois o chat da venda que espera há mais tempo.
func primeiroQueEspera(fios []fioDaConversa) (fioDaConversa, bool) {
	var escolhido fioDaConversa
	achou := false
	for _, f := range fios {
		if !f.esperaResposta() {
			continue
		}
		if !achou || antesNaFila(f, escolhido) {
			escolhido, achou = f, true
		}
	}
	return escolhido, achou
}

func antesNaFila(a, b fioDaConversa) bool {
	if a.regras.RespostaUnica != b.regras.RespostaUnica {
		return a.regras.RespostaUnica
	}
	if a.regras.RespostaUnica {
		return a.linha.CriadaEm.Time.Before(b.linha.CriadaEm.Time)
	}
	return a.linha.UltimaEntradaEm.Time.Before(b.linha.UltimaEntradaEm.Time)
}

// maisRecente é o fio de várias respostas em que o cliente falou por último.
func maisRecente(fios []fioDaConversa) (fioDaConversa, bool) {
	var escolhido fioDaConversa
	achou := false
	for _, f := range fios {
		if f.regras.RespostaUnica || !f.linha.UltimaEntradaEm.Valid {
			continue
		}
		if !achou || f.linha.UltimaEntradaEm.Time.After(escolhido.linha.UltimaEntradaEm.Time) {
			escolhido, achou = f, true
		}
	}
	return escolhido, achou
}

// saidaDaIntegracao monta a saída da conversa de integração para o fio.
func (s *Servidor) saidaDaIntegracao(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, quem quemEnvia, escolhido *protocolo.Thread) (*saidaIntegracao, error) {
	if err := semDestino(conv); err != nil {
		return nil, err
	}
	slug := string(canalDaConversa(conv))
	srv, err := s.integracoes.Servico(slug)
	if err != nil {
		return nil, errIntegracaoSemDestino
	}
	ic, err := s.q().IntegracaoDaConversaV1(ctx, dbv1.IntegracaoDaConversaV1Params{ConversationID: conv.ID, AccountID: contaID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errIntegracaoSemDestino
	}
	if err != nil {
		return nil, err
	}
	if ic.Status != protocolo.ConexaoConectada {
		return nil, fmt.Errorf("%w: %s", errIntegracaoSemDestino, "a conta "+quemNaIntegracao(ic)+" está desconectada. Conecte de novo em Integrações")
	}
	fio, err := s.fioDaResposta(ctx, contaID, conv, quem, escolhido)
	if err != nil {
		return nil, err
	}
	origem := protocolo.OrigemIA
	switch quem {
	case enviaHumano:
		origem = protocolo.OrigemHumano
	case enviaAutomatico:
		origem = protocolo.OrigemAutomacao
	}
	return &saidaIntegracao{
		s: s, srv: srv, contaID: contaID, conversa: conv.ID, externa: ic.ExternoID, slug: slug,
		fio: fio, origem: origem,
	}, nil
}

func quemNaIntegracao(ic dbv1.IntegracaoConta) string {
	if ic.Usuario != "" {
		return ic.Usuario
	}
	return ic.ExternoID
}

type saidaIntegracao struct {
	s        *Servidor
	srv      integracao.Servico
	contaID  uuid.UUID
	conversa uuid.UUID
	externa  string
	slug     string
	fio      fioDaConversa
	origem   string
	// respondeu: o envio saiu. É o que diz ao turno que ele pode olhar o
	// próximo fio que espera.
	respondeu bool
}

func (i *saidaIntegracao) EnviarTexto(ctx context.Context, texto, idem string) (conversation.IDExterno, error) {
	if idem == "" {
		idem = uuid.NewString()
	}
	// As regras do fio valem para quem quer que envie: o pós-venda recusa a
	// mensagem inteira por um emoji, e o que passa do limite não se divide —
	// a plataforma aceita uma mensagem por vez.
	if i.fio.regras.SoLatin1 {
		texto = conversation.ParaLatin1(texto)
	}
	if limite := i.fio.regras.MaxCaracteres; limite > 0 && utf8.RuneCountInString(texto) > limite {
		return "", erroTextoLongo{limite: limite}
	}
	r, err := i.srv.Enviar(ctx, i.contaID, protocolo.PedidoDeEnvio{
		ContaExterna: i.externa,
		Thread:       protocolo.Thread{Tipo: i.fio.linha.Tipo, ID: i.fio.linha.Externo},
		Texto:        texto, Idempotencia: idem, Origem: i.origem,
	})
	if err != nil {
		i.registrarRecusa(ctx, err)
		return "", err
	}
	q := i.s.q()
	if err := q.MarcarSaidaDoFioV1(ctx, dbv1.MarcarSaidaDoFioV1Params{
		ConversationID: i.conversa, AccountID: i.contaID, Tipo: i.fio.linha.Tipo, Externo: i.fio.linha.Externo,
		Em: time.Now(),
	}); err != nil {
		i.s.log.WarnContext(ctx, "mensagem enviada, mas o fio não registrou a saída", "conversa", i.conversa, "fio", i.fio.chave(), "err", err)
	}
	i.respondeu = true
	if i.fio.regras.RespostaUnica {
		if _, err := q.ResponderThreadV1(ctx, dbv1.ResponderThreadV1Params{
			ConversationID: i.conversa, AccountID: i.contaID, Tipo: i.fio.linha.Tipo, Externo: i.fio.linha.Externo,
		}); err != nil {
			i.s.log.WarnContext(ctx, "resposta enviada, mas o fio não foi marcado como respondido", "conversa", i.conversa, "fio", i.fio.chave(), "err", err)
		}
	}
	i.s.publicarEvento(ctx, i.contaID, eventoConversaAlterada, i.conversa)
	if r.IDExterno == "" {
		return "", nil
	}
	return conversation.IDExterno(i.slug + ":" + r.IDExterno), nil
}

// registrarRecusa traz para o fio o que a plataforma disse: pergunta já
// respondida (por outra pessoa, pelo site) ou fora do ar não espera mais.
func (i *saidaIntegracao) registrarRecusa(ctx context.Context, err error) {
	var status string
	switch protocolo.CodigoDe(err) {
	case protocolo.ErroJaRespondida:
		_, _ = i.s.q().ResponderThreadV1(ctx, dbv1.ResponderThreadV1Params{
			ConversationID: i.conversa, AccountID: i.contaID, Tipo: i.fio.linha.Tipo, Externo: i.fio.linha.Externo,
		})
		i.s.publicarEvento(ctx, i.contaID, eventoConversaAlterada, i.conversa)
		return
	case protocolo.ErroBloqueada:
		status = "encerrada"
	default:
		return
	}
	if e := i.s.q().EncerrarThreadV1(ctx, dbv1.EncerrarThreadV1Params{
		ConversationID: i.conversa, AccountID: i.contaID, Tipo: i.fio.linha.Tipo, Externo: i.fio.linha.Externo,
		Status: status, Motivo: err.Error(),
	}); e != nil {
		i.s.log.WarnContext(ctx, "não registrei o fio fechado pela plataforma", "conversa", i.conversa, "err", e)
	}
	i.s.publicarEvento(ctx, i.contaID, eventoConversaAlterada, i.conversa)
}

func (i *saidaIntegracao) EnviarMidia(context.Context, conversation.TipoMidia, string, string, string, string) (conversation.IDExterno, error) {
	return "", errMidiaNoFio
}

// Digitando não existe nas plataformas de anúncio.
func (i *saidaIntegracao) Digitando(context.Context) error { return nil }

// Fio é o fio que a saída responde, como as mensagens o guardam.
func (i *saidaIntegracao) Fio() string { return i.fio.chave() }

// Regras são as regras do fio.
func (i *saidaIntegracao) Regras() protocolo.TipoDeThread { return i.fio.regras }

// fioDaSaida devolve o fio da saída, quando ela é de integração.
func fioDaSaida(sd saida) string {
	if i, ok := sd.(*saidaIntegracao); ok {
		return i.Fio()
	}
	return ""
}

// carimbarFio marca a mensagem gravada com o fio que ela respondeu: é como a
// thread do painel sabe qual resposta é de qual pergunta.
func (s *Servidor) carimbarFio(ctx context.Context, contaID, mensagemID uuid.UUID, sd saida) {
	fio := fioDaSaida(sd)
	if fio == "" {
		return
	}
	if err := s.q().DefinirThreadDaMensagemV1(ctx, dbv1.DefinirThreadDaMensagemV1Params{
		ID: mensagemID, AccountID: contaID, ThreadExterno: fio,
	}); err != nil {
		s.log.WarnContext(ctx, "não marquei o fio da resposta", "mensagem", mensagemID, "err", err)
	}
}

// partesParaOCanal adapta a resposta às regras do fio. Resposta única vai
// inteira numa mensagem só — a IA que costuma escrever em bolhas teria a
// segunda recusada —, cortada no limite; com limite e várias mensagens
// aceitas, cada parte que passa vira mais de uma.
func partesParaOCanal(texto string, partes []string, regras protocolo.TipoDeThread) []string {
	limpar := func(t string) string {
		t = strings.TrimSpace(negritoDoWhatsApp.ReplaceAllString(t, "$1"))
		if regras.SoLatin1 {
			t = conversation.ParaLatin1(t)
		}
		return t
	}
	if regras.RespostaUnica || regras.UmaMensagemPorVez {
		return []string{cortarNoLimite(limpar(texto), regras.MaxCaracteres)}
	}
	var out []string
	for _, p := range partes {
		p = limpar(p)
		if p == "" {
			continue
		}
		out = append(out, dividirPorCaracteres(p, regras.MaxCaracteres)...)
	}
	return out
}

// cortarNoLimite corta no último espaço antes do limite, com reticências. A
// regra do canal vai no prompt; isto é só a rede para quando o modelo passa.
func cortarNoLimite(texto string, limite int) string {
	if limite <= 0 || utf8.RuneCountInString(texto) <= limite {
		return texto
	}
	r := []rune(texto)[:limite-1]
	if i := strings.LastIndexAny(string(r), " \n"); i > len(string(r))/2 {
		return strings.TrimSpace(string(r)[:i]) + "…"
	}
	return string(r) + "…"
}

// dividirPorCaracteres quebra o texto em pedaços de até limite caracteres,
// preferindo o espaço.
func dividirPorCaracteres(texto string, limite int) []string {
	if limite <= 0 || utf8.RuneCountInString(texto) <= limite {
		return []string{texto}
	}
	var out []string
	r := []rune(texto)
	for len(r) > limite {
		corte := limite
		for j := limite; j > limite/2; j-- {
			if r[j] == ' ' || r[j] == '\n' {
				corte = j
				break
			}
		}
		out = append(out, strings.TrimSpace(string(r[:corte])))
		r = []rune(strings.TrimLeft(string(r[corte:]), " \n"))
	}
	if len(r) > 0 {
		out = append(out, string(r))
	}
	return out
}

// linhaDaIntegracao conta ao modelo o que ele está respondendo e com que
// regras: a resposta à pergunta de um anúncio é pública e definitiva, e isso
// muda o que se pode escrever.
func (s *Servidor) linhaDaIntegracao(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation) string {
	if !ehIntegracao(conv) {
		return ""
	}
	fio, err := s.fioDaResposta(ctx, contaID, conv, enviaIA, nil)
	if err != nil {
		return ""
	}
	slug := string(canalDaConversa(conv))
	m, _ := s.manifestoDe(ctx, slug)
	nome := nomeDaIntegracao(slug, m)
	r := fio.regras
	var b strings.Builder
	fmt.Fprintf(&b, "\n\nCanal: %s.", nome)
	if pergunta, err := s.q().UltimaFalaDoFioV1(ctx, dbv1.UltimaFalaDoFioV1Params{
		ConversationID: conv.ID, AccountID: contaID, ThreadExterno: fio.chave(),
	}); err == nil && strings.TrimSpace(pergunta) != "" {
		fmt.Fprintf(&b, " Você vai responder esta mensagem do cliente: \"%s\".", strings.TrimSpace(pergunta))
	}
	if linha := linhaDoAnuncioCitado(fio.contexto()); linha != "" {
		b.WriteString(" " + linha)
	}
	if r.Publica {
		b.WriteString(" A resposta é PÚBLICA: todos que abrirem o anúncio vão ler, e ela não pode ser editada nem apagada." +
			" Não escreva telefone, e-mail, WhatsApp, endereço nem link para fora da plataforma — ela proíbe e pode remover a resposta.")
	}
	switch {
	case r.RespostaUnica:
		b.WriteString(" Responda só esta pergunta, numa mensagem única e completa.")
	case r.UmaMensagemPorVez:
		b.WriteString(" Responda numa mensagem só, completa — a plataforma aceita uma mensagem por vez.")
	}
	if r.MaxCaracteres > 0 {
		fmt.Fprintf(&b, " No máximo %d caracteres.", r.MaxCaracteres)
	}
	if r.SoLatin1 {
		b.WriteString(" Sem emojis.")
	}
	b.WriteString(" Texto simples, sem *negrito* nem outra formatação.")
	return b.String()
}

// linhaDoAnuncioCitado descreve para o modelo o que o fio cita: o anúncio
// perguntado, ou a venda do chat pós-venda.
func linhaDoAnuncioCitado(c protocolo.Contexto) string {
	if c.PedidoID != "" {
		linha := "É a conversa privada com o comprador da venda " + c.PedidoID
		if c.Titulo != "" {
			linha += ", de \"" + c.Titulo + "\""
		}
		if c.Preco != nil {
			linha += ", total pago " + formatarPreco(*c.Preco, c.Moeda)
		}
		return linha + "."
	}
	if c.Titulo == "" {
		return ""
	}
	linha := fmt.Sprintf("O anúncio é \"%s\"", c.Titulo)
	if c.Preco != nil {
		linha += ", preço " + formatarPreco(*c.Preco, c.Moeda)
	}
	if c.Estoque != nil {
		linha += ", " + strconv.Itoa(*c.Estoque) + " em estoque"
	}
	return linha + "."
}

func formatarPreco(v float64, moeda string) string {
	if moeda == "" || moeda == "BRL" {
		// Arredonda o valor inteiro em centavos: arredondar só a fração faria
		// 10,999 virar "10,100".
		total := int64(math.Round(v * 100))
		inteiro, centavos := total/100, total%100
		s := strconv.FormatInt(inteiro, 10)
		var milhar []string
		for len(s) > 3 {
			milhar = append([]string{s[len(s)-3:]}, milhar...)
			s = s[:len(s)-3]
		}
		milhar = append([]string{s}, milhar...)
		return fmt.Sprintf("R$ %s,%02d", strings.Join(milhar, "."), centavos)
	}
	return fmt.Sprintf("%s %.2f", moeda, v)
}
