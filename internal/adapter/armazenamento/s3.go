// Package armazenamento guarda a mídia dos produtos e das conversas num bucket
// S3 privado.
package armazenamento

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/internal/domain/conversation"
)

// S3 é o Armazenamento sobre um bucket PRIVADO.
//
// Barato de propósito: um bucket por instalação, sem CloudFront e sem
// versionamento. O custo é armazenamento — centavos para um catálogo de
// produtos — mais as requisições. A assinatura da URL não toca a rede: é
// calculada localmente.
type S3 struct {
	cliente *s3.Client
	assinar *s3.PresignClient
	bucket  string
}

// Opcao ajusta o cliente. Existe para os testes apontarem o adapter real para
// um S3 falso — o mesmo molde de kommo.ComBase e instagram.ComBase.
type Opcao func(*opcoes)

type opcoes struct {
	endpoint string
}

// ComEndpoint aponta o cliente para outro servidor S3, com credencial fixa e
// endereço no caminho (bucket na URL, não no domínio). As credenciais do
// ambiente NÃO são lidas: um teste que pegasse o ~/.aws de quem roda gravaria
// num bucket de verdade.
func ComEndpoint(url string) Opcao {
	return func(o *opcoes) { o.endpoint = url }
}

// Novo monta o cliente com as credenciais do ambiente (na produção, o papel da
// task no ECS). Bucket vazio devolve nil: a aplicação roda sem armazenamento, e
// quem depende dele avisa que não está configurado em vez de estourar.
func Novo(ctx context.Context, bucket string, opcs ...Opcao) (*S3, error) {
	if strings.TrimSpace(bucket) == "" {
		return nil, nil
	}
	var o opcoes
	for _, f := range opcs {
		f(&o)
	}
	var cli *s3.Client
	if o.endpoint != "" {
		cfg := aws.Config{
			Region: "us-east-1",
			Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
				return aws.Credentials{AccessKeyID: "teste", SecretAccessKey: "teste"}, nil
			}),
			RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
			ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
		}
		cli = s3.NewFromConfig(cfg, func(so *s3.Options) {
			so.BaseEndpoint = aws.String(o.endpoint)
			so.UsePathStyle = true
		})
	} else {
		cfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, fmt.Errorf("credenciais da AWS para o bucket de mídia: %w", err)
		}
		cli = s3.NewFromConfig(cfg)
	}
	return &S3{cliente: cli, assinar: s3.NewPresignClient(cli), bucket: bucket}, nil
}

// As pastas do bucket. A separação não é arrumação: a varredura de órfãos
// percorre só `produtos/` (objeto sem produto apontando é sobra de upload), e
// áudio e anexo de conversa não podem cair nessa régua — pertencem a uma
// mensagem, não a um cadastro, e somem no expurgo da LGPD.
const (
	pastaProdutos = "produtos/"
	pastaAudios   = "audios/"
	pastaAnexos   = "anexos/"
)

// pastasDaConta são as pastas em que um objeto de conta pode morar — as que a
// conferência de dono aceita.
var pastasDaConta = []string{pastaProdutos, pastaAudios, pastaAnexos}

// prefixoDaConta é a fronteira entre clientes. Todo objeto de uma conta mora sob
// ela, e toda leitura confere o prefixo antes de assinar.
func prefixoDaConta(pasta string, contaID uuid.UUID) string {
	return pasta + contaID.String() + "/"
}

// Guardar grava sob o prefixo da conta, com nome novo e aleatório.
//
// O nome que o operador subiu NÃO vira a chave: "tabela.pdf" repetido em duas
// contas colidiria, e nome de arquivo carrega acento, espaço e barra — barra
// dentro do nome é o caminho mais curto para escrever fora da própria pasta. Do
// original guardamos só a extensão, que é o que o WhatsApp usa para exibir.
func (s *S3) Guardar(ctx context.Context, contaID uuid.UUID, nomeOriginal, tipoConteudo string, dados []byte) (string, error) {
	ext := strings.ToLower(path.Ext(nomeOriginal))
	if len(ext) > 8 {
		ext = ""
	}
	chave := prefixoDaConta(pastaProdutos, contaID) + uuid.NewString() + ext
	return chave, s.gravar(ctx, chave, tipoConteudo, dados)
}

// GuardarAudio grava a nota de voz sob a pasta de áudios da conta.
//
// Não há nome de arquivo aqui: a gravação nasce sem nome (o lead apertou o
// microfone, o atendente também), então a extensão sai do próprio MIME. Ela
// importa porque é por ela que o provedor e o navegador decidem se sabem tocar
// o arquivo.
func (s *S3) GuardarAudio(ctx context.Context, contaID uuid.UUID, mimeType string, dados []byte) (string, error) {
	chave := prefixoDaConta(pastaAudios, contaID) + uuid.NewString() + extensaoDeAudio(mimeType)
	return chave, s.gravar(ctx, chave, mimeType, dados)
}

// extensaoDeAudio traduz o MIME para o sufixo do arquivo. O padrão é .ogg
// porque o WhatsApp manda ogg/opus na esmagadora maioria das notas de voz.
func extensaoDeAudio(mimeType string) string {
	base, _, _ := strings.Cut(mimeType, ";")
	switch strings.ToLower(strings.TrimSpace(base)) {
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		return ".m4a"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	case "audio/webm", "video/webm":
		return ".webm"
	case "audio/aac":
		return ".aac"
	default:
		return ".ogg"
	}
}

// GuardarAnexo grava o arquivo de uma conversa sob a pasta de anexos da conta.
//
// Como no Guardar, o nome original não vira a chave; ele vai no
// Content-Disposition, que é o nome com que o navegador baixa. E só imagem,
// vídeo e PDF abrem no navegador (inline): qualquer outro tipo desce como
// download, para um HTML ou SVG que alguém mande nunca ser exibido a partir do
// bucket.
func (s *S3) GuardarAnexo(ctx context.Context, contaID uuid.UUID, nomeOriginal, tipoConteudo string, dados []byte) (string, error) {
	ext := strings.ToLower(path.Ext(nomeOriginal))
	if len(ext) > 8 || strings.ContainsAny(ext, " /\\") {
		ext = ""
	}
	if ext == "" {
		ext = extensaoDoTipo(tipoConteudo)
	}
	if strings.TrimSpace(tipoConteudo) == "" {
		tipoConteudo = "application/octet-stream"
	}
	chave := prefixoDaConta(pastaAnexos, contaID) + uuid.NewString() + ext
	disposicao := "attachment"
	if abreNoNavegador(tipoConteudo) {
		disposicao = "inline"
	}
	if nome := strings.TrimSpace(nomeOriginal); nome != "" {
		disposicao = mime.FormatMediaType(disposicao, map[string]string{"filename": nome})
	}
	if _, err := s.cliente.PutObject(ctx, &s3.PutObjectInput{
		Bucket:             aws.String(s.bucket),
		Key:                aws.String(chave),
		Body:               bytes.NewReader(dados),
		ContentType:        aws.String(tipoConteudo),
		ContentDisposition: aws.String(disposicao),
	}); err != nil {
		return "", fmt.Errorf("gravando o anexo no bucket: %w", err)
	}
	return chave, nil
}

// abreNoNavegador: imagem, vídeo e PDF são exibidos pelo navegador sem executar
// nada da página; o resto é baixado.
func abreNoNavegador(tipoConteudo string) bool {
	base, _, _ := strings.Cut(strings.ToLower(tipoConteudo), ";")
	base = strings.TrimSpace(base)
	switch {
	case base == "image/svg+xml":
		return false
	case strings.HasPrefix(base, "image/"), strings.HasPrefix(base, "video/"), base == "application/pdf":
		return true
	}
	return false
}

// extensaoDoTipo é o sufixo para o arquivo que chegou sem nome — a foto colada
// no painel, a mídia que o lead mandou.
func extensaoDoTipo(tipoConteudo string) string {
	base, _, _ := strings.Cut(strings.ToLower(tipoConteudo), ";")
	switch strings.TrimSpace(base) {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/heic":
		return ".heic"
	case "image/avif":
		return ".avif"
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "video/webm":
		return ".webm"
	case "video/3gpp":
		return ".3gp"
	case "application/pdf":
		return ".pdf"
	}
	return ""
}

func (s *S3) gravar(ctx context.Context, chave, tipoConteudo string, dados []byte) error {
	if _, err := s.cliente.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(chave),
		Body:        bytes.NewReader(dados),
		ContentType: aws.String(tipoConteudo),
	}); err != nil {
		return fmt.Errorf("gravando a mídia no bucket: %w", err)
	}
	return nil
}

// URLTemporaria assina um GET para UM objeto, depois de conferir que a chave
// está sob o prefixo da conta.
//
// Essa conferência é o que impede o pior caso do multi-tenant: uma chave que
// chega por caminho torto — id trocado numa requisição, linha copiada entre
// contas pela replicação de configuração — apontando para o arquivo de outro
// cliente. O banco já filtra por account_id; isto é a segunda tranca, no ponto
// em que o dado realmente sai.
func (s *S3) URLTemporaria(ctx context.Context, contaID uuid.UUID, chave string, validade time.Duration) (string, error) {
	if err := s.conferirDono(contaID, chave); err != nil {
		return "", err
	}
	req, err := s.assinar.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(chave),
	}, s3.WithPresignExpires(validade))
	if err != nil {
		return "", fmt.Errorf("assinando a URL da mídia: %w", err)
	}
	return req.URL, nil
}

// Apagar remove o objeto, com a mesma conferência de dono.
func (s *S3) Apagar(ctx context.Context, contaID uuid.UUID, chave string) error {
	if err := s.conferirDono(contaID, chave); err != nil {
		return err
	}
	if _, err := s.cliente.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(chave),
	}); err != nil {
		return fmt.Errorf("apagando a mídia do bucket: %w", err)
	}
	return nil
}

// conferirDono recusa chave fora dos prefixos da conta.
func (s *S3) conferirDono(contaID uuid.UUID, chave string) error {
	daConta := false
	for _, pasta := range pastasDaConta {
		daConta = daConta || strings.HasPrefix(chave, prefixoDaConta(pasta, contaID))
	}
	if !daConta {
		return fmt.Errorf("a mídia %q não pertence a esta conta", chave)
	}
	// ".." não tem significado especial para o S3, mas a chave vira caminho em
	// log e em ferramenta de linha de comando: recusar é barato.
	if strings.Contains(chave, "..") {
		return fmt.Errorf("chave de mídia inválida")
	}
	return nil
}

// Listar percorre o prefixo de produtos. Paginado porque um catálogo antigo
// passa dos mil objetos e o S3 devolve em páginas.
func (s *S3) Listar(ctx context.Context) ([]conversation.ObjetoDeMidia, error) {
	var out []conversation.ObjetoDeMidia
	p := s3.NewListObjectsV2Paginator(s.cliente, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
		Prefix: aws.String(pastaProdutos),
	})
	for p.HasMorePages() {
		pagina, err := p.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("listando a mídia do bucket: %w", err)
		}
		for _, o := range pagina.Contents {
			item := conversation.ObjetoDeMidia{Chave: aws.ToString(o.Key)}
			if o.Size != nil {
				item.Tamanho = *o.Size
			}
			if o.LastModified != nil {
				item.CriadoEm = *o.LastModified
			}
			out = append(out, item)
		}
	}
	return out, nil
}

// MarcarOrfao etiqueta o objeto para o ciclo de vida expirar aos 90 dias.
//
// Marcar em vez de apagar é deliberado: se a varredura errar — banco fora do ar
// no meio, consulta que devolveu menos produtos do que existem — o arquivo ainda
// tem 90 dias para alguém notar, em vez de sumir na hora.
func (s *S3) MarcarOrfao(ctx context.Context, chave string) error {
	if !strings.HasPrefix(chave, pastaProdutos) || strings.Contains(chave, "..") {
		return fmt.Errorf("chave fora do prefixo de produtos: %q", chave)
	}
	_, err := s.cliente.PutObjectTagging(ctx, &s3.PutObjectTaggingInput{
		Bucket:  aws.String(s.bucket),
		Key:     aws.String(chave),
		Tagging: &types.Tagging{TagSet: []types.Tag{{Key: aws.String("kommohub-orfao"), Value: aws.String("true")}}},
	})
	if err != nil {
		return fmt.Errorf("marcando a mídia órfã: %w", err)
	}
	return nil
}
