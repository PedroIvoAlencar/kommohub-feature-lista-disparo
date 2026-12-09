// Package elevenlabs implementa a porta agent.Voz sobre a API de
// text-to-speech da ElevenLabs.
package elevenlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agenciabs7/kommohub/internal/domain/agent"
)

// modeloFlashV25 é o modelo fixo da síntese. Flash porque a resposta em áudio
// disputa o tempo que o lead está esperando: ~75ms de latência de modelo,
// português entre as línguas suportadas e o menor custo por caractere da
// família. Os modelos de mais qualidade (multilingual_v2, v3) são para
// narração longa — numa nota de voz de WhatsApp a diferença não paga o preço.
const modeloFlashV25 = "eleven_flash_v2_5"

// formatoOpus48k64 é Ogg Opus 48kHz — o formato NATIVO de nota de voz do
// WhatsApp. Sair daqui no formato certo poupa a conversão do provedor e é o
// que conversation.DuracaoDeAudio sabe ler (a duração vem da última página
// Ogg).
const formatoOpus48k64 = "opus_48000_64"

// vozPadraoPTBR vale quando a conta não escolheu voz. "Rachel" é a voz
// premade mais estável do catálogo público da ElevenLabs (o mesmo id em toda
// conta) e fala português pelo modelo flash. Vale trocar por uma voz validada
// a ouvido em pt-BR quando o piloto rodar — é uma const, não um contrato.
const vozPadraoPTBR = "21m00Tcm4TlvDq8ikWAM"

// timeoutSintese cobre a chamada inteira de síntese. Maior que o do turno de
// texto não pode ser: quem espera é o lead.
const timeoutSintese = 30 * time.Second

// tetoDeAudioSintetizado corta leituras desgovernadas do corpo — nenhuma nota
// de voz legítima chega perto disso.
const tetoDeAudioSintetizado = 16 << 20

type Cliente struct {
	chave   string
	baseURL string
	http    *http.Client
}

var _ agent.Voz = (*Cliente)(nil)

// NovoCliente monta o cliente. baseURL vazio cai no endpoint público — a
// mesma resolução de llm.NovoOpenAI, e é o que deixa o adapter apontável para
// um servidor de teste sem tocar em produção.
func NovoCliente(chave, baseURL string) *Cliente {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.elevenlabs.io/v1"
	}
	return &Cliente{
		chave:   chave,
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: timeoutSintese},
	}
}

// Sintetizar converte o texto em fala. vozID vazio usa a voz padrão em
// português. Devolve Ogg Opus e o MIME correspondente.
func (c *Cliente) Sintetizar(ctx context.Context, texto, vozID string) ([]byte, string, error) {
	if strings.TrimSpace(vozID) == "" {
		vozID = vozPadraoPTBR
	}
	corpo, _ := json.Marshal(map[string]any{
		"text":     texto,
		"model_id": modeloFlashV25,
	})
	endereco := c.baseURL + "/text-to-speech/" + url.PathEscape(vozID) + "?output_format=" + formatoOpus48k64
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endereco, bytes.NewReader(corpo))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("xi-api-key", c.chave)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", errors.New("não foi possível falar com a ElevenLabs")
	}
	defer func() { _ = resp.Body.Close() }()
	if err := erroDaResposta(resp); err != nil {
		return nil, "", err
	}

	audio, err := io.ReadAll(io.LimitReader(resp.Body, tetoDeAudioSintetizado))
	if err != nil {
		return nil, "", errors.New("a resposta da ElevenLabs veio cortada")
	}
	if len(audio) == 0 {
		return nil, "", errors.New("a ElevenLabs devolveu um áudio vazio")
	}
	return audio, "audio/ogg", nil
}

// Verificar valida a chave contando as vozes visíveis — a chamada mais barata
// que exige autenticação de verdade.
func (c *Cliente) Verificar(ctx context.Context) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/voices", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("xi-api-key", c.chave)

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, errors.New("não foi possível falar com a ElevenLabs")
	}
	defer func() { _ = resp.Body.Close() }()
	if err := erroDaResposta(resp); err != nil {
		return 0, err
	}

	var corpo struct {
		Voices []struct{} `json:"voices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&corpo); err != nil {
		return 0, errors.New("resposta da ElevenLabs em formato inesperado")
	}
	return len(corpo.Voices), nil
}

// erroDaResposta traduz o status para texto que um operador lê — diz o que
// fazer, não só o que falhou.
func erroDaResposta(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("a chave da ElevenLabs foi recusada — confira em Configurações")
	case http.StatusUnprocessableEntity:
		return errors.New("a ElevenLabs não reconheceu a voz configurada — confira o voice_id em Configurações")
	case http.StatusTooManyRequests:
		return errors.New("a cota da ElevenLabs esgotou — confira o plano da chave")
	default:
		return fmt.Errorf("a ElevenLabs respondeu HTTP %d", resp.StatusCode)
	}
}
