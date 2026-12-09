package handlers

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/account"
)

// Ações de tarefa do Kommo.
//
// A propriedade que mais importa aqui não é criar a tarefa — é NÃO criar duas.
// A fila entrega ao menos uma vez e um redeploy no meio do processamento roda o
// job de novo; sem trava, cada reentrega empilha outra tarefa na agenda de um
// vendedor de verdade.

type kommoTarefasFake struct {
	account.KommoClient
	abertas       []account.Tarefa
	criadas       []account.NovaTarefa
	concluidas    map[int64]string
	lead          account.Lead
	erroAoListar  error
	erroAoCriar   error
	erroAoLerLead error
}

func (f *kommoTarefasFake) TarefasDoLead(context.Context, int64, bool) ([]account.Tarefa, error) {
	if f.erroAoListar != nil {
		return nil, f.erroAoListar
	}
	return f.abertas, nil
}

func (f *kommoTarefasFake) CriarTarefa(_ context.Context, t account.NovaTarefa) (int64, error) {
	if f.erroAoCriar != nil {
		return 0, f.erroAoCriar
	}
	f.criadas = append(f.criadas, t)
	return int64(100 + len(f.criadas)), nil
}

func (f *kommoTarefasFake) ConcluirTarefa(_ context.Context, id int64, resultado string) error {
	if f.concluidas == nil {
		f.concluidas = map[int64]string{}
	}
	f.concluidas[id] = resultado
	return nil
}

func (f *kommoTarefasFake) LeadPorID(context.Context, int64) (account.Lead, error) {
	if f.erroAoLerLead != nil {
		return account.Lead{}, f.erroAoLerLead
	}
	return f.lead, nil
}

// LeadsDoContato e CardMaisAntigo não são exercidos aqui: a conversa de teste
// entra sem telefone, então o alvo cai direto no lead vinculado.
func (f *kommoTarefasFake) LeadsDoContato(context.Context, int64) ([]account.Lead, error) {
	return []account.Lead{f.lead}, nil
}

func conversaComCard(lead int64) dbv1.Conversation {
	return dbv1.Conversation{ID: uuid.New(), Name: "Fulano", ExternalLeadID: &lead}
}

func acaoCriarTarefa(t *testing.T, a gen.ActionCriarTarefa) gen.AutomationAction {
	t.Helper()
	a.Type = gen.ActionCriarTarefaTypeCriarTarefa
	var ac gen.AutomationAction
	if err := ac.FromActionCriarTarefa(a); err != nil {
		t.Fatalf("montando a ação: %v", err)
	}
	return ac
}

func acaoConcluirTarefas(t *testing.T, a gen.ActionConcluirTarefas) gen.AutomationAction {
	t.Helper()
	a.Type = gen.ActionConcluirTarefasTypeConcluirTarefas
	var ac gen.AutomationAction
	if err := ac.FromActionConcluirTarefas(a); err != nil {
		t.Fatalf("montando a ação: %v", err)
	}
	return ac
}

// TestCriarTarefaNaoEmpilhaNaAgenda: card com tarefa aberta não ganha outra.
func TestCriarTarefaNaoEmpilhaNaAgenda(t *testing.T) {
	s := servidorDeTeste()
	kc := &kommoTarefasFake{abertas: []account.Tarefa{{ExternoID: 1, TipoID: 1}}}

	msg, ok := s.acaoCriarTarefa(context.Background(), conversaComCard(700), kc,
		acaoCriarTarefa(t, gen.ActionCriarTarefa{Text: "Ligar"}))

	if !ok {
		t.Errorf("não criar por já haver tarefa é sucesso, não falha: %s", msg)
	}
	if len(kc.criadas) != 0 {
		t.Errorf("criou mesmo com tarefa aberta: %+v", kc.criadas)
	}
	if !strings.Contains(msg, "já tem") {
		t.Errorf("o histórico da regra precisa dizer o motivo, veio: %q", msg)
	}
}

// TestCriarTarefaSemTravaCriaSempre: quem desliga a trava aceita a repetição.
func TestCriarTarefaSemTravaCriaSempre(t *testing.T) {
	s := servidorDeTeste()
	kc := &kommoTarefasFake{abertas: []account.Tarefa{{ExternoID: 1}}}
	nao := false

	if _, ok := s.acaoCriarTarefa(context.Background(), conversaComCard(700), kc,
		acaoCriarTarefa(t, gen.ActionCriarTarefa{Text: "Ligar", SkipIfOpen: &nao})); !ok {
		t.Fatal("devia ter criado")
	}
	if len(kc.criadas) != 1 {
		t.Errorf("criadas=%d, queria 1", len(kc.criadas))
	}
}

// TestCriarTarefaNaoEscreveSeNaoConsegueConferir: entre criar duplicata e não
// criar, quem reclama é o dono da agenda. Falha fechada.
func TestCriarTarefaNaoEscreveSeNaoConsegueConferir(t *testing.T) {
	s := servidorDeTeste()
	kc := &kommoTarefasFake{erroAoListar: errors.New("kommo fora do ar")}

	_, ok := s.acaoCriarTarefa(context.Background(), conversaComCard(700), kc,
		acaoCriarTarefa(t, gen.ActionCriarTarefa{Text: "Ligar"}))

	if ok {
		t.Error("sem conseguir conferir, não é sucesso")
	}
	if len(kc.criadas) != 0 {
		t.Errorf("criou às cegas: %+v", kc.criadas)
	}
}

// TestTarefaVaiParaOResponsavelDoCard: tarefa na agenda do usuário do token
// (que é robô) não é vista por ninguém.
func TestTarefaVaiParaOResponsavelDoCard(t *testing.T) {
	s := servidorDeTeste()
	kc := &kommoTarefasFake{lead: account.Lead{ExternoID: 700, ResponsavelExternoID: 4242}}

	if _, ok := s.acaoCriarTarefa(context.Background(), conversaComCard(700), kc,
		acaoCriarTarefa(t, gen.ActionCriarTarefa{Text: "Ligar"})); !ok {
		t.Fatal("devia ter criado")
	}
	if kc.criadas[0].Responsavel != 4242 {
		t.Errorf("responsável=%d, queria o dono do card (4242)", kc.criadas[0].Responsavel)
	}
}

// TestTarefaSaiMesmoSemLerOResponsavel: tarefa no lugar meio certo vale mais do
// que nenhuma — o Kommo põe no usuário do token.
func TestTarefaSaiMesmoSemLerOResponsavel(t *testing.T) {
	s := servidorDeTeste()
	kc := &kommoTarefasFake{erroAoLerLead: errors.New("403")}

	if _, ok := s.acaoCriarTarefa(context.Background(), conversaComCard(700), kc,
		acaoCriarTarefa(t, gen.ActionCriarTarefa{Text: "Ligar"})); !ok {
		t.Fatal("devia ter criado assim mesmo")
	}
	if kc.criadas[0].Responsavel != 0 {
		t.Errorf("responsável=%d, queria 0 (deixa com o Kommo)", kc.criadas[0].Responsavel)
	}
}

// TestPrazoDaTarefaEhRelativoAExecucao: uma regra vale para leads que chegam em
// dias diferentes; prazo absoluto nasceria vencido.
func TestPrazoDaTarefaEhRelativoAExecucao(t *testing.T) {
	s := servidorDeTeste()
	kc := &kommoTarefasFake{}
	trinta := int32(30)

	antes := time.Now()
	if _, ok := s.acaoCriarTarefa(context.Background(), conversaComCard(700), kc,
		acaoCriarTarefa(t, gen.ActionCriarTarefa{Text: "Ligar", DueInMinutes: &trinta})); !ok {
		t.Fatal("devia ter criado")
	}
	prazo := kc.criadas[0].Prazo
	if prazo.Before(antes.Add(29*time.Minute)) || prazo.After(time.Now().Add(31*time.Minute)) {
		t.Errorf("prazo=%v, queria ~30min à frente de agora", prazo)
	}

	// Sem prazo declarado, 24 horas.
	kc2 := &kommoTarefasFake{}
	if _, ok := s.acaoCriarTarefa(context.Background(), conversaComCard(700), kc2,
		acaoCriarTarefa(t, gen.ActionCriarTarefa{Text: "Ligar"})); !ok {
		t.Fatal("devia ter criado")
	}
	if d := time.Until(kc2.criadas[0].Prazo); d < 23*time.Hour || d > 25*time.Hour {
		t.Errorf("padrão=%v, queria ~24h", d)
	}
}

// TestConcluirSoFechaOTipoPedido: "fecha a tarefa de contato" não pode fechar a
// reunião que o vendedor marcou.
func TestConcluirSoFechaOTipoPedido(t *testing.T) {
	s := servidorDeTeste()
	kc := &kommoTarefasFake{abertas: []account.Tarefa{
		{ExternoID: 1, TipoID: 1}, // contato
		{ExternoID: 2, TipoID: 2}, // reunião
		{ExternoID: 3, TipoID: 1},
	}}
	contato := int64(1)

	msg, ok := s.acaoConcluirTarefas(context.Background(), conversaComCard(700), kc,
		acaoConcluirTarefas(t, gen.ActionConcluirTarefas{Result: "lead respondeu", TaskTypeID: &contato}))

	if !ok {
		t.Fatalf("devia ter concluído: %s", msg)
	}
	if len(kc.concluidas) != 2 {
		t.Fatalf("concluídas=%v, queria as duas de contato", kc.concluidas)
	}
	if _, fechou := kc.concluidas[2]; fechou {
		t.Error("fechou a reunião, que é de outro tipo")
	}
	if kc.concluidas[1] != "lead respondeu" {
		t.Errorf("resultado=%q", kc.concluidas[1])
	}
}

// TestConcluirSemTarefaAbertaEhSucesso: nada aberto é o estado desejado. Virar
// falha encheria o histórico da regra de vermelho sem nada errado ter havido.
func TestConcluirSemTarefaAbertaEhSucesso(t *testing.T) {
	s := servidorDeTeste()
	kc := &kommoTarefasFake{}

	msg, ok := s.acaoConcluirTarefas(context.Background(), conversaComCard(700), kc,
		acaoConcluirTarefas(t, gen.ActionConcluirTarefas{Result: "ok"}))

	if !ok {
		t.Errorf("card sem tarefa aberta não é falha: %s", msg)
	}
	if len(kc.concluidas) != 0 {
		t.Errorf("concluiu algo do nada: %v", kc.concluidas)
	}
}

// TestAcoesDeTarefaExigemKommo: conta em modo solo não pode entrar em pânico —
// vira resultado com ok=false, que o histórico registra.
func TestAcoesDeTarefaExigemKommo(t *testing.T) {
	s := servidorDeTeste()
	conv := conversaComCard(700)
	for _, ac := range []gen.AutomationAction{
		acaoCriarTarefa(t, gen.ActionCriarTarefa{Text: "Ligar"}),
		acaoConcluirTarefas(t, gen.ActionConcluirTarefas{Result: "ok"}),
	} {
		msg, ok := s.executarAcao(context.Background(), uuid.New(), conv, nil, ac)
		if ok || !strings.Contains(msg, "Kommo") {
			t.Errorf("sem Kommo devia recusar com motivo, veio (%v, %q)", ok, msg)
		}
	}
}
