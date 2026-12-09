// Command integracao-mercadolivre é o serviço da integração com o Mercado
// Livre: recebe as notificações da plataforma, guarda os tokens dos
// vendedores e conversa com o núcleo pelo protocolo assinado.
//
// Subcomandos:
//
//	servir  (padrão) aplica as migrations do schema dele e sobe as duas portas
//	saude   confere o próprio /healthz — o healthcheck de uma imagem sem shell
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/agenciabs7/kommohub/internal/adapter/postgres"
	"github.com/agenciabs7/kommohub/internal/integracao/mercadolivre"
	"github.com/agenciabs7/kommohub/internal/migrador"
	"github.com/agenciabs7/kommohub/internal/platform/telemetry"
)

func main() {
	comando := "servir"
	if len(os.Args) > 1 {
		comando = os.Args[1]
	}
	var err error
	switch comando {
	case "servir":
		err = servir()
	case "saude":
		err = saude()
	default:
		err = fmt.Errorf("comando desconhecido %q (use servir ou saude)", comando)
	}
	if err != nil {
		slog.Error("integracao-mercadolivre", slog.Any("err", err))
		os.Exit(1)
	}
}

func servir() error {
	cfg, err := mercadolivre.CarregarConfig()
	if err != nil {
		return err
	}
	log := telemetry.NewLogger(cfg.LogLevel, cfg.Env, "integracao-mercadolivre")
	ctx, parar := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer parar()

	// As migrations do schema do serviço rodam aqui, e não no migrador de
	// produção: o schema é deste serviço, e quem sobe a versão nova dele é
	// quem sabe o que ela precisa. Cadeado próprio — duas réplicas subindo
	// juntas não aplicam duas vezes.
	if err := migrar(ctx, cfg.DatabaseURL, log); err != nil {
		return err
	}

	pool, err := postgres.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	svc, err := mercadolivre.Novo(cfg, pool, log)
	if err != nil {
		return err
	}
	svc.Trabalhar(ctx)

	publico := &http.Server{Addr: cfg.HTTPAddr, Handler: svc.RotasPublicas(), ReadHeaderTimeout: 10 * time.Second}
	interno := &http.Server{Addr: cfg.HTTPInternoAddr, Handler: svc.RotasInternas(), ReadHeaderTimeout: 10 * time.Second}
	falhas := make(chan error, 2)
	for _, srv := range []*http.Server{publico, interno} {
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				falhas <- err
			}
		}()
	}
	log.Info("no ar", "publico", cfg.HTTPAddr, "interno", cfg.HTTPInternoAddr, "url_publica", cfg.URLPublica)

	select {
	case <-ctx.Done():
	case err := <-falhas:
		return err
	}
	desligar, cancelar := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelar()
	_ = publico.Shutdown(desligar)
	_ = interno.Shutdown(desligar)
	log.Info("desligado")
	return nil
}

func migrar(ctx context.Context, dsn string, log *slog.Logger) error {
	ms, err := mercadolivre.Migracoes()
	if err != nil {
		return err
	}
	b, err := migrador.AbrirPara(ctx, dsn, mercadolivre.Destino)
	if err != nil {
		return err
	}
	defer b.Close(context.WithoutCancel(ctx))
	var saida strings.Builder
	feitas, err := b.Aplicar(ctx, ms, migrador.Opcoes{Origem: "integracao-mercadolivre", Saida: &saida})
	if err != nil {
		return fmt.Errorf("migrando o schema %s: %w", mercadolivre.Destino.Schema, err)
	}
	if len(feitas) > 0 {
		log.Info("schema do serviço migrado", "schema", mercadolivre.Destino.Schema, "aplicadas", len(feitas), "saida", saida.String())
	}
	return nil
}

// saude confere o /healthz da porta pública. É o healthcheck do Compose: a
// imagem é distroless, sem curl nem wget.
func saude() error {
	porta := os.Getenv("HTTP_ADDR")
	if porta == "" {
		porta = ":8080"
	}
	ctx, cancelar := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelar()
	// Sempre 127.0.0.1: só a porta vem do ambiente, o do próprio contêiner.
	url := "http://127.0.0.1" + porta[strings.LastIndex(porta, ":"):] + "/healthz"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil) //nolint:gosec // ver acima
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // ver acima
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz respondeu %d", resp.StatusCode)
	}
	return nil
}
