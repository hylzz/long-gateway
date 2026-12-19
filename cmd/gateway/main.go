package main

import (
	"fmt"
	"net/http"
	"os"

	"go.uber.org/fx"

	"github.com/hylzz/long-gateway/internal/app"
)

func main() {
	a := fx.New(
		app.Modules,
		fx.Invoke(func(*http.Server) {}),
	)
	if err := a.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start: %v\n", err)
		os.Exit(1)
	}
	a.Run()
}
