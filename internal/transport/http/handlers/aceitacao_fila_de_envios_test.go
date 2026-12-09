package handlers

import (
	"context"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
)

// Relógio falso dos testes da fila: uma quinta às 10h no fuso da conta, longe
// de qualquer instante real (o ritmo só vale se tudo usar o mesmo relógio).
var quintaDezHoras = time.Date(2030, 1, 10, 10, 0, 0, 0, func() *time.Location {
	l, err := time.LoadLocation(fusoPadraoDoPainel)
	if err != nil {
		panic(err)
	}
	return l
}())

// esvaziarFila faz o que o despachante da API faz, com relógio falso: dá voltas
// de 5 em 5 segundos até a fila da conta esvaziar. Devolve o instante final.
func esvaziarFila(t *testing.T, s *suite, desde time.Time) time.Time {
	t.Helper()
	agora := desde
	for range 20000 {
		s.Srv.despacharUmaVez(context.Background(), agora)
		if filaDaConta(t, s) == 0 {
			return agora
		}
		agora = agora.Add(cicloDoDespachante)
	}
	t.Fatalf("a fila não esvaziou: %d na fila", filaDaConta(t, s))
	return agora
}

func filaDaConta(t *testing.T, s *suite) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(context.Background(),
		`SELECT count(*) FROM envios_automaticos WHERE account_id=$1 AND status='fila'`, s.ContaID).Scan(&n); err != nil {
		t.Fatalf("contando a fila: %v", err)
	}
	return n
}

// novaConversaDeTeste cria um lead que autorizou mensagens no cadastro: estes
// testes são do ritmo, e o consentimento tem os seus (TestConsentimento…).
func novaConversaDeTeste(t *testing.T, s *suite, nome, fone string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	mustExec(t, s.DB, `INSERT INTO conversations (id, account_id, name, phone, contato_autorizado_em, contato_autorizado_origem)
		VALUES ($1,$2,$3,$4, now(), 'cadastro')`, id, s.ContaID, nome, fone)
	return id
}

func enfileirar(t *testing.T, s *suite, conv uuid.UUID, texto string, agora time.Time) {
	t.Helper()
	if _, err := s.Srv.enfileirarEnvio(context.Background(), s.ContaID, EnvioAutomatico{
		Conversa: buscarConv(t, s.DB, conv), Origem: "automacao", Chave: "teste:" + uuid.NewString(), Texto: texto,
	}, agora); err != nil {
		t.Fatalf("enfileirar: %v", err)
	}
}

// TestFilaEspacaOsEnviosDoNumero_Aceitacao: dez mensagens para o mesmo número
// saem uma de cada vez, com espaços sorteados dentro da faixa — e cada uma
// vira fala na thread com o id do provedor.
func TestFilaEspacaOsEnviosDoNumero_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()
	for i := range 10 {
		conv := novaConversaDeTeste(t, s, "Lead", "55839000100"+string(rune('0'+i)))
		enfileirar(t, s, conv, "oi, tudo bem?", quintaDezHoras)
	}
	if n := len(s.WhatsApp.Em("/send/text")); n != 0 {
		t.Fatalf("enfileirar já enviou %d mensagens; quem envia é o despachante", n)
	}

	esvaziarFila(t, s, quintaDezHoras)

	if n := len(s.WhatsApp.Em("/send/text")); n != 10 {
		t.Fatalf("saíram %d mensagens, queria 10", n)
	}
	var enviados []time.Time
	rows, err := s.DB.Query(ctx, `SELECT enviado_em FROM envios_automaticos WHERE account_id=$1 AND status='enviado'`, s.ContaID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var t0 time.Time
		_ = rows.Scan(&t0)
		enviados = append(enviados, t0)
	}
	rows.Close()
	sort.Slice(enviados, func(i, j int) bool { return enviados[i].Before(enviados[j]) })
	espacos := map[time.Duration]bool{}
	for i := 1; i < len(enviados); i++ {
		d := enviados[i].Sub(enviados[i-1])
		// O mínimo é exato; o máximo ganha a granularidade do ciclo.
		if d < 60*time.Second || d > 180*time.Second+cicloDoDespachante {
			t.Errorf("intervalo %d = %s, fora de [60s, 180s]", i, d)
		}
		espacos[d] = true
	}
	if len(espacos) < 3 {
		t.Errorf("os espaços entre envios não variaram: %v", espacos)
	}
	var naThread int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM messages WHERE account_id=$1 AND author='ai' AND external_id LIKE 'wa-%'`, s.ContaID).Scan(&naThread)
	if naThread != 10 {
		t.Errorf("mensagens na thread com o id do provedor = %d, queria 10", naThread)
	}
}

// TestFilaNaoDuplicaEDoisDespachantesNaoAtropelam_Aceitacao: a mesma chave não
// entra duas vezes, e dois despachantes no mesmo instante mandam UMA
// mensagem pelo número, não duas.
func TestFilaNaoDuplicaEDoisDespachantesNaoAtropelam_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()
	conv := novaConversaDeTeste(t, s, "Ana", "5583900020001")
	pedido := EnvioAutomatico{Conversa: buscarConv(t, s.DB, conv), Origem: "cadencia", Chave: "cadencia:x:0", Texto: "passo 1"}
	for range 2 {
		if _, err := s.Srv.enfileirarEnvio(ctx, s.ContaID, pedido, quintaDezHoras); err != nil {
			t.Fatal(err)
		}
	}
	if n := filaDaConta(t, s); n != 1 {
		t.Fatalf("a mesma chave entrou %d vezes", n)
	}
	for _, f := range []string{"5583900020002", "5583900020003"} {
		enfileirar(t, s, novaConversaDeTeste(t, s, "Outro", f), "oi", quintaDezHoras)
	}

	// A trava em si, sem depender de corrida: reivindicar a vez duas vezes no
	// mesmo instante — a segunda não pode conseguir.
	q := s.Srv.q()
	if _, err := q.GarantirRitmoDoNumeroV1(ctx, dbv1.GarantirRitmoDoNumeroV1Params{AccountID: s.ContaID, Numero: "trava"}); err != nil {
		t.Fatal(err)
	}
	vez := dbv1.ReivindicarVezDoNumeroV1Params{
		Proximo: pgTimestamptz(quintaDezHoras.Add(time.Minute)), Agora: pgTimestamptz(quintaDezHoras),
		AccountID: s.ContaID, Numero: "trava",
	}
	if _, err := q.ReivindicarVezDoNumeroV1(ctx, vez); err != nil {
		t.Fatalf("a primeira reivindicação devia conseguir: %v", err)
	}
	if _, err := q.ReivindicarVezDoNumeroV1(ctx, vez); err == nil {
		t.Error("a segunda reivindicação no mesmo instante conseguiu — dois despachantes enviariam pelo mesmo número")
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Srv.despacharUmaVez(ctx, quintaDezHoras)
		}()
	}
	wg.Wait()
	if n := len(s.WhatsApp.Em("/send/text")); n != 1 {
		t.Errorf("dois despachantes no mesmo instante mandaram %d mensagens pelo número; queria 1", n)
	}
}

// TestFilaNaoReenviaOQueFicouIncerto_Aceitacao: o processo caiu com o item em
// 'enviando'. Não se sabe se saiu — então não sai de novo.
func TestFilaNaoReenviaOQueFicouIncerto_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	conv := novaConversaDeTeste(t, s, "Ana", "5583900030001")
	mustExec(t, s.DB, `INSERT INTO envios_automaticos (account_id, numero, conversation_id, origem, chave, texto, status, lease_ate)
		VALUES ($1,'principal',$2,'automacao','preso',  'oi', 'enviando', $3)`, s.ContaID, conv, quintaDezHoras.Add(-time.Minute))

	esvaziarFila(t, s, quintaDezHoras)
	s.Srv.despacharUmaVez(context.Background(), quintaDezHoras.Add(time.Hour))

	var status, motivo string
	_ = s.DB.QueryRow(context.Background(), `SELECT status, motivo FROM envios_automaticos WHERE chave='preso'`).Scan(&status, &motivo)
	if status != "incerto" || !strings.Contains(motivo, "Não reenviamos") {
		t.Errorf("item preso = %s (%s); queria incerto", status, motivo)
	}
	s.WhatsApp.NenhumaEm(t, "/send/text")
}

// TestFilaJanelaConversaEAssumida_Aceitacao: puxar conversa espera a janela de
// horário; responder quem escreveu não espera; e se um atendente assumiu antes
// da vez, a mensagem proativa não sai.
func TestFilaJanelaConversaEAssumida_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()
	noite := time.Date(2030, 1, 10, 21, 0, 0, 0, quintaDezHoras.Location())

	fria := novaConversaDeTeste(t, s, "Fria", "5583900040001")
	quente := novaConversaDeTeste(t, s, "Quente", "5583900040002")
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at) VALUES ($1,$2,'in','lead','ainda tem?',$3)`,
		s.ContaID, quente, noite.Add(-10*time.Minute))
	enfileirar(t, s, fria, "passando para saber", noite)
	enfileirar(t, s, quente, "tem sim!", noite)

	s.Srv.despacharUmaVez(ctx, noite)
	envios := s.WhatsApp.Em("/send/text")
	if len(envios) != 1 || !strings.Contains(string(envios[0].Corpo), "tem sim!") {
		t.Fatalf("às 21h saiu %d mensagem(ns); queria só a resposta a quem escreveu", len(envios))
	}
	// A noite inteira sem a proativa sair…
	for agora := noite.Add(5 * time.Minute); agora.Before(noite.Add(10 * time.Hour)); agora = agora.Add(10 * time.Minute) {
		s.Srv.despacharUmaVez(ctx, agora)
	}
	if n := len(s.WhatsApp.Em("/send/text")); n != 1 {
		t.Fatalf("a proativa saiu fora da janela: %d envios", n)
	}
	// …e às 08h ela sai.
	s.Srv.despacharUmaVez(ctx, time.Date(2030, 1, 11, 8, 0, 0, 0, noite.Location()))
	if n := len(s.WhatsApp.Em("/send/text")); n != 2 {
		t.Fatalf("às 08h saíram %d no total, queria 2", n)
	}

	// Assumida antes da vez: a proativa é cancelada, não enviada.
	assumida := novaConversaDeTeste(t, s, "Assumida", "5583900040003")
	enfileirar(t, s, assumida, "oi de novo", quintaDezHoras)
	mustExec(t, s.DB, `UPDATE conversations SET human=true WHERE id=$1`, assumida)
	esvaziarFila(t, s, time.Date(2030, 1, 11, 10, 0, 0, 0, noite.Location()))
	var status string
	_ = s.DB.QueryRow(ctx, `SELECT status FROM envios_automaticos WHERE conversation_id=$1`, assumida).Scan(&status)
	if status != "cancelado" {
		t.Errorf("proativa de conversa assumida = %s, queria cancelado", status)
	}
	if n := len(s.WhatsApp.Em("/send/text")); n != 2 {
		t.Errorf("mensagem para conversa assumida saiu: %d envios", n)
	}
}

// TestFilaPausaONumeroQueFalha_Aceitacao: três recusas seguidas pausam o número
// por 30 minutos e avisam a equipe; número desconectado pausa na primeira.
func TestFilaPausaONumeroQueFalha_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()
	for i := range 4 {
		enfileirar(t, s, novaConversaDeTeste(t, s, "Recusado", "559990000000"+string(rune('0'+i))), "oi", quintaDezHoras)
	}
	agora := quintaDezHoras
	for range 3 {
		s.Srv.despacharUmaVez(ctx, agora)
		agora = agora.Add(4 * time.Minute)
	}
	var falhas int
	var pausadoAte *time.Time
	_ = s.DB.QueryRow(ctx, `SELECT falhas_seguidas, pausado_ate FROM ritmo_dos_numeros WHERE account_id=$1 AND numero='principal'`, s.ContaID).Scan(&falhas, &pausadoAte)
	if falhas != 3 || pausadoAte == nil {
		t.Fatalf("depois de 3 recusas: %d falhas, pausa %v", falhas, pausadoAte)
	}
	antes := len(s.WhatsApp.Em("/send/text"))
	s.Srv.despacharUmaVez(ctx, agora) // ainda dentro da pausa
	if len(s.WhatsApp.Em("/send/text")) != antes {
		t.Error("o número pausado tentou enviar")
	}
	var avisos int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE account_id=$1 AND category='envios'`, s.ContaID).Scan(&avisos)
	if avisos != 1 {
		t.Errorf("avisos à equipe = %d, queria 1", avisos)
	}
}

// TestFilaPassoDeCadencia_Aceitacao: a cadência enfileira em vez de enviar, o
// passo avança uma vez só, e o envio sai pelo despachante — gravado na thread e
// contado na cadência.
func TestFilaPassoDeCadencia_Aceitacao(t *testing.T) {
	s := novaSuite(t, comWhatsApp())
	ctx := context.Background()
	conv := novaConversaDeTeste(t, s, "Bia", "5583900050001")
	cad := uuid.New()
	mustExec(t, s.DB, `INSERT INTO followup_cadences (id, account_id, name) VALUES ($1,$2,'Reengajar')`, cad, s.ContaID)
	mustExec(t, s.DB, `INSERT INTO followup_steps (cadence_id, sort, wait_minutes, message_template) VALUES ($1,0,0,'Oi {{nome}}, ainda tem interesse?')`, cad)
	mustExec(t, s.DB, `INSERT INTO followup_enrollments (account_id, cadence_id, conversation_id, lead_label, next_run_at) VALUES ($1,$2,$3,'Bia', now() - interval '1 minute')`,
		s.ContaID, cad, conv)

	r, err := s.Srv.RodarTickCadencia(ctx, s.ContaID)
	if err != nil || r.Sent != 1 {
		t.Fatalf("tick = %+v, %v; queria 1 passo na fila", r, err)
	}
	s.WhatsApp.NenhumaEm(t, "/send/text")
	if r, _ := s.Srv.RodarTickCadencia(ctx, s.ContaID); r.Sent != 0 {
		t.Errorf("o segundo tick enfileirou de novo: %+v", r)
	}

	esvaziarFila(t, s, quintaDezHoras)
	envio := s.WhatsApp.UmaEm(t, "/send/text").JSON(t)
	if texto, _ := envio["text"].(string); texto != "Oi Bia, ainda tem interesse?" {
		t.Errorf("texto = %q", texto)
	}
	var naThread, enviados int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM messages WHERE conversation_id=$1 AND author='ai'`, conv).Scan(&naThread)
	_ = s.DB.QueryRow(ctx, `SELECT sent_count FROM followup_cadences WHERE id=$1`, cad).Scan(&enviados)
	if naThread != 1 || enviados != 1 {
		t.Errorf("thread %d, contador da cadência %d; queria 1 e 1", naThread, enviados)
	}
}
