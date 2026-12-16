// Command quickstart composes copied defaults, JSON, explicit environment and
// overrides, then validates and prints only redacted sensitive text.
package main

import (
	"context"
	"errors"
	"fmt"

	config "github.com/faustbrian/go-config/v3"
	"github.com/faustbrian/go-config/v3/defaults"
	"github.com/faustbrian/go-config/v3/environment"
	jsonsource "github.com/faustbrian/go-config/v3/json"
	"github.com/faustbrian/go-config/v3/programmatic"
	"github.com/faustbrian/go-config/v3/validation"
)

type settings struct {
	Host  string        `config:"host" env:"HOST" default:"127.0.0.1"`
	Port  int           `config:"port" env:"PORT" default:"8080"`
	Token config.Secret `config:"token,secret" env:"TOKEN"`
}

func main() {
	base := must(defaults.For[settings]("defaults"))
	file := must(jsonsource.Bytes(
		[]byte(`{"host":"service.internal","port":9000}`),
		jsonsource.Options{Name: "config.json"},
	))
	env := must(environment.EnvironFor[settings](
		[]string{"PORT=9443", "TOKEN=not-printed"},
		environment.Options{Name: "environment"},
	))
	override := must(programmatic.Overrides(
		"command-line", map[string]any{"host": "localhost"},
	))
	plan := must(config.NewDefaultPlan(config.DefaultSources{
		Defaults:       []config.Source{base},
		DiscoveredBase: []config.Source{file},
		Environment:    []config.Source{env},
		Overrides:      []config.Source{override},
	}))

	snapshot, err := config.LoadWithValidators(
		context.Background(), //glippy:ignore-line context/no-background -- example main: the process entrypoint owns the root context
		plan,
		func(_ context.Context, value settings) error {
			if value.Port < 1 || value.Port > 65535 {
				return validation.At("port", errors.New("port outside range"))
			}
			return nil
		},
	)
	if err != nil {
		panic(err) //glippy:ignore-line lifecycle/no-process-control -- example main: fails fast on setup errors as the process entrypoint
	}
	value := snapshot.Value()
	origin, _ := snapshot.Origin("port")
	fmt.Printf("%s:%d token=%s port-source=%s\n", value.Host, value.Port, value.Token, origin.Source)
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err) //glippy:ignore-line lifecycle/no-process-control -- example main: fails fast on setup errors as the process entrypoint
	}
	return value
}
