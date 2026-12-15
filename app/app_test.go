package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/faustbrian/go-config/v3"
	"github.com/faustbrian/go-config/v3/app"
)

type settings struct {
	Host    string        `config:"host" env:"HOST" default:"127.0.0.1"`
	Port    int           `config:"port" env:"PORT" default:"8080"`
	Timeout time.Duration `config:"timeout" env:"TIMEOUT" default:"5s"`
	Token   config.Secret `config:"token,secret" env:"TOKEN"`
}

const prefix = "GOCONFIG_APP_TEST_"

func writeDotenv(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadAppliesDefaultsWithoutOtherSources(t *testing.T) {
	got, err := app.Load[settings](context.Background(), app.Options{Prefix: prefix})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Host != "127.0.0.1" || got.Port != 8080 || got.Timeout != 5*time.Second {
		t.Fatalf("Load() = %+v, want tag defaults", got)
	}
}

func TestLoadAppliesDotenvThenProcessEnvironment(t *testing.T) {
	path := writeDotenv(t, prefix+"HOST=dotenv.internal\n"+prefix+"PORT=9000\n"+prefix+"TOKEN=from-dotenv\n")
	t.Setenv(prefix+"PORT", "9443")

	got, err := app.Load[settings](context.Background(), app.Options{DotenvPath: path, Prefix: prefix})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Host != "dotenv.internal" {
		t.Fatalf("Host = %q, want dotenv to override the default", got.Host)
	}
	if got.Port != 9443 {
		t.Fatalf("Port = %d, want the process environment to override dotenv", got.Port)
	}
	if got.Timeout != 5*time.Second {
		t.Fatalf("Timeout = %v, want the default kept", got.Timeout)
	}
	if got.Token.Reveal() != "from-dotenv" || got.Token.String() == "from-dotenv" {
		t.Fatalf("Token = %q revealed %q, want a redacted dotenv secret", got.Token.String(), got.Token.Reveal())
	}
}

func TestLoadSkipsMissingDotenv(t *testing.T) {
	t.Setenv(prefix+"HOST", "env.internal")

	got, err := app.Load[settings](context.Background(), app.Options{
		DotenvPath: filepath.Join(t.TempDir(), "missing.env"), Prefix: prefix,
	})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Host != "env.internal" || got.Port != 8080 {
		t.Fatalf("Load() = %+v", got)
	}
}

func TestLoadReturnsDotenvAndDecodeErrors(t *testing.T) {
	malformed := writeDotenv(t, prefix+"TOKEN supersecret\n")
	_, err := app.Load[settings](context.Background(), app.Options{DotenvPath: malformed, Prefix: prefix})
	if err == nil {
		t.Fatal("Load(malformed dotenv) error = nil")
	}
	if strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("Load(malformed dotenv) error leaks the line: %q", err)
	}

	t.Setenv(prefix+"PORT", "not-a-port")
	if _, err := app.Load[settings](context.Background(), app.Options{Prefix: prefix}); err == nil {
		t.Fatal("Load(invalid PORT) error = nil")
	}
}

func TestLoadRejectsBlankDotenvPath(t *testing.T) {
	_, err := app.Load[settings](context.Background(), app.Options{DotenvPath: "   ", Prefix: prefix})
	if !errors.Is(err, app.ErrInvalidOptions) {
		t.Fatalf("Load(blank path) error = %v, want ErrInvalidOptions", err)
	}
}

func TestLoadResolvesRelativeDotenvPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "local.env"), []byte(prefix+"HOST=relative\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	got, err := app.Load[settings](context.Background(), app.Options{DotenvPath: "local.env", Prefix: prefix})
	if err != nil || got.Host != "relative" {
		t.Fatalf("Load() = %+v, %v", got, err)
	}
}

func TestLoadRejectsInvalidSchemasAndPrefixes(t *testing.T) {
	if _, err := app.Load[int](context.Background(), app.Options{}); err == nil {
		t.Fatal("Load[int]() error = nil, want a non-struct schema error")
	}
	path := writeDotenv(t, "")
	for name, options := range map[string]app.Options{
		"environment": {Prefix: "bad-prefix"},
		"dotenv":      {Prefix: "bad-prefix", DotenvPath: path},
	} {
		if _, err := app.Load[settings](context.Background(), options); err == nil {
			t.Fatalf("Load(%s invalid prefix) error = nil", name)
		}
	}
}

func TestLoadHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := app.Load[settings](ctx, app.Options{Prefix: prefix}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Load(canceled) error = %v, want context.Canceled", err)
	}
}
