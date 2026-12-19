package main

import (
	"flag"
	"fmt"
	"os"

	"go.uber.org/fx"

	"github.com/hylzz/long-gateway/internal/app"
)

func main() {
	configPath := flag.String("c", "", "configuration file path")
	flag.Parse()
	a := fx.New(
		app.Modules,
		fx.Supply(*configPath),
	)
	if err := a.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start: %v\n", err)
		os.Exit(1)
	}
	a.Run()
}
