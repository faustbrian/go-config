// Package filesystem dispatches explicit files/readers to JSON, YAML and TOML
// sources and records trusted path provenance. FromFS borrows fs.FS; FromPath
// follows the caller-approved path on each load. FromDiscovered adds directory
// identity and confined-open checks but does not authenticate file contents or
// reapply every discovery permission policy. Reader borrows a factory and owns
// each returned reader's close. No watcher/retry/cache/goroutine is created;
// callbacks/ordinary filesystem calls must return and support concurrent reuse.
package filesystem

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	config "github.com/faustbrian/go-config/v3"
	"github.com/faustbrian/go-config/v3/discover"
	"github.com/faustbrian/go-config/v3/internal/sourceio"
	jsonsource "github.com/faustbrian/go-config/v3/json"
	tomlsource "github.com/faustbrian/go-config/v3/toml"
	yamlsource "github.com/faustbrian/go-config/v3/yaml"
)

const defaultMaxBytes int64 = 1 << 20

// Format identifies a structured configuration parser.
type Format uint8

const (
	// FormatAuto selects a parser by filename extension, not content sniffing.
	FormatAuto Format = iota
	// FormatJSON selects the JSON object source.
	FormatJSON
	// FormatYAML selects the single YAML mapping source.
	FormatYAML
	// FormatTOML selects the TOML table source.
	FormatTOML
)

// Limits are applied consistently to every structured format.
type Limits struct {
	// MaxBytes caps each input; zero selects 1 MiB.
	MaxBytes int64
	// MaxDepth caps normalized depth; zero selects 64.
	MaxDepth int
	// MaxKeys caps aggregate mapping keys per document; zero selects 100000.
	MaxKeys int
}

// Options configures source metadata, format selection, and parser bounds.
type Options struct {
	// Name is the required nonblank diagnostic source label.
	Name string
	// Priority is passed unchanged to the selected parser source.
	Priority int
	// Sensitive marks provenance without changing plaintext storage.
	Sensitive bool
	// Optional permits only ErrNotFound suppression by LoadTree.
	Optional bool
	// Format selects the parser; auto is filename-based and invalid for Reader.
	Format Format
	// Limits controls each parser's admitted bytes and normalized depth/key bounds.
	Limits Limits
}

// OpenFunc returns a new reader for each load. The reader receives the load
// context and must not be reused after Close. The factory must return promptly,
// not panic, and return nil rather than an owned reader on failure. Reader.Load
// calls ordinary Close directly, not ContextCloser; it must return and not panic.
type OpenFunc func(context.Context) (io.ReadCloser, error)

// Reader constructs a repeatable context-aware reader source. Format must be
// explicit because a reader has no filename extension.
func Reader(open OpenFunc, options Options) (config.Source, error) {
	if open == nil {
		return nil, errors.New("filesystem reader factory must not be nil")
	}
	if strings.TrimSpace(options.Name) == "" {
		return nil, errors.New("filesystem source name must not be empty")
	}
	if options.Format == FormatAuto || options.Format > FormatTOML {
		return nil, errors.New("filesystem reader requires an explicit format")
	}
	if options.Limits.MaxBytes < 0 || options.Limits.MaxDepth < 0 || options.Limits.MaxKeys < 0 {
		return nil, errors.New("filesystem source limits must not be negative")
	}
	return &readerSource{
		open: open,
		info: config.SourceInfo{
			Name: options.Name, Priority: options.Priority,
			Sensitive: options.Sensitive, Optional: options.Optional,
		},
		options: options,
	}, nil
}

// FromPath constructs a source that reopens path on every load.
func FromPath(path string, options Options) (config.Source, error) {
	return fromPath(path, options, filepath.Abs)
}

func fromPath(
	path string,
	options Options,
	absolutePath func(string) (string, error),
) (config.Source, error) {
	absolute, err := absolutePath(path)
	if err != nil {
		return nil, err
	}
	absolute = filepath.Clean(absolute)
	return fromFS(
		os.DirFS(filepath.Dir(absolute)),
		filepath.Base(absolute),
		absolute,
		options,
	)
}

// FromFS constructs a source for an fs.ValidPath name in a borrowed filesystem.
// It infers format by extension when auto. It does not sandbox the filesystem or
// impose discovery symlink/permission policy; metadata/generation are trusted.
func FromFS(filesystem fs.FS, path string, options Options) (config.Source, error) {
	return fromFS(filesystem, path, path, options)
}

// FromDiscovered opens the canonical discovered target and records the lexical
// discovered path in snapshot provenance. Result is trusted caller metadata;
// the parent directory identity is bound at construction, not discovery time.
// Each load rejects final links and compares pre/open/post identity under os.Root.
// Content authenticity and permission/owner revalidation are not provided.
func FromDiscovered(result discover.Result, options Options) (config.Source, error) {
	return fromDiscovered(result, options, filepath.Abs)
}

func fromDiscovered(
	result discover.Result,
	options Options,
	absolutePath func(string) (string, error),
) (config.Source, error) {
	openPath := result.ResolvedPath
	if openPath == "" {
		openPath = result.Path
	}
	if openPath == "" || result.Path == "" {
		return nil, errors.New("discovered source requires path and resolved path")
	}
	absolute, err := absolutePath(openPath)
	if err != nil {
		return nil, err
	}
	absolute = filepath.Clean(absolute)
	confined, err := newDiscoveredFS(filepath.Dir(absolute))
	if err != nil {
		return nil, err
	}
	return fromFS(
		confined,
		filepath.Base(absolute),
		result.Path,
		options,
	)
}

type discoveredFS struct {
	directory  string
	identity   fs.FileInfo
	operations discoveredFSOperations
}

func newDiscoveredFS(directory string) (discoveredFS, error) {
	return newDiscoveredFSWithOperations(directory, discoveredFSOperations{
		stat: os.Stat,
		openRoot: func(path string) (discoveredRoot, error) {
			root, err := os.OpenRoot(path)
			if err != nil {
				return nil, err
			}
			return osDiscoveredRoot{root: root}, nil
		},
		sameFile: os.SameFile,
	})
}

type discoveredRoot interface {
	Open(string) (fs.File, error)
	Stat(string) (fs.FileInfo, error)
	Lstat(string) (fs.FileInfo, error)
	Close() error
}

type osDiscoveredRoot struct{ root *os.Root }

func (root osDiscoveredRoot) Open(name string) (fs.File, error) { return root.root.Open(name) }
func (root osDiscoveredRoot) Stat(name string) (fs.FileInfo, error) {
	return root.root.Stat(name)
}
func (root osDiscoveredRoot) Lstat(name string) (fs.FileInfo, error) {
	return root.root.Lstat(name)
}
func (root osDiscoveredRoot) Close() error { return root.root.Close() }

type discoveredFSOperations struct {
	stat     func(string) (fs.FileInfo, error)
	openRoot func(string) (discoveredRoot, error)
	sameFile func(fs.FileInfo, fs.FileInfo) bool
}

func newDiscoveredFSWithOperations(
	directory string,
	operations discoveredFSOperations,
) (discoveredFS, error) {
	identity, err := operations.stat(directory)
	if err != nil {
		return discoveredFS{}, err
	}
	if !identity.IsDir() {
		return discoveredFS{}, config.ErrSourceChanged
	}
	return discoveredFS{
		directory: directory, identity: identity, operations: operations,
	}, nil
}

// Hold confinement while checking directory and final file identity. Regular
// file replacements intentionally remain reloadable; replacing the bound parent
// directory or inserting a final link is rejected.
func (filesystem discoveredFS) Open(name string) (fs.File, error) {
	root, err := filesystem.operations.openRoot(filesystem.directory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	currentDirectory, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	if !filesystem.operations.sameFile(filesystem.identity, currentDirectory) {
		return nil, config.ErrSourceChanged
	}

	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if before.Mode()&fs.ModeSymlink != 0 {
		return nil, discover.ErrSymlink
	}
	if !before.Mode().IsRegular() {
		return nil, config.ErrSourceChanged
	}

	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	after, err := root.Lstat(name)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if after.Mode()&fs.ModeSymlink != 0 ||
		!filesystem.operations.sameFile(before, opened) ||
		!filesystem.operations.sameFile(opened, after) {
		_ = file.Close()
		return nil, config.ErrSourceChanged
	}
	return file, nil
}

func fromFS(filesystem fs.FS, path, location string, options Options) (config.Source, error) {
	if strings.TrimSpace(options.Name) == "" {
		return nil, errors.New("filesystem source name must not be empty")
	}
	if filesystem == nil {
		return nil, errors.New("filesystem source filesystem must not be nil")
	}
	format, err := resolveFormat(path, options.Format)
	if err != nil {
		return nil, err
	}

	var source config.Source
	switch format {
	case FormatJSON:
		source, err = jsonsource.FromFS(filesystem, path, jsonsource.Options{
			Name: options.Name, Priority: options.Priority,
			Sensitive: options.Sensitive, Optional: options.Optional,
			Limits: jsonsource.Limits{
				MaxBytes: options.Limits.MaxBytes,
				MaxDepth: options.Limits.MaxDepth,
				MaxKeys:  options.Limits.MaxKeys,
			},
		})
	case FormatYAML:
		source, err = yamlsource.FromFS(filesystem, path, yamlsource.Options{
			Name: options.Name, Priority: options.Priority,
			Sensitive: options.Sensitive, Optional: options.Optional,
			Limits: yamlsource.Limits{
				MaxBytes: options.Limits.MaxBytes,
				MaxDepth: options.Limits.MaxDepth,
				MaxKeys:  options.Limits.MaxKeys,
			},
		})
	case FormatTOML:
		source, err = tomlsource.FromFS(filesystem, path, tomlsource.Options{
			Name: options.Name, Priority: options.Priority,
			Sensitive: options.Sensitive, Optional: options.Optional,
			Limits: tomlsource.Limits{
				MaxBytes: options.Limits.MaxBytes,
				MaxDepth: options.Limits.MaxDepth,
				MaxKeys:  options.Limits.MaxKeys,
			},
		})
	case FormatAuto:
		// Other values need no handling here.
	}
	if err != nil {
		return nil, err
	}
	return locationSource{source: source, location: location}, nil
}

func resolveFormat(path string, configured Format) (Format, error) {
	if configured > FormatTOML {
		return FormatAuto, errors.New("filesystem source format is invalid")
	}
	if configured != FormatAuto {
		return configured, nil
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return FormatJSON, nil
	case ".yaml", ".yml":
		return FormatYAML, nil
	case ".toml":
		return FormatTOML, nil
	default:
		return FormatAuto, fmt.Errorf("filesystem source path %q has unsupported extension", path)
	}
}

type locationSource struct {
	source   config.Source
	location string
}

func (s locationSource) Info() config.SourceInfo { return s.source.Info() }

func (s locationSource) Load(ctx context.Context) (config.Document, error) {
	document, err := s.source.Load(ctx)
	if err != nil {
		return config.Document{}, err
	}
	if document.Origins == nil {
		document.Origins = make(map[string]config.Origin)
	}
	markLocation(document.Origins, document.Tree, "", s.location)
	return document, nil
}

func markLocation(origins map[string]config.Origin, tree map[string]any, parent, location string) {
	for key, value := range tree {
		path := key
		if parent != "" {
			path = parent + "." + key
		}
		origin, exists := origins[path]
		if !exists {
			origin = config.Origin{Present: true, State: config.Present}
			if value == nil {
				origin.State = config.Null
			}
		}
		origin.Location = location
		origins[path] = origin
		if object, ok := value.(map[string]any); ok {
			markLocation(origins, object, path, location)
		}
	}
}

type readerSource struct {
	open    OpenFunc
	info    config.SourceInfo
	options Options
}

func (s *readerSource) Info() config.SourceInfo { return s.info }

func (s *readerSource) Load(ctx context.Context) (config.Document, error) {
	if err := ctx.Err(); err != nil {
		return config.Document{}, err
	}
	reader, err := s.open(ctx)
	if err != nil {
		return config.Document{}, err
	}
	if reader == nil {
		return config.Document{}, errors.New("filesystem reader factory returned nil")
	}
	maxBytes := s.options.Limits.MaxBytes
	if maxBytes == 0 {
		maxBytes = defaultMaxBytes
	}
	data, readErr := sourceio.Read(ctx, reader, maxBytes)
	closeErr := reader.Close()
	if readErr != nil {
		return config.Document{}, readErr
	}
	if closeErr != nil {
		return config.Document{}, closeErr
	}

	var parser config.Source
	switch s.options.Format {
	case FormatJSON:
		parser, _ = jsonsource.Bytes(data, jsonsource.Options{
			Name: s.info.Name, Priority: s.info.Priority,
			Sensitive: s.info.Sensitive, Optional: s.info.Optional,
			Limits: jsonsource.Limits{
				MaxBytes: maxBytes, MaxDepth: s.options.Limits.MaxDepth,
				MaxKeys: s.options.Limits.MaxKeys,
			},
		})
	case FormatYAML:
		parser, _ = yamlsource.Bytes(data, yamlsource.Options{
			Name: s.info.Name, Priority: s.info.Priority,
			Sensitive: s.info.Sensitive, Optional: s.info.Optional,
			Limits: yamlsource.Limits{
				MaxBytes: maxBytes, MaxDepth: s.options.Limits.MaxDepth,
				MaxKeys: s.options.Limits.MaxKeys,
			},
		})
	case FormatTOML:
		parser, _ = tomlsource.Bytes(data, tomlsource.Options{
			Name: s.info.Name, Priority: s.info.Priority,
			Sensitive: s.info.Sensitive, Optional: s.info.Optional,
			Limits: tomlsource.Limits{
				MaxBytes: maxBytes, MaxDepth: s.options.Limits.MaxDepth,
				MaxKeys: s.options.Limits.MaxKeys,
			},
		})
	case FormatAuto:
		fallthrough
	default:
		return config.Document{}, errors.New("filesystem reader format is invalid")
	}
	// Reader validates the format and limits before constructing this source,
	// so the corresponding in-memory parser cannot reject its options.
	return parser.Load(ctx) //nolint:nilaway // Reader checked the name, format and limits that the format constructors validate, so the constructor above cannot fail.
}
