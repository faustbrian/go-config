package app_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/faustbrian/go-config/v3"
	"github.com/faustbrian/go-config/v3/app"
)

func ExampleLoad() {
	type Settings struct {
		Host  string        `config:"host" env:"HOST" default:"127.0.0.1"`
		Port  int           `config:"port" env:"PORT" default:"8080"`
		Token config.Secret `config:"token,secret" env:"TOKEN"`
	}

	dir, _ := os.MkdirTemp("", "app-example")
	defer func() { _ = os.RemoveAll(dir) }()
	dotenvPath := filepath.Join(dir, ".env")
	_ = os.WriteFile(dotenvPath, []byte("EXAMPLE_APP_PORT=9443\nEXAMPLE_APP_TOKEN=not-printed\n"), 0o600)

	settings, err := app.Load[Settings](context.Background(), app.Options{
		DotenvPath: dotenvPath,
		Prefix:     "EXAMPLE_APP_",
	})
	if err != nil {
		fmt.Println("load failed:", err)
		return
	}
	fmt.Printf("%s:%d token=%s\n", settings.Host, settings.Port, settings.Token)
	// Output: 127.0.0.1:9443 token=[REDACTED]
}
