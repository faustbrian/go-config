// Command testing demonstrates deterministic environment fixture composition without
// mutating the process environment.
package main

import (
	"context"
	"fmt"

	config "github.com/faustbrian/go-config/v3"
	"github.com/faustbrian/go-config/v3/configtest"
	"github.com/faustbrian/go-config/v3/environment"
)

type settings struct {
	Port int `config:"port" env:"PORT"`
}

func main() {
	source, err := environment.EnvironFor[settings](
		configtest.Environment(map[string]string{"PORT": "8080"}),
		environment.Options{Name: "test-environment"},
	)
	if err != nil {
		panic(err) //glippy:ignore-line lifecycle/no-process-control -- example main: fails fast on setup errors as the process entrypoint
	}
	plan, err := config.NewPlan(source)
	if err != nil {
		panic(err) //glippy:ignore-line lifecycle/no-process-control -- example main: fails fast on setup errors as the process entrypoint
	}
	snapshot, err := config.Load[settings](context.Background(), plan) //glippy:ignore-line context/no-background -- example main: the process entrypoint owns the root context
	if err != nil {
		panic(err) //glippy:ignore-line lifecycle/no-process-control -- example main: fails fast on setup errors as the process entrypoint
	}
	fmt.Println(snapshot.Value().Port)
}
