package handlers

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/adapter/whatsapp/uazapi"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// Vários números de WhatsApp na mesma conta.
//
// O modelo em uma frase: o SERVIDOR uazapi é da conta (URL e admin token vivem
// em credentials), e cada NÚMERO é uma instância nesse servidor, com token
// próprio guardado cifrado em whatsapp_instances.token_ref.
//
// Duas perguntas sustentam a funcionalidade inteira:
//
//	entrada — por qual número o lead escreveu?  (instanciaDoToken)
//	saída   — por qual número eu respondo?      (credenciaisDaConversa)
//
// A segunda tem uma regra que não se negocia: responde-se SEMPRE pelo número
// por onde o lead falou. Trocar de número no meio da conversa faz o lead
// receber mensagem de um desconhecido — e, do lado do WhatsApp, o histórico
// fica partido em dois chats.

// instanciaDoToken descobre por qual número a mensagem entrou.
//
// A comparação é feita com os tokens DECIFRADOS, um a um. Não dá para casar em
// SQL: o token_ref é cifrado com AES-GCM e nonce aleatório, então o mesmo token
// vira bytes diferentes a cada gravação. São poucos números por conta, e isto
// roda uma vez por mensagem.
func (s *Servidor) instanciaDoToken(ctx context.Context, contaID uuid.UUID, token string) (dbv1.WhatsappInstance, bool) {
	if token == "" || s.credenciais == nil {
		return dbv1.WhatsappInstance{}, false
	}
	instancias, err := s.q().ListarInstanciasWhatsappV1(ctx, contaID)
	if err != nil {
		s.log.WarnContext(ctx, "não consegui listar os números da conta", "conta", contaID, "err", err)
		return dbv1.WhatsappInstance{}, false
	}
	for _, i := range instancias {
		if i.TokenRef == "" {
			continue
		}
		claro, err := s.credenciais.AbrirRef(i.TokenRef)
		if err != nil {
			s.log.WarnContext(ctx, "token de um número não abriu", "conta", contaID, "instancia", i.ID, "err", err)
			continue
		}
		if claro == token {
			return i, true
		}
	}
	return dbv1.WhatsappInstance{}, false
}

// vincularConversaAoNumero grava por qual número a conversa entrou.
//
// Falhar aqui não derruba a ingestão: a mensagem já é do lead e precisa ser
// gravada. O custo de não ter o vínculo é a resposta sair pelo número
// principal — errado, mas recuperável na próxima mensagem.
func (s *Servidor) vincularConversaAoNumero(ctx context.Context, contaID, conversaID uuid.UUID, token string) {
	inst, ok := s.instanciaDoToken(ctx, contaID, token)
	if !ok {
		return
	}
	if err := s.q().VincularConversaAInstanciaV1(ctx, dbv1.VincularConversaAInstanciaV1Params{
		ConversationID: conversaID, InstanceID: inst.ID,
	}); err != nil {
		s.log.WarnContext(ctx, "não gravei de qual número veio a conversa",
			"conversa", conversaID, "instancia", inst.ID, "err", err)
	}
}

// credenciaisDaConversa devolve as credenciais do número POR ONDE ESTA CONVERSA
// entrou. É o que faz a IA e as automações responderem pelo mesmo número.
//
// Sem vínculo, cai nas credenciais da conta — que é o certo para toda a base
// criada quando havia um número só, e para a conta que segue com um só.
func (s *Servidor) credenciaisDaConversa(ctx context.Context, contaID, conversaID uuid.UUID) (conversation.Credenciais, error) {
	padrao, err := s.credenciaisWhatsApp(ctx, contaID)

	inst, errInst := s.q().InstanciaDaConversaV1(ctx, dbv1.InstanciaDaConversaV1Params{
		ConversationID: conversaID, AccountID: contaID,
	})
	if errors.Is(errInst, pgx.ErrNoRows) || errInst != nil || inst.TokenRef == "" {
		// Conversa da época do número único: as credenciais da conta são as
		// certas. Erro de leitura também cai aqui — melhor responder pelo
		// principal do que não responder.
		return padrao, err
	}
	if err != nil {
		// A conta não tem sequer a URL do servidor; sem ela o token do número
		// não leva a lugar nenhum.
		return padrao, err
	}
	if s.credenciais == nil {
		return padrao, nil
	}
	claro, errAbrir := s.credenciais.AbrirRef(inst.TokenRef)
	if errAbrir != nil {
		s.log.WarnContext(ctx, "token do número não abriu; respondendo pelo principal",
			"conversa", conversaID, "instancia", inst.ID, "err", errAbrir)
		return padrao, nil
	}
	padrao.InstanceToken = claro
	return padrao, nil
}

// atualizarStatusDosNumeros pergunta ao provedor, número a número, como está
// cada conexão — e grava o que voltou.
//
// Existe porque o status na tabela só era escrito pelo espelho da conta, que
// conhece UM número (o "principal"). Todo número acrescentado depois nascia
// `disconnected` e ficava assim para sempre, mesmo recebendo mensagem: na dakza,
// três números com conversa entrando apareciam todos como desconectados. Status
// que não acompanha a realidade é pior do que status nenhum — manda o operador
// reconectar o que já está conectado.
//
// A consulta é por número porque é o token de cada instância que responde por
// ela. Falha do provedor não derruba a lista: fica o último valor conhecido, que
// é o que já acontecia antes.
func (s *Servidor) atualizarStatusDosNumeros(ctx context.Context, contaID uuid.UUID, linhas []dbv1.WhatsappInstance) []dbv1.WhatsappInstance {
	if s.whatsapp == nil || s.credenciais == nil || len(linhas) == 0 {
		return linhas
	}
	base, err := s.credenciaisWhatsApp(ctx, contaID)
	if err != nil {
		return linhas
	}

	// Uma ida ao provedor por número, em paralelo: a tela lista poucos números e
	// não pode esperar as chamadas em fila.
	var wg sync.WaitGroup
	for i := range linhas {
		if linhas[i].TokenRef == "" {
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			claro, err := s.credenciais.AbrirRef(linhas[i].TokenRef)
			if err != nil {
				return
			}
			cr := base
			cr.InstanceToken = claro
			st, err := s.whatsapp.Status(ctx, cr)
			if err != nil {
				return
			}
			linhas[i].Status = string(st.Estado)
			if st.Telefone != "" {
				linhas[i].Phone = st.Telefone
			}
		}(i)
	}
	wg.Wait()

	// A gravação vem depois das consultas, e fora das goroutines: escrever em
	// paralelo na mesma conta só criaria disputa por conexão do pool para
	// guardar um dado que a próxima listagem reconsulta de qualquer forma.
	for _, l := range linhas {
		if l.TokenRef == "" {
			continue
		}
		if err := s.q().AtualizarInstanciaWhatsappV1(ctx, dbv1.AtualizarInstanciaWhatsappV1Params{
			ID: l.ID, AccountID: contaID, Status: l.Status, Phone: l.Phone,
		}); err != nil {
			s.log.WarnContext(ctx, "não gravei o status do número", "instancia", l.ID, "err", err)
		}
	}
	return linhas
}

// ---------------------------------------------------------------- painel

// ListWhatsappNumbers lista os números da conta.
func (s *Servidor) ListWhatsappNumbers(ctx context.Context, req gen.ListWhatsappNumbersRequestObject) (gen.ListWhatsappNumbersResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	linhas, err := s.q().ListarInstanciasWhatsappV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	linhas = s.atualizarStatusDosNumeros(ctx, req.AccountID, linhas)
	// A config vem numa consulta só: a tela lista os números e não pode fazer
	// uma ida ao banco por linha.
	cfgs, _ := s.q().ListarConfigsDosNumerosV1(ctx, req.AccountID)
	porID := make(map[uuid.UUID]dbv1.WhatsappInstanceSetting, len(cfgs))
	for _, c := range cfgs {
		porID[c.InstanceID] = c
	}

	out := make([]gen.WhatsappNumber, 0, len(linhas))
	for _, l := range linhas {
		n := paraNumeroV1(l)
		// Sem linha de config valem os padrões: IA atende, sem fonte declarada.
		ligada, fonte := true, ""
		if c, tem := porID[l.ID]; tem {
			ligada, fonte = c.AiEnabled, c.SourceLabel
		}
		n.AiEnabled = &ligada
		n.SourceLabel = &fonte
		out = append(out, n)
	}
	return gen.ListWhatsappNumbers200JSONResponse(out), nil
}

// AddWhatsappNumber acrescenta um número à conta.
func (s *Servidor) AddWhatsappNumber(ctx context.Context, req gen.AddWhatsappNumberRequestObject) (gen.AddWhatsappNumberResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe o apelido e o token do número.")
	}
	nome := strings.TrimSpace(req.Body.Name)
	if nome == "" {
		return nil, transport.BadRequest("Dê um apelido ao número, para distingui-lo dos outros.")
	}
	token := strings.TrimSpace(deref(req.Body.Token))
	telefone := strings.TrimSpace(deref(req.Body.Phone))

	// Sem token informado, adotamos o de uma instância que já existe no servidor
	// com este mesmo nome. É como se traz um número que já está no ar sem
	// ninguém copiar segredo — e o único caminho possível, porque o token de uma
	// instância não é recuperável depois da criação senão pela listagem.
	if token == "" {
		remotas, err := s.instanciasDoServidor(ctx, req.AccountID)
		if err != nil {
			return nil, err
		}
		for _, r := range remotas {
			if strings.EqualFold(strings.TrimSpace(r.Nome), nome) {
				token = r.Token
				if telefone == "" {
					telefone = r.Telefone
				}
				break
			}
		}
		if token == "" {
			return nil, transport.BadRequest(
				"Não achei no servidor um número com esse apelido. Confira o nome, ou informe o token da instância.")
		}
	}

	n, err := s.gravarNumero(ctx, req.AccountID, nome, token, telefone,
		deref(req.Body.SourceLabel), req.Body.AiEnabled)
	if err != nil {
		return nil, err
	}
	return gen.AddWhatsappNumber201JSONResponse(n), nil
}

// gravarNumero cifra o token, cria a linha e aplica a configuração inicial. É o
// miolo compartilhado entre adotar um número que já existe e criar um novo.
func (s *Servidor) gravarNumero(ctx context.Context, contaID uuid.UUID,
	nome, token, telefone, fonte string, iaLigada *bool,
) (gen.WhatsappNumber, error) {
	var zero gen.WhatsappNumber
	if s.credenciais == nil {
		return zero, transport.BadRequest("Este servidor está sem a chave de segredos; não dá para guardar o token do número.")
	}
	// Cifra ANTES de gravar: token em claro não pode sobreviver a um retry.
	selado, err := s.credenciais.SelarRef(token)
	if err != nil {
		return zero, transport.Interno(err)
	}

	criada, err := s.q().CriarInstanciaComTokenV1(ctx, dbv1.CriarInstanciaComTokenV1Params{
		AccountID: contaID, Name: nome, TokenRef: selado,
		Status: "disconnected", Phone: telefone,
	})
	if err != nil {
		// 23505 é violação de unicidade: o apelido já existe na conta. Vira 409
		// com a frase que diz o que fazer, não um 500 anônimo.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return zero, transport.Conflict("apelido_em_uso",
				"Já existe um número com esse apelido nesta conta. Escolha outro.")
		}
		return zero, transport.Interno(err)
	}

	// O webhook da instância PRECISA apontar para a nossa entrada — o fluxo de
	// parear registra e este não registrava: número adotado já conectado
	// seguia entregando mensagens para lugar nenhum, e o painel do cliente
	// só-WhatsApp ficava vazio sem nenhum erro em lugar algum. Best-effort
	// como no pareamento: a criação não falha por isso, mas o log aponta o
	// remédio (Sincronizar webhook, em Configurações › WhatsApp).
	if url := s.urlWebhookWhatsApp(contaID); url != "" {
		if dados, err := s.credenciais.Uazapi(ctx, contaID); err == nil {
			credsInstancia := conversation.Credenciais{
				ContaID: contaID.String(), URLServidor: dados.URL,
				AdminToken: dados.AdminToken, InstanceToken: token,
			}
			if err := s.whatsapp.RegistrarWebhook(ctx, credsInstancia, url, ""); err != nil {
				s.log.WarnContext(ctx, "número criado, mas o webhook não foi registrado no provedor",
					"conta", contaID, "numero", criada.ID, "err", err)
			}
		}
	}

	n := paraNumeroV1(criada)
	ligada := iaLigada == nil || *iaLigada
	cfg, err := s.q().SalvarConfigDoNumeroV1(ctx, dbv1.SalvarConfigDoNumeroV1Params{
		InstanceID: criada.ID, AiEnabled: ligada, SourceLabel: strings.TrimSpace(fonte),
	})
	if err != nil {
		// A configuração é acessório: o número já existe e funciona com os
		// padrões. Falhar aqui não pode desfazer o que deu certo.
		s.log.WarnContext(ctx, "número criado, mas a configuração inicial não gravou",
			"conta", contaID, "numero", criada.ID, "err", err)
		n.AiEnabled = &ligada
		return n, nil
	}
	n.AiEnabled = &cfg.AiEnabled
	n.SourceLabel = &cfg.SourceLabel
	return n, nil
}

// RemoveWhatsappNumber tira o número da conta.
//
// As conversas que vieram por ele NÃO são apagadas: o vínculo cai junto (a
// tabela tem ON DELETE CASCADE) e elas passam a responder pelo número
// principal. Apagar histórico de atendimento porque um número saiu do ar seria
// perder o que o cliente mais precisa.
func (s *Servidor) RemoveWhatsappNumber(ctx context.Context, req gen.RemoveWhatsappNumberRequestObject) (gen.RemoveWhatsappNumberResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	n, err := s.q().ApagarInstanciaV1(ctx, dbv1.ApagarInstanciaV1Params{ID: req.NumberID, AccountID: req.AccountID})
	if err != nil {
		return nil, transport.Interno(err)
	}
	if n == 0 {
		return nil, transport.NotFound("Número não encontrado nesta conta.")
	}
	return gen.RemoveWhatsappNumber204Response{}, nil
}

// paraNumeroV1 mapeia a linha para o contrato. has_token em vez do token: o
// segredo do cliente nunca volta para o navegador.
func paraNumeroV1(l dbv1.WhatsappInstance) gen.WhatsappNumber {
	n := gen.WhatsappNumber{
		ID: l.ID, Name: l.Name, Status: gen.WhatsappStatus(l.Status),
	}
	if l.Phone != "" {
		n.Phone = &l.Phone
	}
	tem := l.TokenRef != ""
	n.HasToken = &tem
	if l.ConnectedAt.Valid {
		t := l.ConnectedAt.Time
		n.ConnectedAt = &t
	}
	if l.CreatedAt.Valid {
		t := l.CreatedAt.Time
		n.CreatedAt = &t
	}
	return n
}

// iaAtendeNesteNumero diz se a IA responde na conversa, olhando o número por
// onde ela entrou.
//
// Falha de leitura e conversa sem vínculo respondem SIM: é o comportamento de
// quem nunca configurou nada, e de toda a base criada quando havia um número
// só. Silenciar a IA por causa de um erro de banco seria pior do que responder.
func (s *Servidor) iaAtendeNesteNumero(ctx context.Context, contaID, conversaID uuid.UUID) bool {
	cfg, err := s.q().IADoNumeroDaConversaV1(ctx, dbv1.IADoNumeroDaConversaV1Params{
		ConversationID: conversaID, AccountID: contaID,
	})
	if err != nil {
		return true
	}
	return cfg.AiEnabled
}

// fonteDoLead devolve o rótulo de origem do número por onde a conversa entrou
// ("Instagram", "Google Ads", "Loja Centro"). Vazio quando ninguém declarou.
func (s *Servidor) fonteDoLead(ctx context.Context, contaID, conversaID uuid.UUID) string {
	cfg, err := s.q().IADoNumeroDaConversaV1(ctx, dbv1.IADoNumeroDaConversaV1Params{
		ConversationID: conversaID, AccountID: contaID,
	})
	if err != nil {
		return ""
	}
	return cfg.SourceLabel
}

// linhaDaFonte conta ao modelo por onde o lead chegou.
//
// O mesmo negócio atende no número do Instagram e no da loja física, e a
// abordagem certa não é a mesma nos dois. Sem esta linha o modelo trata todo
// mundo igual — e o operador não tem como pedir outra coisa, porque o prompt é
// um só para a conta.
//
// Fonte vazia não vira linha nenhuma: prompt com "Origem: " pendurado é ruído
// que o modelo tenta interpretar.
func linhaDaFonte(fonte string) string {
	if strings.TrimSpace(fonte) == "" {
		return ""
	}
	return "\n\nEste lead chegou por: " + fonte + "."
}

// ---------------------------------------------------------------- provisão

// ListAvailableWhatsappNumbers pergunta ao servidor quais instâncias existem
// nele e devolve as que ainda não estão nesta conta.
func (s *Servidor) ListAvailableWhatsappNumbers(ctx context.Context, req gen.ListAvailableWhatsappNumbersRequestObject) (gen.ListAvailableWhatsappNumbersResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	remotas, err := s.instanciasDoServidor(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	nossas, err := s.q().ListarInstanciasWhatsappV1(ctx, req.AccountID)
	if err != nil {
		return nil, transport.Interno(err)
	}
	jaTemos := map[string]bool{}
	for _, n := range nossas {
		jaTemos[strings.ToLower(n.Name)] = true
	}

	out := make([]gen.AvailableWhatsappNumber, 0, len(remotas))
	for _, r := range remotas {
		if jaTemos[strings.ToLower(r.Nome)] {
			continue
		}
		item := gen.AvailableWhatsappNumber{Name: r.Nome}
		if r.Telefone != "" {
			item.Phone = &r.Telefone
		}
		st := r.Status()
		item.Status = &st
		con := r.Conectada
		item.Connected = &con
		out = append(out, item)
	}
	return gen.ListAvailableWhatsappNumbers200JSONResponse(out), nil
}

// ProvisionWhatsappNumber cria a instância no servidor e já a registra aqui.
//
// É o caminho sem copiar token: o token nasce na resposta da criação, é cifrado
// e gravado no mesmo passo. Se ele não vier, a instância existe no servidor e é
// inútil para nós — e não é recuperável depois. Por isso a falha é dura.
func (s *Servidor) ProvisionWhatsappNumber(ctx context.Context, req gen.ProvisionWhatsappNumberRequestObject) (gen.ProvisionWhatsappNumberResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil || strings.TrimSpace(req.Body.Name) == "" {
		return nil, transport.BadRequest("Dê um apelido ao número, para distingui-lo dos outros.")
	}
	nome := strings.TrimSpace(req.Body.Name)

	creds, err := s.credenciaisWhatsApp(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	criador, ok := s.whatsapp.(interface {
		CriarInstancia(context.Context, conversation.Credenciais, string) (uazapi.InstanciaRemota, error)
	})
	if !ok {
		return nil, transport.BadRequest("O provedor de WhatsApp deste ambiente não cria números.")
	}
	remota, err := criador.CriarInstancia(ctx, creds, nome)
	if err != nil {
		return nil, erroDoCanal(err)
	}
	n, err := s.gravarNumero(ctx, req.AccountID, nome, remota.Token, remota.Telefone,
		deref(req.Body.SourceLabel), req.Body.AiEnabled)
	if err != nil {
		return nil, err
	}
	return gen.ProvisionWhatsappNumber201JSONResponse(n), nil
}

// UpdateWhatsappNumberSettings liga/desliga a IA no número e declara a fonte.
func (s *Servidor) UpdateWhatsappNumberSettings(ctx context.Context, req gen.UpdateWhatsappNumberSettingsRequestObject) (gen.UpdateWhatsappNumberSettingsResponseObject, error) {
	if _, err := s.autorizarConta(ctx, req.AccountID); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, transport.BadRequest("Informe se a IA atende neste número.")
	}
	linha, err := s.q().BuscarInstanciaPorIDV1(ctx, dbv1.BuscarInstanciaPorIDV1Params{
		ID: req.NumberID, AccountID: req.AccountID,
	})
	if err != nil {
		return nil, transport.NotFound("Número não encontrado nesta conta.")
	}
	// O token é opcional e só serve para SUBSTITUIR: quem não manda o campo
	// mantém o que está gravado. Trocar aqui, em vez de exigir apagar e recadastrar
	// o número, preserva o vínculo das conversas que já entraram por ele.
	if token := strings.TrimSpace(deref(req.Body.Token)); token != "" {
		if s.credenciais == nil {
			return nil, transport.Interno(errors.New("cofre de credenciais indisponível"))
		}
		selado, err := s.credenciais.SelarRef(token)
		if err != nil {
			return nil, transport.Interno(err)
		}
		if err := s.q().AtualizarTokenInstanciaV1(ctx, dbv1.AtualizarTokenInstanciaV1Params{
			ID: linha.ID, AccountID: req.AccountID, TokenRef: selado,
		}); err != nil {
			return nil, transport.Interno(err)
		}
		linha.TokenRef = selado
	}

	cfg, err := s.q().SalvarConfigDoNumeroV1(ctx, dbv1.SalvarConfigDoNumeroV1Params{
		InstanceID: linha.ID, AiEnabled: req.Body.AiEnabled,
		SourceLabel: strings.TrimSpace(deref(req.Body.SourceLabel)),
	})
	if err != nil {
		return nil, transport.Interno(err)
	}
	n := paraNumeroV1(linha)
	n.AiEnabled = &cfg.AiEnabled
	n.SourceLabel = &cfg.SourceLabel
	return gen.UpdateWhatsappNumberSettings200JSONResponse(n), nil
}

// instanciasDoServidor lista o que existe no servidor uazapi da conta.
func (s *Servidor) instanciasDoServidor(ctx context.Context, contaID uuid.UUID) ([]uazapi.InstanciaRemota, error) {
	creds, err := s.credenciaisWhatsApp(ctx, contaID)
	if err != nil {
		return nil, err
	}
	listador, ok := s.whatsapp.(interface {
		ListarInstancias(context.Context, conversation.Credenciais) ([]uazapi.InstanciaRemota, error)
	})
	if !ok {
		return nil, transport.BadRequest("O provedor de WhatsApp deste ambiente não lista números.")
	}
	remotas, err := listador.ListarInstancias(ctx, creds)
	if err != nil {
		return nil, erroDoCanal(err)
	}
	return remotas, nil
}
