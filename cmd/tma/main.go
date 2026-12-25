package main

import (
	"os"

	"github.com/chr0nzz/traefik-manager/internal/agentrole"
)

func main() { os.Exit(agentrole.Main(os.Environ(), os.Stderr)) }
