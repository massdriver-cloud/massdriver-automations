package automation

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultConfigFile is where the runner reads its config when CONFIG_FILE is not set.
const DefaultConfigFile = "/etc/massdriver-automations/config.yaml"

// ConfigPath returns the path of the config file: CONFIG_FILE, or DefaultConfigFile.
func ConfigPath() string { return Env("CONFIG_FILE", DefaultConfigFile) }

// SigningSecretEnvKey is the key in an automation's section that names the environment variable holding its event
// destination's signing secret. The runner reads it; the automation's own config never sees it.
const SigningSecretEnvKey = "signing_secret_env"

// ConfigError is a config file that cannot be read, decoded, or validated. The runner logs it as one
// "invalid config" record and exits.
type ConfigError struct {
	Path string
	// Automation is the section that failed, or "" for the file as a whole.
	Automation string
	Err        error
}

func (e *ConfigError) Error() string {
	if e.Automation == "" {
		return e.Path + ": " + e.Err.Error()
	}
	return e.Path + ": " + e.Automation + ": " + e.Err.Error()
}
func (e *ConfigError) Unwrap() error { return e.Err }

// Validator is a config that checks itself, and fills its defaults, after Config.Decode decodes it.
type Validator interface {
	Validate() error
}

// ConfigFile is the runner's config file. Each top-level key is the name of an automation, and its value is that
// automation's config.
type ConfigFile struct {
	Path     string
	names    []string
	sections map[string]section
}

type section struct {
	key, value *yaml.Node
	// lines are the lines of the file that hold the value, with every other line blank, so the decoder reports the
	// line numbers of the file.
	lines []string
}

// ReadConfigFile reads the config file at path. A missing or empty file has no sections.
func ReadConfigFile(path string) (*ConfigFile, error) {
	f := &ConfigFile{Path: path, sections: map[string]section{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, &ConfigError{Path: path, Err: err}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, &ConfigError{Path: path, Err: cleanYAMLError(err)}
	}
	if len(doc.Content) == 0 {
		return f, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, &ConfigError{Path: path, Err: fmt.Errorf("line %d: want a map from automation name to its config", root.Line)}
	}
	lines := strings.Split(string(b), "\n")
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		if _, dup := f.sections[k.Value]; dup {
			return nil, &ConfigError{Path: path, Err: fmt.Errorf("line %d: %s appears twice", k.Line, k.Value)}
		}
		end := len(lines)
		if i+2 < len(root.Content) {
			end = root.Content[i+2].Line - 1
		}
		own := make([]string, len(lines))
		copy(own[k.Line:end], lines[k.Line:end])
		f.names = append(f.names, k.Value)
		f.sections[k.Value] = section{key: k, value: v, lines: own}
	}
	return f, nil
}

// Names returns the top-level keys of the file, in file order.
func (f *ConfigFile) Names() []string { return slices.Clone(f.names) }

// Config returns the section of the automation name. An automation with no section gets an empty config.
func (f *ConfigFile) Config(name string) (Config, error) {
	c := Config{Name: name, Path: f.Path}
	sec, ok := f.sections[name]
	if !ok || sec.value.Tag == "!!null" {
		return c, nil
	}
	n := sec.value
	fail := func(line int, format string, args ...any) (Config, error) {
		return c, &ConfigError{Path: f.Path, Automation: name, Err: fmt.Errorf("line %d: "+format, append([]any{line}, args...)...)}
	}
	if n.Kind != yaml.MappingNode {
		return fail(n.Line, "want a map")
	}
	if len(n.Content) == 0 {
		return c, nil
	}
	if n.Style&yaml.FlowStyle != 0 || n.Line == sec.key.Line {
		return fail(n.Line, "write the config of %s as a block, one key per line, under its name", name)
	}
	lines := slices.Clone(sec.lines)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Value != SigningSecretEnvKey {
			continue
		}
		if v.Kind != yaml.ScalarNode || v.Line != k.Line {
			return fail(k.Line, "%s: want the name of an environment variable on the same line", SigningSecretEnvKey)
		}
		c.SigningSecretEnv = v.Value
		lines[k.Line-1] = ""
	}
	c.yaml = []byte(strings.Join(lines, "\n"))
	return c, nil
}

// Config is one automation's section of the config file.
type Config struct {
	// Name is the automation.
	Name string
	// Path is the config file. A path in the config that is not absolute is relative to its directory.
	Path string
	// SigningSecretEnv is the section's signing_secret_env, or "".
	SigningSecretEnv string
	yaml             []byte
}

// SectionConfig returns the config of the automation name from YAML that holds only its section, such as a config
// kept apart from the file. path names where the YAML came from, for errors.
func SectionConfig(path, name string, section []byte) Config {
	return Config{Name: name, Path: path, yaml: section}
}

// LoadConfigFile decodes the section name of the config file at path into cfg, as Config.Decode does.
func LoadConfigFile(path, name string, cfg any) error {
	f, err := ReadConfigFile(path)
	if err != nil {
		return err
	}
	c, err := f.Config(name)
	if err != nil {
		return err
	}
	return c.Decode(cfg)
}

// Decode decodes the section into cfg, then calls cfg.Validate when cfg implements Validator.
//
// A key that cfg does not have is an error. A missing or empty section is not: cfg keeps the values it had, and
// Validate decides whether that is a valid config. Set defaults in cfg before the call.
func (c Config) Decode(cfg any) error {
	fail := func(err error) error { return &ConfigError{Path: c.Path, Automation: c.Name, Err: err} }
	if err := DecodeConfig(c.yaml, cfg); err != nil {
		return fail(err)
	}
	v, ok := cfg.(Validator)
	if !ok {
		return nil
	}
	if err := v.Validate(); err != nil {
		return fail(err)
	}
	return nil
}

// DecodeConfig decodes YAML into cfg and refuses unknown keys. It does not call Validate.
func DecodeConfig(b []byte, cfg any) error {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return cleanYAMLError(err)
	}
	return nil
}

var (
	goTypeName = regexp.MustCompile(` in type .*$`)
	// yaml.v3 quotes the value that does not fit, and a config value must never reach a log.
	wrongType = regexp.MustCompile("cannot unmarshal !!(\\w+)( `[^`]*`)? into .*$")
)

// yaml.v3 puts each field error on its own line, quotes values, and names Go types. One line with only line numbers
// and keys is safe to log and means something to the person who wrote the file.
func cleanYAMLError(err error) error {
	msg := strings.TrimPrefix(err.Error(), "yaml: unmarshal errors:\n")
	lines := strings.Split(msg, "\n")
	for i := range lines {
		l := goTypeName.ReplaceAllString(strings.TrimSpace(lines[i]), "")
		lines[i] = wrongType.ReplaceAllString(l, "a $1 value is the wrong type here")
	}
	return errors.New(strings.Join(lines, "; "))
}
