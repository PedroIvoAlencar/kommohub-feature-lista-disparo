package handlers

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// cadenciaDeDoisPassos cria uma cadência com dois passos imediatos e inscreve a
// conversa há dez minutos, com o primeiro passo vencido.
func cadenciaDeDoisPassos(t *testing.T, s *suite, conv uuid.UUID, pararAoResponder, pararNaEtapa bool) (cadencia, inscricao uuid.UUID) {
	t.Helper()
	cadencia, inscricao = uuid.New(), uuid.New()
	mustExec(t, s.DB, `INSERT INTO followup_cadences (id, account_id, name, stop_on_reply, stop_on_stage) VALUES ($1,$2,'Reengajar',$3,$4)`,
		cadencia, s.ContaID, pararAoResponder, pararNaEtapa)
	mustExec(t, s.DB, `INSERT INTO followup_steps (cadence_id, sort, wait_minutes, message_template) VALUES
		($1,0,0,'Oi {{nome}}, ainda tem interesse?'), ($1,1,0,'Passando para saber se posso ajudar')`, cadencia)
	mustExec(t, s.DB, `INSERT INTO followup_enrollments (id, account_id, cadence_id, conversation_id, lead_label, next_run_at, created_at)
		VALUES ($1,$2,$3,$4,'Bia', now() - interval '1 minute', now() - interval '10 minutes')`, inscricao, s.ContaID, cadencia, conv)
	return cadencia, inscricao
}

// vencerProximoPasso deixa o próximo passo pronto para o tick e tira o
// cooldown de 15 minutos que o passo anterior deixou na conversa.
func vencerProximoPasso(t *testing.T, s *suite, inscricao, conv uuid.UUID) {
	t.Helper()
	mustExec(t, s.DB, `UPDATE followup_enrollments SET next_run_at = now() - interval '1 minute' WHERE id=$1`, inscricao)
	mustExec(t, s.DB, `UPDATE automation_dispatches SET created_at = now() - interval '1 hour' WHERE conversation_id=$1`, conv)
}

func leadRespondeNaCadencia(t *testing.T, s *suite, conv uuid.UUID, quando string) {
	t.Helper()
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at)
		VALUES ($1,$2,'in','lead','pode ser, me fala mais', now() - $3::interval)`, s.ContaID, conv, quando)
}

func situacaoDaInscricao(t *testing.T, s *suite, inscricao uuid.UUID) (status, motivo, etapa string) {
	t.Helper()
	if err := s.DB.QueryRow(context.Background(),
		`SELECT status, stop_reason, start_stage FROM followup_enrollments WHERE id=$1`, inscricao).Scan(&status, &motivo, &etapa); err != nil {
		t.Fatalf("lendo a inscrição: %v", err)
	}
	return status, motivo, etapa
}

func passosNaFila(t *testing.T, s *suite) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(context.Background(),
		`SELECT count(*) FROM envios_automaticos WHERE account_id=$1 AND origem='cadencia'`, s.ContaID).Scan(&n); err != nil {
		t.Fatalf("contando os passos: %v", err)
	}
	return n
}

// TestCadenciaParaQuandoOLeadResponde_Aceitacao: o lead que voltou a escrever
// não recebe o próximo passo, a inscrição para com o motivo "replied" e a
// cadência conta a resposta uma vez só. Mensagem de antes da inscrição não
// conta como resposta.
func TestCadenciaParaQuandoOLeadResponde_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()
	conv := novaConversaDeTeste(t, s, "Bia", "5583900060001")
	leadRespondeNaCadencia(t, s, conv, "1 hour")
	cad, insc := cadenciaDeDoisPassos(t, s, conv, true, true)

	if r, err := s.Srv.RodarTickCadencia(ctx, s.ContaID); err != nil || r.Sent != 1 {
		t.Fatalf("primeiro tick = %+v, %v; a fala de antes da inscrição não pode parar a cadência", r, err)
	}

	leadRespondeNaCadencia(t, s, conv, "0 seconds")
	vencerProximoPasso(t, s, insc, conv)
	r, err := s.Srv.RodarTickCadencia(ctx, s.ContaID)
	if err != nil || r.Sent != 0 || r.Stopped != 1 {
		t.Fatalf("tick depois da resposta = %+v, %v; queria nenhum envio e a inscrição encerrada", r, err)
	}
	if n := passosNaFila(t, s); n != 1 {
		t.Errorf("passos na fila = %d; o segundo não podia ter entrado", n)
	}
	if status, motivo, _ := situacaoDaInscricao(t, s, insc); status != "stopped" || motivo != "replied" {
		t.Errorf("inscrição %s/%s; queria stopped/replied", status, motivo)
	}

	if r, _ := s.Srv.RodarTickCadencia(ctx, s.ContaID); r.Stopped != 0 {
		t.Errorf("o tick seguinte voltou a encerrar: %+v", r)
	}
	var respondidos int
	_ = s.DB.QueryRow(ctx, `SELECT replied_count FROM followup_cadences WHERE id=$1`, cad).Scan(&respondidos)
	if respondidos != 1 {
		t.Errorf("respostas contadas na cadência = %d, queria 1", respondidos)
	}
}

// TestCadenciaSemPararAoResponderSegue_Aceitacao: com "parar ao responder"
// desligado, a resposta do lead não interrompe a sequência.
func TestCadenciaSemPararAoResponderSegue_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()
	conv := novaConversaDeTeste(t, s, "Bia", "5583900060002")
	_, insc := cadenciaDeDoisPassos(t, s, conv, false, true)

	if r, err := s.Srv.RodarTickCadencia(ctx, s.ContaID); err != nil || r.Sent != 1 {
		t.Fatalf("primeiro tick = %+v, %v", r, err)
	}
	leadRespondeNaCadencia(t, s, conv, "0 seconds")
	vencerProximoPasso(t, s, insc, conv)
	if r, err := s.Srv.RodarTickCadencia(ctx, s.ContaID); err != nil || r.Sent != 1 {
		t.Fatalf("segundo tick = %+v, %v; a cadência devia seguir", r, err)
	}
	if status, _, _ := situacaoDaInscricao(t, s, insc); status != "done" {
		t.Errorf("inscrição %s; queria done depois do último passo", status)
	}
}

// TestCadenciaParaQuandoOLeadMudaDeEtapa_Aceitacao: a etapa de partida é a do
// primeiro passo. Mudar antes dele não para (a regra que inscreve costuma
// mover o card logo em seguida); mudar depois para, com "stage_changed".
func TestCadenciaParaQuandoOLeadMudaDeEtapa_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()
	conv := novaConversaDeTeste(t, s, "Bia", "5583900060003")
	mustExec(t, s.DB, `UPDATE conversations SET funnel='Vendas', stage='Novo' WHERE id=$1`, conv)
	_, insc := cadenciaDeDoisPassos(t, s, conv, true, true)
	mustExec(t, s.DB, `UPDATE conversations SET stage='Follow-up' WHERE id=$1`, conv)

	if r, err := s.Srv.RodarTickCadencia(ctx, s.ContaID); err != nil || r.Sent != 1 {
		t.Fatalf("primeiro tick = %+v, %v; a mudança de antes do primeiro passo não para", r, err)
	}
	if _, _, etapa := situacaoDaInscricao(t, s, insc); etapa != "Vendas › Follow-up" {
		t.Errorf("etapa de partida = %q, queria a do primeiro passo", etapa)
	}

	mustExec(t, s.DB, `UPDATE conversations SET funnel='Pós-venda' WHERE id=$1`, conv)
	vencerProximoPasso(t, s, insc, conv)
	r, err := s.Srv.RodarTickCadencia(ctx, s.ContaID)
	if err != nil || r.Sent != 0 || r.Stopped != 1 {
		t.Fatalf("tick depois de trocar de funil = %+v, %v; queria a inscrição encerrada sem envio", r, err)
	}
	if status, motivo, _ := situacaoDaInscricao(t, s, insc); status != "stopped" || motivo != "stage_changed" {
		t.Errorf("inscrição %s/%s; queria stopped/stage_changed", status, motivo)
	}
}
