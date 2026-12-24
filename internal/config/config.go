package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/BurntSushi/toml"
	cliconfig "github.com/nicolasacchi/clicore/config"
)

// Project holds credentials for a single Jira instance.
type Project struct {
	Email  string `toml:"email"`
	Token  string `toml:"token"`
	Server string `toml:"server"`
}

// Config holds multi-project configuration.
type Config struct {
	DefaultProject string              `toml:"default_project,omitempty"`
	Projects       map[string]*Project `toml:"projects,omitempty"`
}

// Credentials holds resolved auth credentials.
type Credentials struct {
	Email  string
	Token  string
	Server string
}

func configFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "jx", "config.toml"), nil
}

func loadConfigFile() (*Config, error) {
	path, err := configFilePath()
	if err != nil {
		return nil, err
	}
	var cfg Config
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return nil, fmt.Errorf("config file %s: %w", path, cliconfig.SafeParseError(err))
	}
	return &cfg, nil
}

func saveConfigFile(cfg *Config) error {
	path, err := configFilePath()
	if err != nil {
		return err
	}
	// Temporary file and rename, mode 0600: an interrupted write leaves the old
	// file, with its credentials, as it was.
	return cliconfig.SaveTOML(path, cfg)
}

// loadOrEmpty loads the config file, or starts an empty config when there is no
// file yet. Any other error is returned: saving over a file that cannot be read
// would erase the credentials in it.
func loadOrEmpty() (*Config, error) {
	cfg, err := loadConfigFile()
	if errors.Is(err, os.ErrNotExist) {
		return &Config{}, nil
	}
	return cfg, err
}

// loadExisting loads the config file for the commands that need one.
func loadExisting() (*Config, error) {
	cfg, err := loadConfigFile()
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no config file found; run 'jx config add' first")
	}
	return cfg, err
}

func resolveProject(cfg *Config, projectFlag string) *Project {
	if cfg == nil {
		return nil
	}
	if projectFlag != "" && cfg.Projects != nil {
		if p, ok := cfg.Projects[projectFlag]; ok {
			return p
		}
		return nil
	}
	if cfg.DefaultProject != "" && cfg.Projects != nil {
		if p, ok := cfg.Projects[cfg.DefaultProject]; ok {
			return p
		}
	}
	return nil
}

// projectFor returns the project to read credentials from, nil when there is
// none. A file that is there but cannot be read is an error, and so is a
// --project that is not in it: falling back to the environment would use the
// credentials of another account without a word.
func projectFor(projectFlag string) (*Project, error) {
	cfg, err := loadConfigFile()
	if err != nil {
		_, pathErr := configFilePath()
		if pathErr == nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return nil, err
		}
		if projectFlag != "" {
			return nil, fmt.Errorf("project %q not found: there is no config file", projectFlag)
		}
		return nil, nil
	}
	p := resolveProject(cfg, projectFlag)
	if p == nil && projectFlag != "" {
		return nil, fmt.Errorf("project %q not found in the config file ('jx config list' shows the names)", projectFlag)
	}
	return p, nil
}

// LoadCredentials resolves credentials from flag > env > config file.
func LoadCredentials(emailFlag, tokenFlag, serverFlag, projectFlag string) (*Credentials, error) {
	creds := &Credentials{}

	// Try config file first for defaults
	p, err := projectFor(projectFlag)
	if err != nil {
		return nil, err
	}
	if p != nil {
		creds.Email = p.Email
		creds.Token = p.Token
		creds.Server = p.Server
	}

	// Env vars override config
	if v := os.Getenv("JIRA_EMAIL"); v != "" {
		creds.Email = v
	}
	if v := os.Getenv("JIRA_API_TOKEN"); v != "" {
		creds.Token = v
	}
	if v := os.Getenv("JIRA_SERVER"); v != "" {
		creds.Server = v
	}

	// Flags override everything
	if emailFlag != "" {
		creds.Email = emailFlag
	}
	if tokenFlag != "" {
		creds.Token = tokenFlag
	}
	if serverFlag != "" {
		creds.Server = serverFlag
	}

	if creds.Email == "" {
		return nil, fmt.Errorf("email required: use --email flag, JIRA_EMAIL env var, or run 'jx config add'")
	}
	if creds.Token == "" {
		return nil, fmt.Errorf("API token required: use --token flag, JIRA_API_TOKEN env var, or run 'jx config add'")
	}
	if creds.Server == "" {
		return nil, fmt.Errorf("server URL required: use --server flag, JIRA_SERVER env var, or run 'jx config add'")
	}

	return creds, nil
}

// AddProject saves a named project to the config file.
func AddProject(name, email, token, server string) error {
	cfg, err := loadOrEmpty()
	if err != nil {
		return err
	}
	if cfg.Projects == nil {
		cfg.Projects = make(map[string]*Project)
	}
	cfg.Projects[name] = &Project{
		Email:  email,
		Token:  token,
		Server: server,
	}
	if cfg.DefaultProject == "" {
		cfg.DefaultProject = name
	}
	return saveConfigFile(cfg)
}

// RemoveProject deletes a named project from the config file.
func RemoveProject(name string) error {
	cfg, err := loadExisting()
	if err != nil {
		return err
	}
	if cfg.Projects == nil {
		return fmt.Errorf("project %q not found", name)
	}
	if _, ok := cfg.Projects[name]; !ok {
		return fmt.Errorf("project %q not found", name)
	}
	delete(cfg.Projects, name)
	if cfg.DefaultProject == name {
		cfg.DefaultProject = ""
		for k := range cfg.Projects {
			cfg.DefaultProject = k
			break
		}
	}
	if len(cfg.Projects) == 0 {
		cfg.Projects = nil
	}
	return saveConfigFile(cfg)
}

// SetDefaultProject sets the default project.
func SetDefaultProject(name string) error {
	cfg, err := loadExisting()
	if err != nil {
		return err
	}
	if cfg.Projects == nil {
		return fmt.Errorf("project %q not found", name)
	}
	if _, ok := cfg.Projects[name]; !ok {
		return fmt.Errorf("project %q not found", name)
	}
	cfg.DefaultProject = name
	return saveConfigFile(cfg)
}

// ListProjects returns the loaded config.
func ListProjects() (*Config, error) {
	return loadExisting()
}

// MaskKey masks sensitive tokens for display.
func MaskKey(key string) string {
	if len(key) <= 10 {
		return "***"
	}
	return key[:8] + "***" + key[len(key)-4:]
}
