package agentrole

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/logtext"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

const (
	headerTime = 30 * time.Second
	idleTime   = 120 * time.Second
	stopTime   = 8 * time.Second
)

func Main(environ []string, out io.Writer) int {
	logger := log.New(logtext.Writer{Out: out}, "", log.LstdFlags)
	cfg, err := Load(environ)
	if err != nil {
		logger.Printf("%v", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	context.AfterFunc(ctx, stop)
	return New(cfg, logger).Run(ctx)
}

func (a *App) server() *http.Server {
	return &http.Server{Handler: a, ReadHeaderTimeout: headerTime, ReadTimeout: 2 * headerTime, IdleTimeout: idleTime, ErrorLog: a.log}
}

func (a *App) Run(ctx context.Context) int {
	defer a.cancel()
	a.checkStorage()
	a.restart.started()
	ln, err := net.Listen("tcp", ":"+a.cfg.Port)
	if err != nil {
		a.log.Printf("%v", err)
		return 1
	}
	a.log.Printf("TMA v%s listening on :%s (traefik=%s, insecure-tls=%v, traefik-auth=%v, debug=%v)", version.App, a.cfg.Port,
		pyurl.ForLog(a.cfg.TraefikAPIURL), a.cfg.TraefikInsecureSkipVerify, a.cfg.TraefikAPIUser != "", a.cfg.Debug)
	if a.shortKey() {
		a.log.Printf("TMA_API_KEY is short and could be guessed. Use a longer key, for example one made by Traefik Manager under Settings - Agents")
	}
	srv := a.server()
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		a.log.Printf("%v", err)
		return 1
	case <-ctx.Done():
	}
	a.log.Printf("Stopping")
	a.stop(srv, stopTime)
	return 0
}

func (a *App) stop(srv *http.Server, limit time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if srv.Shutdown(ctx) != nil {
		a.log.Printf("Stopping while a request is still running")
		srv.Close()
	}
	if !a.tasks.wait(ctx) {
		a.log.Printf("Stopping while a background task is still running")
	}
}
