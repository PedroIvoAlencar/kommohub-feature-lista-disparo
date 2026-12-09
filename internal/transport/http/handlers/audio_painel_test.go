package handlers

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agenciabs7/kommohub/api/gen"
)

// ogg monta um arquivo Ogg mínimo com a duração pedida, para os testes terem um
// áudio de verdade em vez de bytes aleatórios que nenhum detector reconhece.
func ogg(segundos int) []byte {
	pagina := func(granulacao uint64) []byte {
		p := make([]byte, 27)
		copy(p, "OggS")
		binary.LittleEndian.PutUint64(p[6:14], granulacao)
		return p
	}
	return append(pagina(0), pagina(uint64(segundos)*48000)...)
}

// formulario monta um multipart com os campos na ORDEM pedida.
func formulario(t *testing.T, campos [][2]string, arquivo []byte, nomeArquivo string) *multipart.Reader {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	escreverArquivo := func() {
		if arquivo == nil {
			return
		}
		p, err := w.CreateFormFile("file", nomeArquivo)
		if err != nil {
			t.Fatalf("montando o arquivo: %v", err)
		}
		if _, err := p.Write(arquivo); err != nil {
			t.Fatalf("escrevendo o arquivo: %v", err)
		}
	}
	for _, c := range campos {
		if c[0] == "__arquivo__" {
			escreverArquivo()
			continue
		}
		if err := w.WriteField(c[0], c[1]); err != nil {
			t.Fatalf("montando o campo %s: %v", c[0], err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("fechando o multipart: %v", err)
	}
	return multipart.NewReader(&buf, w.Boundary())
}

// TestLerFormDeAudioNaoDependeDaOrdem: o navegador monta o FormData na ordem que
// quiser, e o arquivo pode vir antes ou depois dos campos. Assumir ordem aqui
// seria um envio que funciona no Chrome e some no Safari.
func TestLerFormDeAudioNaoDependeDaOrdem(t *testing.T) {
	audio := ogg(7)
	ordens := map[string][][2]string{
		"arquivo primeiro":   {{"__arquivo__", ""}, {"duration_seconds", "9"}, {"idempotency_key", "abc"}, {"takeover", "false"}},
		"arquivo por último": {{"duration_seconds", "9"}, {"idempotency_key", "abc"}, {"takeover", "false"}, {"__arquivo__", ""}},
	}
	for nome, campos := range ordens {
		f, err := lerFormDeAudio(formulario(t, campos, audio, "gravacao.ogg"))
		if err != nil {
			t.Fatalf("%s: erro inesperado: %v", nome, err)
		}
		if !bytes.Equal(f.dados, audio) {
			t.Errorf("%s: o arquivo veio diferente do enviado", nome)
		}
		if f.mime != "audio/ogg" {
			t.Errorf("%s: mime = %q, queria audio/ogg (lido do conteúdo)", nome, f.mime)
		}
		if f.segundos != 9 {
			t.Errorf("%s: segundos = %d, queria 9 (o navegador mediu)", nome, f.segundos)
		}
		if f.idempotencia != "abc" {
			t.Errorf("%s: idempotência = %q, queria abc", nome, f.idempotencia)
		}
		if f.takeover == nil || *f.takeover {
			t.Errorf("%s: takeover=false pedido explicitamente foi ignorado", nome)
		}
	}
}

// TestLerFormDeAudioSemArquivoReclama: pedir para gravar de novo é melhor do que
// mandar um áudio vazio para o lead.
func TestLerFormDeAudioSemArquivoReclama(t *testing.T) {
	if _, err := lerFormDeAudio(formulario(t, [][2]string{{"duration_seconds", "3"}}, nil, "")); err == nil {
		t.Error("multipart sem arquivo devia ser recusado")
	}
	if _, err := lerFormDeAudio(formulario(t, [][2]string{{"__arquivo__", ""}}, []byte{}, "vazio.ogg")); err == nil {
		t.Error("arquivo vazio devia ser recusado")
	}
}

// TestDetectarAudioLeOConteudo: o content-type da requisição é texto que
// qualquer cliente escreve; os primeiros bytes, não.
func TestDetectarAudioLeOConteudo(t *testing.T) {
	casos := map[string]struct {
		bytes   []byte
		querido string
	}{
		"ogg":  {[]byte("OggS\x00\x02"), "audio/ogg"},
		"webm": {[]byte{0x1A, 0x45, 0xDF, 0xA3, 0x01}, "audio/webm"},
		"mp4":  {append([]byte{0, 0, 0, 0x20}, []byte("ftypM4A ....")...), "audio/mp4"},
		"wav":  {[]byte("RIFF\x00\x00\x00\x00WAVEfmt "), "audio/wav"},
		"mp3":  {[]byte("ID3\x04\x00\x00\x00\x00\x00\x00\x00\x00"), "audio/mpeg"},
		"nada": {[]byte("isto aqui não é áudio nenhum"), ""},
	}
	for nome, c := range casos {
		if got := detectarAudio(c.bytes); got != c.querido {
			t.Errorf("%s: detectarAudio = %q, queria %q", nome, got, c.querido)
		}
	}
}

// armazenamentoFalso serve os testes de assinatura sem tocar a AWS.
type armazenamentoFalso struct {
	falhar bool
}

func (a *armazenamentoFalso) Guardar(context.Context, uuid.UUID, string, string, []byte) (string, error) {
	return "produtos/x/y", nil
}

func (a *armazenamentoFalso) GuardarAudio(context.Context, uuid.UUID, string, []byte) (string, error) {
	return "audios/x/y.ogg", nil
}

func (a *armazenamentoFalso) URLTemporaria(_ context.Context, _ uuid.UUID, chave string, _ time.Duration) (string, error) {
	if a.falhar {
		return "", errors.New("bucket fora do ar")
	}
	return "https://bucket.exemplo/" + chave + "?assinatura=xyz", nil
}

func (a *armazenamentoFalso) GuardarAnexo(context.Context, uuid.UUID, string, string, []byte) (string, error) {
	return "anexos/x/y.pdf", nil
}

func (a *armazenamentoFalso) Apagar(context.Context, uuid.UUID, string) error { return nil }

// TestMidiaAssinadaNaLeitura: a URL nasce na leitura da thread, a partir da
// chave — nunca vem guardada do banco, porque ela expira.
func TestMidiaAssinadaNaLeitura(t *testing.T) {
	s := NovoServidor(Deps{Midia: &armazenamentoFalso{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	m := s.comMidiaAssinada(context.Background(), uuid.New(), gen.Message{ID: uuid.New()}, "audios/x/y.ogg")
	if m.MediaURL == nil || *m.MediaURL == "" {
		t.Fatal("a mensagem com chave de mídia devia sair com URL assinada")
	}
}

// TestMidiaSemAssinaturaNaoDerrubaAThread: bucket fora do ar tira o player, não
// a conversa. Uma lista de mensagens que não carrega por causa de um áudio é um
// atendimento parado.
func TestMidiaSemAssinaturaNaoDerrubaAThread(t *testing.T) {
	s := NovoServidor(Deps{Midia: &armazenamentoFalso{falhar: true}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	texto := "[áudio transcrito] bom dia"
	m := s.comMidiaAssinada(context.Background(), uuid.New(),
		gen.Message{ID: uuid.New(), Transcription: &texto}, "audios/x/y.ogg")
	if m.MediaURL != nil {
		t.Error("sem assinar, a mensagem não pode sair com URL")
	}
	if m.Transcription == nil || *m.Transcription != texto {
		t.Error("a transcrição precisa sobreviver à falha do bucket — é o que resta para ler")
	}
}
