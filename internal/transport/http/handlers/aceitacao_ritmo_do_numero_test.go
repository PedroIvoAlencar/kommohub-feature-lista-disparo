package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
)

// janelaSempreAberta: os testes que olham a tela usam o relógio real, e a
// janela padrão (08h–20h, segunda a sábado) faria o resultado depender da hora
// em que a suíte roda.
var janelaSempreAberta = map[string]any{
	"interval_min_seconds": 20, "interval_max_seconds": 30, "max_per_hour": 100, "max_per_day": 500,
	"window_start_minute": 0, "window_end_minute": 1440, "weekdays": []int{0, 1, 2, 3, 4, 5, 6},
}

func ritmosNaAPI(t *testing.T, s *suite) []gen.NumberPacing {
	t.Helper()
	st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+s.ContaID.String()+"/outbound-pacing", nil)
	if st != http.StatusOK {
		t.Fatalf("GET outbound-pacing: %d — %s", st, corpo)
	}
	var out []gen.NumberPacing
	if err := json.Unmarshal(corpo, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func ritmoDe(t *testing.T, s *suite, fila string) gen.NumberPacing {
	t.Helper()
	for _, r := range ritmosNaAPI(t, s) {
		if r.Lane == fila {
			return r
		}
	}
	t.Fatalf("o número %q não está na lista do ritmo", fila)
	return gen.NumberPacing{}
}

func ajustarRitmo(t *testing.T, s *suite, fila string, corpo map[string]any) (int, []byte) {
	t.Helper()
	return s.fazerJSON(http.MethodPut, "/accounts/"+s.ContaID.String()+"/outbound-pacing/"+fila, corpo)
}

func comAjuste(base map[string]any, chave string, valor any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	out[chave] = valor
	return out
}

func enviadosEm(t *testing.T, s *suite) []time.Time {
	t.Helper()
	rows, err := s.DB.Query(context.Background(),
		`SELECT enviado_em FROM envios_automaticos WHERE account_id=$1 AND status='enviado' ORDER BY enviado_em`, s.ContaID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var t0 time.Time
		_ = rows.Scan(&t0)
		out = append(out, t0)
	}
	return out
}

// TestRitmoDoNumeroNaTela_Aceitacao: a tela mostra o ritmo de cada número com
// os padrões, recusa o que tiraria o freio dizendo por quê, e o que ela grava
// é o que o despachante passa a seguir.
func TestRitmoDoNumeroNaTela_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	ctx := context.Background()

	r := ritmoDe(t, s, numeroPrincipal)
	padrao := gen.PacingSettings{
		IntervalMinSeconds: 60, IntervalMaxSeconds: 180, MaxPerHour: 30, MaxPerDay: 200,
		WindowStartMinute: 480, WindowEndMinute: 1200, Weekdays: []int{1, 2, 3, 4, 5, 6},
	}
	if !iguais(r.Settings, padrao) || r.Status != gen.PacingStatusIdle || r.Queued != 0 || r.Name != "Número principal" {
		t.Errorf("número nunca configurado = %+v; queria os padrões, parado", r)
	}
	// Os padrões da tela (ritmo.Padrao) são os que a tabela dá à linha nova.
	if _, err := s.Srv.q().GarantirRitmoDoNumeroV1(ctx, dbv1.GarantirRitmoDoNumeroV1Params{AccountID: s.ContaID, Numero: numeroPrincipal}); err != nil {
		t.Fatal(err)
	}
	if r := ritmoDe(t, s, numeroPrincipal); !iguais(r.Settings, padrao) {
		t.Errorf("os padrões da tabela divergem dos da tela: %+v", r.Settings)
	}

	for _, caso := range []struct {
		nome, campo string
		valor       any
		msg         string
	}{
		{"intervalo abaixo do mínimo", "interval_min_seconds", 10, "O intervalo mínimo entre envios é de 20 segundos."},
		{"máximo menor que o mínimo", "interval_max_seconds", 19, "O intervalo máximo não pode ser menor que o mínimo."},
		{"hora acima do dia", "max_per_hour", 600, "O teto por hora não pode passar do teto por dia."},
		{"janela invertida", "window_start_minute", 1440, "A janela de horário precisa começar antes de terminar, dentro do dia."},
		{"sem dia", "weekdays", []int{}, "Escolha ao menos um dia da semana para as mensagens proativas."},
		{"dia inexistente", "weekdays", []int{7}, "Os dias da semana vão de 0 (domingo) a 6 (sábado)."},
	} {
		st, corpo := ajustarRitmo(t, s, numeroPrincipal, comAjuste(janelaSempreAberta, caso.campo, caso.valor))
		if st != http.StatusUnprocessableEntity || !strings.Contains(string(corpo), caso.msg) {
			t.Errorf("%s: %d — %s; queria 422 com %q", caso.nome, st, corpo, caso.msg)
		}
	}
	if st, _ := ajustarRitmo(t, s, uuid.NewString(), janelaSempreAberta); st != http.StatusNotFound {
		t.Errorf("número de fora da conta = %d, queria 404", st)
	}

	st, corpo := ajustarRitmo(t, s, numeroPrincipal, janelaSempreAberta)
	if st != http.StatusOK {
		t.Fatalf("ajustar: %d — %s", st, corpo)
	}
	var gravado gen.NumberPacing
	_ = json.Unmarshal(corpo, &gravado)
	if gravado.Settings.IntervalMinSeconds != 20 || gravado.Settings.IntervalMaxSeconds != 30 || len(gravado.Settings.Weekdays) != 7 {
		t.Errorf("ritmo devolvido = %+v", gravado.Settings)
	}

	// Com fila e número livre, a tela diz que está enviando.
	for i := range 6 {
		enfileirar(t, s, novaConversaDeTeste(t, s, "Lead", "55839000800"+string(rune('0'+i))), "oi", quintaDezHoras)
	}
	if r := ritmoDe(t, s, numeroPrincipal); r.Status != gen.PacingStatusSending || r.Queued != 6 {
		t.Errorf("com fila e livre = %s, %d na fila", r.Status, r.Queued)
	}

	// O despachante segue o ritmo gravado: de 20 a 30 segundos, não de 60 a 180.
	esvaziarFila(t, s, quintaDezHoras)
	enviados := enviadosEm(t, s)
	if len(enviados) != 6 {
		t.Fatalf("saíram %d, queria 6", len(enviados))
	}
	for i := 1; i < len(enviados); i++ {
		if d := enviados[i].Sub(enviados[i-1]); d < 20*time.Second || d > 30*time.Second+cicloDoDespachante {
			t.Errorf("intervalo %d = %s, fora de [20s, 30s]", i, d)
		}
	}

	// Logo depois de um envio, a tela diz que o número espera o intervalo, e até
	// quando. O esvaziamento acima rodou no relógio falso de 2030; daqui em
	// diante é o relógio real, então a vez do número volta a valer já.
	mustExec(t, s.DB, `UPDATE ritmo_dos_numeros SET proximo_envio_em = NULL WHERE account_id=$1`, s.ContaID)
	enfileirar(t, s, novaConversaDeTeste(t, s, "Lead", "5583900080101"), "oi", time.Now())
	enfileirar(t, s, novaConversaDeTeste(t, s, "Lead", "5583900080102"), "oi", time.Now())
	agora := time.Now()
	s.Srv.despacharUmaVez(ctx, agora)
	r = ritmoDe(t, s, numeroPrincipal)
	if r.Status != gen.PacingStatusScheduled || r.WaitReason == nil || *r.WaitReason != gen.Interval ||
		r.NextSendAt == nil || r.NextSendAt.Before(agora.Add(20*time.Second)) || r.NextSendAt.After(agora.Add(30*time.Second)) ||
		r.SentLastHour != 1 || r.Queued != 1 {
		t.Errorf("logo depois de enviar = %+v; queria esperando o intervalo de 20 a 30 s", r)
	}

	// Janela fechada hoje: a mensagem que puxa conversa espera a janela.
	hoje := int(time.Now().In(quintaDezHoras.Location()).Weekday())
	outrosDias := []int{}
	for d := range 7 {
		if d != hoje {
			outrosDias = append(outrosDias, d)
		}
	}
	if st, corpo := ajustarRitmo(t, s, numeroPrincipal, comAjuste(janelaSempreAberta, "weekdays", outrosDias)); st != http.StatusOK {
		t.Fatalf("ajustar: %d — %s", st, corpo)
	}
	mustExec(t, s.DB, `UPDATE ritmo_dos_numeros SET proximo_envio_em = NULL WHERE account_id=$1`, s.ContaID)
	if r := ritmoDe(t, s, numeroPrincipal); r.Status != gen.PacingStatusScheduled || r.WaitReason == nil || *r.WaitReason != gen.Window {
		t.Errorf("com a janela fechada hoje = %+v; queria esperando a janela", r)
	}
}

func iguais(a, b gen.PacingSettings) bool {
	sort.Ints(a.Weekdays)
	sort.Ints(b.Weekdays)
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

// TestNumeroPausadoRetomaPelaTela_Aceitacao: o número que pausou depois de
// três recusas aparece pausado, com o motivo e até quando; retomar faz a fila
// andar na hora, sem esperar os 30 minutos — e quem só lê não retoma.
func TestNumeroPausadoRetomaPelaTela_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	ctx := context.Background()
	for i := range 3 {
		enfileirar(t, s, novaConversaDeTeste(t, s, "Recusado", "559990000100"+string(rune('0'+i))), "oi", quintaDezHoras)
	}
	agora := quintaDezHoras
	for range 3 {
		s.Srv.despacharUmaVez(ctx, agora)
		agora = agora.Add(4 * time.Minute)
	}
	bom := novaConversaDeTeste(t, s, "Bom", "5583900090001")
	enfileirar(t, s, bom, "oi", agora)

	r := ritmoDe(t, s, numeroPrincipal)
	if r.Status != gen.PacingStatusPaused || r.PauseReason == nil || *r.PauseReason != "3 falhas seguidas no envio" ||
		r.PausedUntil == nil || !r.PausedUntil.After(agora) {
		t.Fatalf("depois de 3 recusas = %+v", r)
	}

	mustExec(t, s.DB, `UPDATE account_members SET role='viewer' WHERE account_id=$1 AND user_id=$2`, s.ContaID, s.UsuarioID)
	if st, _ := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/outbound-pacing/principal/resume", nil); st != http.StatusForbidden {
		t.Errorf("quem só lê retomou: %d", st)
	}
	mustExec(t, s.DB, `UPDATE account_members SET role='operator' WHERE account_id=$1 AND user_id=$2`, s.ContaID, s.UsuarioID)
	st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/outbound-pacing/principal/resume", nil)
	if st != http.StatusOK {
		t.Fatalf("retomar: %d — %s", st, corpo)
	}
	var retomado gen.NumberPacing
	_ = json.Unmarshal(corpo, &retomado)
	if retomado.Status == gen.PacingStatusPaused {
		t.Errorf("depois de retomar ainda pausado: %+v", retomado)
	}

	fim := esvaziarFila(t, s, agora)
	if !fim.Before(agora.Add(pausaPorFalhas)) {
		t.Errorf("a fila só andou em %s, depois do fim da pausa; retomar não adiantou", fim.Sub(agora))
	}
	var status string
	_ = s.DB.QueryRow(ctx, `SELECT status FROM envios_automaticos WHERE conversation_id=$1`, bom).Scan(&status)
	if status != "enviado" {
		t.Errorf("a mensagem depois de retomar = %s", status)
	}
}

// TestPedidosParaPararPausamONumero_Aceitacao: quando leads começam a pedir
// para parar depois das mensagens que puxam conversa, o número para de puxar
// conversa até alguém olhar — a pausa não acaba sozinha — e a equipe é avisada
// uma vez.
func TestPedidosParaPararPausamONumero_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	ctx := context.Background()
	mustExec(t, s.DB, `INSERT INTO ai_agents (account_id, model, system_prompt) VALUES ($1,'gpt-4o-mini','')`, s.ContaID)
	if st, corpo := ajustarRitmo(t, s, numeroPrincipal, janelaSempreAberta); st != http.StatusOK {
		t.Fatalf("ajustar: %d — %s", st, corpo)
	}

	// Os envios saem no passado recente; os pedidos para parar chegam agora,
	// pelo webhook, com o relógio de verdade.
	fones := []string{"5583900091001", "5583900091002", "5583900091003", "5583900091004"}
	for _, f := range fones {
		c := novaConversaDeTeste(t, s, "Lead", f)
		mustExec(t, s.DB, `UPDATE conversations SET chat_id=$2 WHERE id=$1`, c, f+"@s.whatsapp.net")
		enfileirar(t, s, c, "promoção da semana", time.Now().Add(-2*time.Hour))
	}
	// Quem pediu para parar há tempos e voltou a conversar recebe mensagem de
	// novo — e aquele pedido antigo não conta contra os envios de agora.
	voltou := novaConversaDeTeste(t, s, "Voltou", "5583900091010")
	mustExec(t, s.DB, `UPDATE conversations SET optout_em = now() - interval '10 days' WHERE id=$1`, voltou)
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at) VALUES ($1,$2,'in','lead','voltei', now() - interval '9 days')`, s.ContaID, voltou)
	enfileirar(t, s, voltou, "promoção da semana", time.Now().Add(-2*time.Hour))
	esvaziarFila(t, s, time.Now().Add(-2*time.Hour))
	var statusVoltou string
	_ = s.DB.QueryRow(ctx, `SELECT status FROM envios_automaticos WHERE conversation_id=$1`, voltou).Scan(&statusVoltou)
	if statusVoltou != "enviado" {
		t.Fatalf("quem voltou a conversar = %s, queria enviado", statusVoltou)
	}

	// Pedido para parar de quem nunca recebeu envio automático não conta.
	alheio := novaConversaDeTeste(t, s, "Alheio", "5583900091999")
	mustExec(t, s.DB, `UPDATE conversations SET chat_id='5583900091999@s.whatsapp.net' WHERE id=$1`, alheio)
	leadEscreve(t, s, "5583900091999@s.whatsapp.net", "Alheio", "parar", false)

	for _, f := range fones[:2] {
		leadEscreve(t, s, f+"@s.whatsapp.net", "Lead", "parar", false)
	}
	if r := ritmoDe(t, s, numeroPrincipal); r.Status == gen.PacingStatusPaused {
		t.Fatalf("pausou com 2 pedidos: %+v", r)
	}
	leadEscreve(t, s, fones[2]+"@s.whatsapp.net", "Lead", "parar", false)
	r := ritmoDe(t, s, numeroPrincipal)
	if r.Status != gen.PacingStatusPaused || r.PausedUntil != nil || r.PauseReason == nil || !strings.Contains(*r.PauseReason, "pediram para parar") {
		t.Fatalf("depois de 3 pedidos = %+v; queria pausado até retomar", r)
	}
	leadEscreve(t, s, fones[3]+"@s.whatsapp.net", "Lead", "parar", false)
	var avisos int
	_ = s.DB.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE account_id=$1 AND category='envios' AND title LIKE '%pedindo para parar%'`, s.ContaID).Scan(&avisos)
	if avisos != 1 {
		t.Errorf("avisos à equipe = %d, queria 1", avisos)
	}

	// Pausado até retomar: nem dois dias depois a fila anda.
	nova := novaConversaDeTeste(t, s, "Nova", "5583900091005")
	enfileirar(t, s, nova, "oi", time.Now())
	antes := len(s.WhatsApp.Em("/send/text"))
	s.Srv.despacharUmaVez(ctx, time.Now().Add(48*time.Hour))
	if len(s.WhatsApp.Em("/send/text")) != antes {
		t.Error("o número pausado por pedidos para parar voltou a enviar sozinho")
	}
	if st, corpo := s.fazerJSON(http.MethodPost, "/accounts/"+s.ContaID.String()+"/outbound-pacing/principal/resume", nil); st != http.StatusOK {
		t.Fatalf("retomar: %d — %s", st, corpo)
	}
	s.Srv.despacharUmaVez(ctx, time.Now().Add(48*time.Hour))
	if len(s.WhatsApp.Em("/send/text")) != antes+1 {
		t.Error("depois de retomar a fila não andou")
	}
}

// TestFilaNaTela_Aceitacao: a fila mostra o que espera a vez na ordem em que
// sai, com a previsão; filtra por número e por situação no servidor; pagina.
func TestFilaNaTela_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	conta := s.ContaID.String()
	// A previsão usa o relógio real; com a janela padrão, a hora em que a
	// suíte roda decidiria a ordem das previsões.
	if st, corpo := ajustarRitmo(t, s, numeroPrincipal, janelaSempreAberta); st != http.StatusOK {
		t.Fatalf("ajustar: %d — %s", st, corpo)
	}
	comercial := uuid.New()
	mustExec(t, s.DB, `INSERT INTO whatsapp_instances (id, account_id, name, token_ref, status, phone) VALUES ($1,$2,'Comercial','token-comercial','connected','5583911110000')`, comercial, s.ContaID)

	puxa := novaConversaDeTeste(t, s, "Puxada", "5583900092001")
	enfileirar(t, s, puxa, "promoção", quintaDezHoras)
	responde := novaConversaDeTeste(t, s, "Conversando", "5583900092002")
	mustExec(t, s.DB, `INSERT INTO messages (account_id, conversation_id, direction, author, body, created_at) VALUES ($1,$2,'in','lead','oi',$3)`,
		s.ContaID, responde, quintaDezHoras.Add(-time.Hour))
	enfileirar(t, s, responde, "respondendo", quintaDezHoras.Add(time.Minute))
	outra := novaConversaDeTeste(t, s, "Pelo comercial", "5583900092003")
	mustExec(t, s.DB, `INSERT INTO conversation_instances (conversation_id, instance_id) VALUES ($1,$2)`, outra, comercial)
	enfileirar(t, s, outra, "pelo outro número", quintaDezHoras.Add(2*time.Minute))

	pagina := func(consulta string) gen.OutboundQueuePage {
		t.Helper()
		st, corpo := s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/outbound-queue"+consulta, nil)
		if st != http.StatusOK {
			t.Fatalf("GET fila%s: %d — %s", consulta, st, corpo)
		}
		var p gen.OutboundQueuePage
		_ = json.Unmarshal(corpo, &p)
		return p
	}

	p := pagina("")
	if p.Total != 3 || len(p.Items) != 3 {
		t.Fatalf("fila = %d itens (total %d), queria 3", len(p.Items), p.Total)
	}
	// Quem está conversando sai antes de quem é puxado, mesmo tendo chegado depois.
	if p.Items[0].ConversationName != "Conversando" || p.Items[0].Kind != gen.Reply ||
		p.Items[1].ConversationName != "Puxada" || p.Items[1].Kind != gen.Proactive {
		t.Errorf("ordem = %s/%s, %s/%s", p.Items[0].ConversationName, p.Items[0].Kind, p.Items[1].ConversationName, p.Items[1].Kind)
	}
	porNome := map[string]gen.OutboundItem{}
	for _, it := range p.Items {
		porNome[it.ConversationName] = it
		if it.Status != gen.OutboundStatusQueued || it.Origin != gen.OutboundItemOriginAutomation || it.EstimatedAt == nil {
			t.Errorf("item %s = %+v", it.ConversationName, it)
		}
	}
	if porNome["Pelo comercial"].Lane != comercial.String() || porNome["Puxada"].Lane != numeroPrincipal {
		t.Errorf("números = %s, %s", porNome["Pelo comercial"].Lane, porNome["Puxada"].Lane)
	}
	// Na mesma fila, o de trás sai depois.
	if !porNome["Puxada"].EstimatedAt.After(*porNome["Conversando"].EstimatedAt) {
		t.Errorf("previsões: puxada %s, conversando %s", porNome["Puxada"].EstimatedAt, porNome["Conversando"].EstimatedAt)
	}

	if p := pagina("?lane=" + comercial.String()); p.Total != 1 || p.Items[0].ConversationName != "Pelo comercial" {
		t.Errorf("filtro por número = %+v", p)
	}
	if p := pagina("?per_page=1&page=2"); len(p.Items) != 1 || !p.HasNext || p.Items[0].ConversationName != "Puxada" {
		t.Errorf("página 2 de 1 = %+v", p)
	}

	// O que terminou vem depois do que espera, e o filtro de situação é do servidor.
	mustExec(t, s.DB, `UPDATE envios_automaticos SET status='falhou', motivo='O envio falhou: recusado.' WHERE conversation_id=$1`, outra)
	if p := pagina("?status=failed&status=uncertain"); p.Total != 1 || p.Items[0].Reason == nil || p.Items[0].EstimatedAt != nil {
		t.Errorf("só as falhas = %+v", p)
	}
	if p := pagina("?status=queued"); p.Total != 2 {
		t.Errorf("só a fila = %d", p.Total)
	}
	if st, _ := s.fazerJSON(http.MethodGet, "/accounts/"+conta+"/outbound-queue?status=perdido", nil); st != http.StatusBadRequest {
		t.Errorf("situação desconhecida = %d, queria 400", st)
	}

	// A tela do ritmo lista o número principal e o comercial.
	nomes := map[string]string{}
	for _, r := range ritmosNaAPI(t, s) {
		nomes[r.Lane] = r.Name
	}
	if nomes[numeroPrincipal] != "Número principal" || nomes[comercial.String()] != "Comercial" {
		t.Errorf("números no ritmo = %v", nomes)
	}
}

// TestMesmoAparelhoNumaFilaSo_Aceitacao: o número da conta que também foi
// trazido para a lista de números é um aparelho só. A conversa sem vínculo e a
// vinculada a ele entram na mesma fila — duas filas dobrariam o ritmo dele.
func TestMesmoAparelhoNumaFilaSo_Aceitacao(t *testing.T) {
	s := novaSuite(t, comHTTP(), comWhatsApp())
	ctx := context.Background()
	adotado := uuid.New()
	mustExec(t, s.DB, `INSERT INTO whatsapp_instances (id, account_id, name, token_ref, status) VALUES ($1,$2,'Loja',$3,'connected')`,
		adotado, s.ContaID, s.Creds.valores[credencial.TipoUazapiInstance])

	semVinculo := novaConversaDeTeste(t, s, "Antiga", "5583900093001")
	vinculada := novaConversaDeTeste(t, s, "Nova", "5583900093002")
	mustExec(t, s.DB, `INSERT INTO conversation_instances (conversation_id, instance_id) VALUES ($1,$2)`, vinculada, adotado)
	enfileirar(t, s, semVinculo, "oi", quintaDezHoras)
	enfileirar(t, s, vinculada, "oi", quintaDezHoras)

	rows, err := s.DB.Query(ctx, `SELECT DISTINCT numero FROM envios_automaticos WHERE account_id=$1`, s.ContaID)
	if err != nil {
		t.Fatal(err)
	}
	var filas []string
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		filas = append(filas, n)
	}
	rows.Close()
	if len(filas) != 1 || filas[0] != adotado.String() {
		t.Errorf("filas = %v; queria só a do número %s", filas, adotado)
	}
	ritmos := ritmosNaAPI(t, s)
	if len(ritmos) != 1 || ritmos[0].Lane != adotado.String() || ritmos[0].Queued != 2 {
		t.Errorf("números no ritmo = %+v; queria só a Loja, com 2 na fila", ritmos)
	}
}
