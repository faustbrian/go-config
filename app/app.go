// Package app loads typed application configuration in one call. Load applies
// struct `default` tags, then an optional dotenv file, then the process
// environment, using the standard config precedence. Use the root config
// package and its source packages directly for files, overrides, validators,
// snapshots or provenance.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/faustbrian/go-config/v3"
	"github.com/faustbrian/go-config/v3/defaults"
	"github.com/faustbrian/go-config/v3/dotenv"
	"github.com/faustbrian/go-config/v3/environment"
)

// ErrInvalidOptions identifies invalid Load options.
var ErrInvalidOptions = errors.New("invalid config app options")

// Source names used by Load, as they appear in provenance and diagnostics.
const (
	DefaultsSource    = "defaults"
	DotenvSource      = "dotenv"
	EnvironmentSource = "environment"
)

// Options selects the dotenv file and the environment name prefix.
type Options struct {
	// DotenvPath names a dotenv file read before the process environment.
	// Empty skips dotenv; a missing file is skipped, other read failures are
	// returned. Relative paths resolve against the working directory.
	DotenvPath string
	// Prefix precedes generated names in both the dotenv file and the process
	// environment, such as "APP_". With an empty Prefix, `env` tags are used
	// unprefixed and fields without an `env` tag map to generated unprefixed
	// names too, so a field Path reads PATH. Set a prefix to keep unrelated
	// process variables out of the configuration.
	Prefix string
}

// Load decodes T from its `default` tags, the dotenv file and the process
// environment, later sources winning. Each call reads the file and the
// environment again. Decoding and source errors are returned unchanged.
func Load[T any](ctx context.Context, options Options) (T, error) {
	var zero T
	plan, err := plan[T](options)
	if err != nil {
		return zero, err
	}
	snapshot, err := config.Load[T](ctx, plan)
	if err != nil {
		return zero, err
	}
	return snapshot.Value(), nil
}

func plan[T any](options Options) (config.Plan, error) {
	defaultsSource, err := defaults.For[T](DefaultsSource)
	if err != nil {
		return config.Plan{}, err
	}
	sources := config.DefaultSources{Defaults: []config.Source{defaultsSource}}
	if options.DotenvPath != "" {
		if strings.TrimSpace(options.DotenvPath) == "" {
			return config.Plan{}, fmt.Errorf("%w: DotenvPath must not be blank", ErrInvalidOptions)
		}
		dir, name := filepath.Split(filepath.Clean(options.DotenvPath))
		if dir == "" {
			dir = "."
		}
		dotenvSource, err := dotenv.FromFSFor[T](os.DirFS(dir), name, dotenv.Options{
			Name: DotenvSource, Optional: true, Prefix: options.Prefix,
		})
		if err != nil {
			return config.Plan{}, err
		}
		sources.Dotenv = []config.Source{dotenvSource}
	}
	environmentSource, err := environment.ProcessFor[T](environment.Options{
		Name: EnvironmentSource, Prefix: options.Prefix,
	})
	if err != nil {
		return config.Plan{}, err
	}
	sources.Environment = []config.Source{environmentSource}
	return config.NewDefaultPlan(sources)
}
