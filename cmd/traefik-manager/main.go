package main

import (
	"os"

	"github.com/chr0nzz/traefik-manager/internal/command"
	"github.com/chr0nzz/traefik-manager/internal/launcher"
)

func serve(files launcher.TLSFiles) int {
	logger := launcher.NewLevelLogger(os.Stderr, os.Getenv("LOG_LEVEL"))
	cfg, err := launcher.Load(os.Getenv)
	if err != nil {
		launcher.ErrorLogger(logger).Printf("%v", err)
		return 2
	}
	cfg.TLS = files
	return launcher.Run(cfg, logger)
}

func main() { os.Exit(command.FromOS(serve).Run()) }
