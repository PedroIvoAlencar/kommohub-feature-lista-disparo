// Command cutover executa o corte v1→v2 de uma conta: reponta o webhook do
// WhatsApp (uazapi) para a entrada da v2 e ajusta as inscrições do Kommo
// (registra a v2, remove o destino v1 quando pedido).
//
// É uma operação de PRODUÇÃO. O uazapi aceita VÁRIOS webhooks por instância
// (o inventário de 09/08/2026 mostrou contas com dois e até duplicados), então
// o corte tem dois movimentos, nesta ordem: registrar a v2 (action add) e
// DESATIVAR cada webhook ativo antigo (action update, enabled=false) — nunca
// deletar, porque desativar é reversível com um flip. A ordem importa: v2
// primeiro evita janela sem destino (mensagem de lead perdida); a sobreposição
// de segundos é coberta pelo dedupe global de external_id. Por padrão DRY-RUN;
// -gravar aplica, e sem -conta exige -todas. Toda escrita imprime o estado
// anterior completo: o banco não tem backup e a saída da task é a trilha de
// reversão.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agenciabs7/kommohub/internal/adapter/kommo"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/adapter/whatsapp/uazapi"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
	"github.com/agenciabs7/kommohub/internal/domain/credencial"
	"github.com/agenciabs7/kommohub/internal/platform/config"
	"github.com/agenciabs7/kommohub/internal/platform/crypto"
	"github.com/agenciabs7/kommohub/internal/platform/telemetry"
)

// eventosKommoV2 espelha o RunSyncImport: são os eventos que alimentam as
// automações da v2 (lead criado, etapa alterada).
var eventosKommoV2 = []string{"add_lead", "status_lead"}

func main() {
	if err := run(); err != nil {
		slog.Error("cutover falhou", slog.Any("err", err))
		os.Exit(1)
	}
}

func run() error {
	contaFlag := flag.String("conta", "", "id da conta a cortar (vazio = todas, útil só no dry-run)")
	gravar := flag.Bool("gravar", false, "aplica o corte (padrão: dry-run, só inventaria)")
	urlBase := flag.String("url", "https://app.agenciabs7.com.br/api", "base pública da API v2 que recebe os webhooks")
	removerPrefixo := flag.String("remover-prefixo", "", "remove do Kommo os destinos que começam com este prefixo (o v1); vazio = não remove nada")
	todas := flag.Bool("todas", false, "exigida para -gravar sem -conta: confirma que o corte é da base inteira de uma vez")
	flag.Parse()

	// Cortar a base inteira num comando só não pode ser um esquecimento de flag.
	if *gravar && *contaFlag == "" && !*todas {
		return fmt.Errorf("-gravar sem -conta cortaria TODAS as contas: passe -conta <id> (recomendado) ou confirme com -todas")
	}

	base := strings.TrimRight(*urlBase, "/")
	if base == "" {
		return fmt.Errorf("a flag -url não pode ser vazia: sem ela o corte apontaria o provedor para lugar nenhum")
	}
	// Remover o próprio destino da v2 seria cortar o galho em que sentamos.
	if *removerPrefixo != "" && strings.HasPrefix(base, strings.TrimRight(*removerPrefixo, "/")) {
		return fmt.Errorf("o prefixo de remoção %q alcança a própria URL da v2 (%s) — ajuste o prefixo", *removerPrefixo, base)
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := telemetry.NewLogger(cfg.LogLevel, cfg.Env, "cutover")

	ctx := context.Background()
	db, err := postgres.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	if cfg.SecretsKeyV1 == "" {
		return fmt.Errorf("SECRETS_KEY_V1 é obrigatória: o cutover precisa abrir as credenciais de cada conta")
	}
	abridor, err := crypto.NovoAbridorV1(cfg.SecretsKeyV1)
	if err != nil {
		return err
	}
	credenciais := credencial.NovoServico(postgres.NovoCredencialRepoV1(db), abridor)
	whatsapp := uazapi.New(log)

	contas, err := contasAlvo(ctx, db, *contaFlag)
	if err != nil {
		return err
	}

	modo := "DRY-RUN (inventário, nada gravado)"
	if *gravar {
		modo = "GRAVANDO o corte"
	}
	fmt.Printf("\n== Cutover v1→v2 — %s — %d conta(s) — destino %s ==\n", modo, len(contas), base)
	if *removerPrefixo != "" {
		fmt.Printf("   remoção no Kommo: destinos com prefixo %s\n", *removerPrefixo)
	}

	for _, c := range contas {
		fmt.Printf("\n─ conta %s (%s)\n", c.Name, c.ID)
		cortarWhatsApp(ctx, whatsapp, credenciais, c.ID, base, *gravar)
		ajustarKommo(ctx, credenciais, log, cfg.KommoBaseURL, c.ID, base, *removerPrefixo, *gravar)
	}

	fmt.Println()
	if !*gravar {
		fmt.Println("Foi só inventário. Confira os destinos atuais e rode de novo com -gravar (e -conta) para cortar.")
	}
	return nil
}

// cortarWhatsApp faz o corte na instância: garante a v2 registrada e ativa, e
// desativa os webhooks ativos antigos. Melhor esforço por conta: uma conta com
// credencial quebrada não pode impedir o inventário das demais. Re-rodar é
// seguro: v2 já presente não é re-adicionada, antigo já inativo não é tocado.
func cortarWhatsApp(ctx context.Context, prov *uazapi.Provider, credenciais *credencial.Servico, conta uuid.UUID, base string, gravar bool) {
	dados, err := credenciais.Uazapi(ctx, conta)
	if errors.Is(err, credencial.ErrNaoConfigurada) {
		fmt.Println("  whatsapp: sem credencial do uazapi — nada a repontar")
		return
	}
	if err != nil {
		fmt.Printf("  whatsapp: erro lendo credencial — %v\n", err)
		return
	}
	creds := conversation.Credenciais{
		ContaID:       conta.String(),
		URLServidor:   dados.URL,
		AdminToken:    dados.AdminToken,
		InstanceToken: dados.InstanceToken,
	}

	if st, err := prov.Status(ctx, creds); err == nil {
		fmt.Printf("  whatsapp: instância %s (%s)\n", st.Estado, st.Telefone)
	} else {
		fmt.Printf("  whatsapp: status indisponível — %v\n", err)
	}

	alvo := base + "/webhooks/whatsapp/" + conta.String()

	atuais, err := prov.ConsultarWebhook(ctx, creds)
	if err != nil {
		fmt.Printf("  whatsapp: não deu para ler os webhooks atuais — %v\n", err)
		// Sem o estado anterior não há trilha de reversão; gravar às cegas fica vetado.
		if gravar {
			fmt.Println("  whatsapp: [corte VETADO] sem o estado atual não há trilha de reversão")
		}
		return
	}

	// O plano nasce da leitura: a v2 entra se não estiver ativa; todo OUTRO
	// webhook ativo é desativado (o v1 e qualquer resto que responderia junto).
	var v2 *uazapi.EstadoWebhook
	var desativar []uazapi.EstadoWebhook
	for i, w := range atuais {
		fmt.Printf("  whatsapp: webhook atual id=%s url=%s ativo=%v eventos=%v exclui=%v\n",
			w.ID, w.URL, w.Ativo, w.Eventos, w.ExcluiMensagens)
		if w.URL == alvo {
			if v2 == nil {
				v2 = &atuais[i]
			}
			continue
		}
		if w.Ativo {
			desativar = append(desativar, w)
		}
	}
	if len(atuais) == 0 {
		fmt.Println("  whatsapp: NENHUM webhook registrado hoje (nem o v1)")
	}

	if v2 != nil && v2.Ativo && len(desativar) == 0 {
		fmt.Println("  whatsapp: corte já feito — só a v2 ativa")
		return
	}

	if !gravar {
		switch {
		case v2 == nil:
			fmt.Printf("  whatsapp: [plano] adicionaria %s\n", alvo)
		case !v2.Ativo:
			fmt.Printf("  whatsapp: [plano] reativaria a v2 (id=%s)\n", v2.ID)
		}
		for _, w := range desativar {
			fmt.Printf("  whatsapp: [plano] desativaria id=%s url=%s\n", w.ID, w.URL)
		}
		return
	}

	// Primeiro a v2 entra; só então o antigo sai. A ordem inversa abriria uma
	// janela sem destino nenhum — mensagem de lead que chega nela se perde.
	switch {
	case v2 == nil:
		if err := prov.AdicionarWebhook(ctx, creds, alvo); err != nil {
			fmt.Printf("  whatsapp: FALHA ao adicionar a v2 — %v (antigos ficam como estão)\n", err)
			return
		}
		fmt.Printf("  whatsapp: [corte] v2 adicionada url=%s\n", alvo)
	case !v2.Ativo:
		religado := *v2
		religado.Ativo = true
		if err := prov.AtualizarWebhook(ctx, creds, religado); err != nil {
			fmt.Printf("  whatsapp: FALHA ao reativar a v2 — %v (antigos ficam como estão)\n", err)
			return
		}
		fmt.Printf("  whatsapp: [corte] v2 reativada id=%s url=%s\n", v2.ID, alvo)
	}

	for _, w := range desativar {
		desligado := w
		desligado.Ativo = false
		if err := prov.AtualizarWebhook(ctx, creds, desligado); err != nil {
			// A v2 já está ativa: enquanto este erro persistir há entrega dupla.
			// Ruído recuperável (re-rodar a conta), mas precisa gritar na trilha.
			fmt.Printf("  whatsapp: FALHA ao desativar id=%s url=%s — %v — RE-RODE esta conta: até lá a entrega está DUPLA\n", w.ID, w.URL, err)
			continue
		}
		fmt.Printf("  whatsapp: [desativado] id=%s url=%s eventos=%v exclui=%v (reversão: update enabled=true)\n",
			w.ID, w.URL, w.Eventos, w.ExcluiMensagens)
	}
}

// ajustarKommo registra a inscrição da v2 e, quando pedido, remove o destino
// v1. Diferente do WhatsApp, aqui as inscrições ACUMULAM: registrar a v2 não
// tira o v1 — a remoção é passo próprio e explícito.
func ajustarKommo(ctx context.Context, credenciais *credencial.Servico, log *slog.Logger, baseKommo string, conta uuid.UUID, base, removerPrefixo string, gravar bool) {
	dados, err := credenciais.Kommo(ctx, conta)
	if errors.Is(err, credencial.ErrNaoConfigurada) {
		fmt.Println("  kommo: conta sem CRM — nada a ajustar")
		return
	}
	if err != nil {
		fmt.Printf("  kommo: erro lendo credencial — %v\n", err)
		return
	}
	cliente := kommo.New(dados.Subdominio, dados.Token, nil, conta.String(), log, kommo.ComBase(baseKommo))

	hooks, err := cliente.ListarWebhooks(ctx)
	if err != nil {
		fmt.Printf("  kommo: não deu para listar os webhooks — %v\n", err)
		return
	}

	alvo := base + "/webhooks/kommo/" + conta.String()
	temV2 := false
	var remover []kommo.Webhook
	for _, h := range hooks {
		fmt.Printf("  kommo: inscrição destino=%s eventos=%v\n", h.Destino, h.Eventos)
		if h.Destino == alvo {
			temV2 = true
		} else if removerPrefixo != "" && strings.HasPrefix(h.Destino, removerPrefixo) {
			remover = append(remover, h)
		}
	}
	if len(hooks) == 0 {
		fmt.Println("  kommo: nenhuma inscrição registrada hoje")
	}

	if !gravar {
		if !temV2 {
			fmt.Printf("  kommo: [plano] registraria %s (%v)\n", alvo, eventosKommoV2)
		}
		for _, h := range remover {
			fmt.Printf("  kommo: [plano] removeria %s (eventos=%v)\n", h.Destino, h.Eventos)
		}
		return
	}

	if !temV2 {
		if err := cliente.RegistrarWebhook(ctx, alvo, eventosKommoV2); err != nil {
			// O "Invalid URL" do Kommo esconde um caso: a URL já existe DESABILITADA
			// (o Kommo desativa um webhook após 100 respostas inválidas em 2h — o
			// que o bug do form-binding provocou) e o GET /webhooks não lista os
			// desativados, então ela some da leitura mas bloqueia o re-registro.
			// Curamos removendo o destino e registrando de novo — agora que o
			// endpoint responde 200, o novo não volta a ser desativado.
			fmt.Printf("  kommo: registro recusado (%v) — tentando remover o destino fantasma e re-registrar\n", err)
			if errRem := cliente.RemoverWebhook(ctx, alvo); errRem != nil {
				fmt.Printf("  kommo: não deu para remover o destino fantasma — %v\n", errRem)
			}
			if err := cliente.RegistrarWebhook(ctx, alvo, eventosKommoV2); err != nil {
				// Sem a v2 inscrita, remover o v1 deixaria a conta sem NENHUM destino
				// de eventos do CRM — melhor parar aqui e re-rodar depois.
				fmt.Printf("  kommo: FALHA ao registrar a v2 mesmo após limpar — %v — remoções adiadas\n", err)
				return
			}
		}
		fmt.Printf("  kommo: [registro] destino=%s eventos=%v\n", alvo, eventosKommoV2)
	}
	for _, h := range remover {
		// Os eventos removidos ficam na trilha: recolocar o v1 é registrar de
		// novo este mesmo destino com estes mesmos eventos.
		if err := cliente.RemoverWebhook(ctx, h.Destino); err != nil {
			fmt.Printf("  kommo: FALHA ao remover %s — %v\n", h.Destino, err)
		} else {
			fmt.Printf("  kommo: [remoção] destino=%s eventos=%v\n", h.Destino, h.Eventos)
		}
	}
}

func contasAlvo(ctx context.Context, db *pgxpool.Pool, conta string) ([]dbv1.Account, error) {
	q := dbv1.New(db)
	if conta != "" {
		id, err := uuid.Parse(conta)
		if err != nil {
			return nil, fmt.Errorf("id de conta inválido: %w", err)
		}
		c, err := q.BuscarContaV1(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("conta %s não encontrada: %w", conta, err)
		}
		return []dbv1.Account{c}, nil
	}
	return q.ListarTodasAsContasV1(ctx)
}
