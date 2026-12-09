package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// O que o modelo lê de cada mensagem da thread. Função pura, testada sem banco
// — o precedente é transcricaoDaConversa em resumo_unidade_test.go.

func msgDaThread(direction, author, tipo, body, transcricao string) dbv1.Message {
	return dbv1.Message{
		Direction: direction, Author: author, Type: tipo,
		Body: body, Transcription: transcricao,
		CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}
}

// B1: a fala do atendente humano precisa chegar MARCADA. Sem isso o modelo lê
// a promessa de uma pessoa como fala própria, e repete ou contradiz o que ela
// prometeu em nome da empresa.
func TestFalaDoAtendenteChegaMarcada(t *testing.T) {
	texto, papel, ok := textoDaMensagemParaLLM(msgDaThread("out", "human", "text", "Te mando o orçamento amanhã", ""))
	if !ok {
		t.Fatal("fala do atendente sumiu do histórico")
	}
	if papel != agent.PapelAgente {
		t.Errorf("papel = %v — humano continua sendo o lado da empresa, não o lead", papel)
	}
	if !strings.Contains(texto, "[atendente]") {
		t.Errorf("texto = %q, queria a marca [atendente]", texto)
	}

	// E a fala da própria IA NÃO ganha a marca — senão o modelo passa a achar
	// que uma pessoa disse tudo.
	texto, _, _ = textoDaMensagemParaLLM(msgDaThread("out", "ai", "text", "Posso te ajudar?", ""))
	if strings.Contains(texto, "[atendente]") {
		t.Errorf("fala da IA marcada como atendente: %q", texto)
	}
}

// B4: mídia sem texto não pode sumir. O lead manda "é esse aqui ó" + foto, e a
// foto desaparecia do contexto — a IA respondia como se nada tivesse chegado.
func TestMidiaDoLeadNaoSomeDoHistorico(t *testing.T) {
	casos := []struct {
		tipo  string
		quero string
	}{
		{"image", "imagem"},
		{"video", "vídeo"},
		{"document", "documento"},
	}
	for _, caso := range casos {
		texto, papel, ok := textoDaMensagemParaLLM(msgDaThread("in", "lead", caso.tipo, "", ""))
		if !ok {
			t.Errorf("%s do lead sumiu do histórico", caso.tipo)
			continue
		}
		if papel != agent.PapelLead {
			t.Errorf("%s: papel = %v, queria o lead", caso.tipo, papel)
		}
		if !strings.Contains(texto, caso.quero) {
			t.Errorf("%s: texto = %q, queria citar %q", caso.tipo, texto, caso.quero)
		}
	}

	// Mensagem sem tipo útil e sem texto continua fora: não há o que dizer.
	if _, _, ok := textoDaMensagemParaLLM(msgDaThread("in", "lead", "text", "   ", "")); ok {
		t.Error("mensagem vazia de verdade não devia entrar no histórico")
	}
}

// B5: o áudio da PRÓPRIA IA voltava rotulado como "[áudio transcrito]" — e o
// prompt ensina a tratar esse rótulo como possivelmente errado. O modelo
// passava a raciocinar sobre erros de transcrição das próprias palavras.
func TestAudioDaIANaoVoltaComoTranscricao(t *testing.T) {
	// Entrada: o rótulo vale, porque a transcrição pode ter erro.
	texto, _, _ := textoDaMensagemParaLLM(msgDaThread("in", "lead", "audio", "", "quero o box baú"))
	if !strings.Contains(texto, "[áudio transcrito]") {
		t.Errorf("áudio do lead = %q, queria o aviso de transcrição", texto)
	}

	// Saída: é a fala da própria IA. O texto é o que ela escreveu.
	texto, _, _ = textoDaMensagemParaLLM(msgDaThread("out", "ai", "audio", "", "Temos o box baú king"))
	if strings.Contains(texto, "[áudio transcrito]") {
		t.Errorf("a fala da IA voltou como transcrição alheia: %q", texto)
	}
	if !strings.Contains(texto, "box baú king") {
		t.Errorf("o conteúdo da fala da IA se perdeu: %q", texto)
	}
}

// Toda marca que o histórico produz tem de sair da resposta, senão o modelo
// que a copiar a manda ao lead. As marcas vêm das funções de verdade: marca
// nova sem par no limpador quebra aqui.
func TestTodaMarcaDoHistoricoSaiDaResposta(t *testing.T) {
	com := func(m dbv1.Message, nome string) dbv1.Message { m.MediaName = nome; return m }
	mensagens := []dbv1.Message{
		msgDaThread("out", "human", "audio", "", ""),
		msgDaThread("out", "ai", "image", "", ""),
		com(msgDaThread("out", "human", "document", "", ""), "proposta.pdf"),
		msgDaThread("in", "lead", "video", "", ""),
		msgDaThread("in", "lead", "location", "", ""),
		msgDaThread("in", "lead", "audio", "", "oi"),
		msgDaThread("in", "lead", "comment", "x", ""),
		msgDaThread("in", "lead", "question", "x", ""),
	}
	for _, m := range mensagens {
		texto, _, _ := textoDaMensagemParaLLM(m)
		// Tira o conteúdo e fica só com as marcas.
		marcas := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(texto, " oi"), " x"))
		if got := semMarcasDoHistorico(marcas); got != "" {
			t.Errorf("de %q sobrou %q", marcas, got)
		}
	}
	for _, minutos := range []int{90, 60 * 24 * 3, 60 * 24 * 20} {
		if marca := marcadorDeIntervalo(minutos); semMarcasDoHistorico(marca+" Oi!") != "Oi!" {
			t.Errorf("o intervalo %q não saiu", marca)
		}
	}
	if got := semMarcasDoHistorico("[atendente] [enviamos um áudio]"); got != "" {
		t.Errorf("a resposta de 27/10 virou %q", got)
	}
	// Colchete do próprio lojista não é marca.
	if got := semMarcasDoHistorico("[PROMOÇÃO] Colchão casal por R$ 999"); got != "[PROMOÇÃO] Colchão casal por R$ 999" {
		t.Errorf("texto legítimo virou %q", got)
	}
}

// Teto por mensagem: quarenta transcrições longas viram um prompt enorme.
// transcricaoDaConversa já corta em 600; o histórico do turno não cortava nada.
func TestMensagemLongaEhEncurtadaNoHistorico(t *testing.T) {
	longa := strings.Repeat("a", 2000)
	texto, _, _ := textoDaMensagemParaLLM(msgDaThread("in", "lead", "text", longa, ""))
	if len([]rune(texto)) > 700 {
		t.Errorf("mensagem entrou com %d runas — sem teto, 40 delas estouram o prompt", len([]rune(texto)))
	}
}

// B2: o contrato, a migração 00006 e o seed prometem cinco variáveis no system
// prompt. Nenhuma era interpolada — o cliente escrevia {{nome_lead}} e o
// modelo recebia as chaves literais.
func TestPromptDoAgenteInterpolaAsVariaveisPrometidas(t *testing.T) {
	d := dadosDoPrompt{
		NomeLead: "Maria Das Dores", Empresa: "Sonhar Colchões",
		Funil: "Vendas", EtapaAtual: "Proposta enviada",
		CamposPendentes: "orçamento, tamanho da cama",
	}
	prompt := "Você atende a {{empresa}}. Fale com {{nome_lead}}. " +
		"Ele está em {{etapa_atual}} do funil {{funil}}. Falta: {{campos_pendentes}}."

	out, desconhecidas := interpolarPromptDoAgente(prompt, d)
	for _, quero := range []string{"Sonhar Colchões", "Maria", "Proposta enviada", "Vendas", "orçamento"} {
		if !strings.Contains(out, quero) {
			t.Errorf("faltou %q no prompt interpolado: %s", quero, out)
		}
	}
	if strings.Contains(out, "{{") {
		t.Errorf("sobrou chave no prompt: %s", out)
	}
	if len(desconhecidas) != 0 {
		t.Errorf("variáveis desconhecidas = %v, queria nenhuma", desconhecidas)
	}
	// "Maria Das Dores" vira "Maria" — é como uma pessoa escreveria.
	if strings.Contains(out, "Das Dores") {
		t.Errorf("o nome inteiro entrou onde cabia só o primeiro: %s", out)
	}
}

// O GUARDA DO CACHE: prompt sem variável tem de sair byte a byte idêntico. O
// prompt é o prefixo compartilhado por todas as conversas da conta
// (prompt_cache_key); qualquer reescrita cosmética aqui joga fora o cache da
// conta inteira.
func TestPromptSemVariavelSaiIntacto(t *testing.T) {
	prompt := "Você atende a loja.\n\nSeja breve.   Use no máximo 3 frases.\n"
	out, _ := interpolarPromptDoAgente(prompt, dadosDoPrompt{NomeLead: "Maria"})
	if out != prompt {
		t.Errorf("prompt sem variáveis foi alterado — o cache da conta morre:\n%q\n%q", prompt, out)
	}
}

// Erro de digitação do operador não pode chegar ao modelo como chave crua, e
// quem chama precisa saber para avisar.
func TestVariavelDesconhecidaSomeEhEhReportada(t *testing.T) {
	out, desconhecidas := interpolarPromptDoAgente("Oi {{nome_do_lead}}, tudo bem?", dadosDoPrompt{NomeLead: "Ana"})
	if strings.Contains(out, "{{") {
		t.Errorf("a chave desconhecida chegou ao modelo: %s", out)
	}
	if len(desconhecidas) != 1 || desconhecidas[0] != "nome_do_lead" {
		t.Errorf("desconhecidas = %v, queria [nome_do_lead] para o log avisar o operador", desconhecidas)
	}
}

// Dado que falta não pode virar buraco na frase. "Oi !" é pior que "Oi!".
func TestVariavelSemDadoNaoDeixaBuraco(t *testing.T) {
	out, _ := interpolarPromptDoAgente("Oi {{nome_lead}}! Etapa: {{etapa_atual}}.", dadosDoPrompt{})
	if strings.Contains(out, " !") {
		t.Errorf("sobrou espaço antes da pontuação: %q", out)
	}
	if strings.Contains(out, "{{") {
		t.Errorf("sobrou chave: %q", out)
	}
}

// Evento do sistema não é fala de ninguém: não entra no histórico do modelo.
// Antes caía no papel padrão (o do lead), e "Conversa assumida pela equipe"
// chegava ao modelo como se o cliente tivesse escrito.
func TestEventoDoSistemaNaoViraFalaDoLead(t *testing.T) {
	casos := []dbv1.Message{
		msgDaThread("out", "system", "event", "Conversa assumida pela equipe", ""),
		msgDaThread("in", "system", "text", "Etapa alterada para Proposta", ""),
		msgDaThread("out", "human", "event", "IA pausada", ""),
	}
	for _, m := range casos {
		if texto, papel, ok := textoDaMensagemParaLLM(m); ok {
			t.Errorf("evento %q (autor %s, tipo %s) entrou no histórico como %v: %q",
				m.Body, m.Author, m.Type, papel, texto)
		}
	}
	// E a fala de verdade continua entrando.
	if _, _, ok := textoDaMensagemParaLLM(msgDaThread("in", "lead", "text", "quero o orçamento", "")); !ok {
		t.Error("a fala do lead sumiu do histórico")
	}
}
