package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
	"github.com/agenciabs7/kommohub/internal/adapter/postgres/dbv1"
	"github.com/agenciabs7/kommohub/internal/domain/agent"
	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// A ferramenta que manda produto — foto, vídeo de demonstração, tabela em PDF.
//
// O modelo não adivinha o catálogo: a descrição da ferramenta ganha a lista dos
// produtos ativos com id, nome e a descrição que o operador escreveu. É o mesmo
// mecanismo de preencher_campo e agendar_followup, e pelo mesmo motivo — sem a
// lista, o esquema pediria um id que o modelo não conhece e a ferramenta nunca
// seria usada corretamente.
//
// Sem nenhum produto ativo a ferramenta não é oferecida: melhor não existir do
// que existir vazia e o modelo prometer ao lead uma foto que não vai chegar.

// ajustarEnviarProduto injeta o catálogo na descrição, ou remove a ferramenta.
func ajustarEnviarProduto(fs []agent.Ferramenta, produtos []dbv1.Product) []agent.Ferramenta {
	out := make([]agent.Ferramenta, 0, len(fs))
	for _, f := range fs {
		if f.Nome != "enviar_produto" {
			out = append(out, f)
			continue
		}
		if len(produtos) == 0 {
			continue
		}
		var b strings.Builder
		b.WriteString(f.Descricao)
		b.WriteString(" Envie apenas um destes, pelo produto_id, e só quando o lead demonstrar interesse no que ele mostra:")
		for _, p := range produtos {
			b.WriteString("\n- " + p.ID.String() + " (" + p.Name + ", " + rotuloDaMidia(p.MediaType) + ")")
			if d := strings.TrimSpace(p.Description); d != "" {
				b.WriteString(" — " + d)
			}
		}
		f.Descricao = b.String()
		out = append(out, f)
	}
	return out
}

func rotuloDaMidia(tipo string) string {
	switch tipo {
	case "video":
		return "vídeo"
	case "document":
		return "arquivo"
	default:
		return "imagem"
	}
}

// ferramentaEnviarProduto manda a mídia do produto ao lead e registra na thread.
//
// O envio é pelo MESMO número por onde o lead falou — a mesma regra da resposta
// de texto: mídia saindo de outro número chega como mensagem de desconhecido.
func (s *Servidor) ferramentaEnviarProduto(ctx context.Context, contaID uuid.UUID, conv dbv1.Conversation, args json.RawMessage) string {
	var a struct {
		ProdutoID string `json:"produto_id"`
	}
	_ = json.Unmarshal(args, &a)
	id, err := uuid.Parse(strings.TrimSpace(a.ProdutoID))
	if err != nil {
		return "não enviei: o produto_id veio inválido"
	}

	p, err := s.q().BuscarProdutoV1(ctx, dbv1.BuscarProdutoV1Params{ID: id, AccountID: contaID})
	if err != nil {
		return "esse produto não existe nesta conta"
	}
	if !p.Active {
		return fmt.Sprintf("o produto %q está inativo e não deve ser enviado", p.Name)
	}
	if strings.TrimSpace(p.MediaUrl) == "" && strings.TrimSpace(p.MediaKey) == "" {
		return fmt.Sprintf("o produto %q não tem arquivo cadastrado", p.Name)
	}
	saida, err := s.saidaDaConversa(ctx, contaID, conv, enviaIA)
	switch {
	case errors.Is(err, errSemTelefone), errors.Is(err, errSemWhatsApp):
		return "não há por onde enviar: a conversa não tem número"
	case err != nil:
		return "não há por onde enviar: " + err.Error()
	}

	// O endereço que vai para o provedor. Arquivo guardado por nós NÃO tem URL
	// permanente: é assinado agora, vale minutos e serve para um objeto só. Se
	// esse link vazar depois — log do provedor, print, encaminhamento — ele já
	// expirou. E a assinatura confere que a mídia pertence a esta conta antes de
	// existir, que é a tranca que impede o arquivo de um cliente sair por outro.
	endereco := p.MediaUrl
	if p.MediaKey != "" {
		if s.midia == nil {
			return "o arquivo deste produto está guardado, mas esta instalação não tem armazenamento configurado"
		}
		assinada, err := s.midia.URLTemporaria(ctx, contaID, p.MediaKey, validadeDaURLDeMidia)
		if err != nil {
			s.log.ErrorContext(ctx, "não assinei a URL da mídia do produto",
				"conta", contaID, "produto", p.ID, "err", err)
			return "não consegui preparar o arquivo para envio"
		}
		endereco = assinada
	}

	legenda := p.Caption
	if strings.TrimSpace(legenda) == "" {
		legenda = p.Name
	}
	externo, err := saida.EnviarMidia(ctx, conversation.TipoMidia(p.MediaType), endereco, legenda, p.FileName, uuid.NewString())
	if err != nil {
		return "não consegui enviar o arquivo: " + err.Error()
	}

	// Registra na thread com o MESMO id do provedor. É o que impede o eco de
	// voltar como mensagem de humano e assumir a conversa.
	idExterno := string(externo)
	var ref *string
	if idExterno != "" {
		ref = &idExterno
	}
	if _, err := s.q().InserirMensagemV1(ctx, dbv1.InserirMensagemV1Params{
		AccountID: contaID, ConversationID: conv.ID, Direction: "out", Author: "ai",
		Type: p.MediaType, Body: legenda, ExternalID: ref,
	}); err != nil {
		s.log.WarnContext(ctx, "produto enviado, mas não gravei na thread", "conversa", conv.ID, "err", err)
	}
	_ = s.q().TocarConversaV1(ctx, dbv1.TocarConversaV1Params{ID: conv.ID, AccountID: contaID})
	s.publicarEvento(ctx, contaID, eventoMensagemCriada, conv.ID)

	return fmt.Sprintf("%s de %q enviado ao lead", rotuloDaMidia(p.MediaType), p.Name)
}

// paraProdutoDoContrato mapeia a linha para o contrato.
func paraProdutoDoContrato(p dbv1.Product) gen.Product {
	out := gen.Product{
		ID: p.ID, Name: p.Name, Description: p.Description,
		MediaType: gen.ProductMediaType(p.MediaType),
		Active:    p.Active,
	}
	// A URL externa volta como está; o arquivo enviado por nós NÃO tem endereço
	// permanente — a tela mostra o nome, e o endereço é assinado só no envio.
	if p.MediaUrl != "" {
		u := p.MediaUrl
		out.MediaURL = &u
	}
	if p.MediaName != "" {
		n := p.MediaName
		out.MediaName = &n
	}
	if p.CreatedAt.Valid {
		t := p.CreatedAt.Time
		out.CreatedAt = &t
	}
	if p.Caption != "" {
		c := p.Caption
		out.Caption = &c
	}
	if p.FileName != "" {
		f := p.FileName
		out.FileName = &f
	}
	return out
}
