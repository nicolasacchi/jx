package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// With usable credentials in the environment, a settings file that cannot be
// read and an unknown --project must still stop the command: going on would use
// the credentials of another account.
func TestLoadCredentialsReportsConfigProblems(t *testing.T) {
	tests := []struct {
		name, file, project, want string
	}{
		{name: "no file", want: ""},
		{name: "no file, project asked", project: "other", want: "no config file"},
		{name: "broken file", file: "[projects.main]\nkey = FAKEKEYabc\n", want: "TOML error on line 2"},
		{name: "broken file, project asked", file: "key = FAKEKEYabc\n", project: "other", want: "TOML error on line 1"},
		{name: "unknown project", file: "[projects.main]\n", project: "other", want: "\"other\" not found"},
		{name: "known project", file: "[projects.main]\n", project: "main", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("JIRA_API_TOKEN", "from-env")
			t.Setenv("JIRA_EMAIL", "a@example.com")
			t.Setenv("JIRA_SERVER", "https://example.atlassian.net")
			if tt.file != "" {
				dir := filepath.Join(home, ".config", "jx")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(tt.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := LoadCredentials("", "", "", tt.project)
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			case err != nil && strings.Contains(err.Error(), "FAKEKEY"):
				t.Fatalf("the error quotes the file: %v", err)
			}
		})
	}
}

// A home directory that cannot hold files (HOME=/dev/null in some containers)
// has no settings file: the environment is enough.
func TestLoadCredentialsWithoutAUsableHome(t *testing.T) {
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", notADir)
	t.Setenv("USERPROFILE", notADir)
	t.Setenv("XDG_CONFIG_HOME", notADir)
	t.Setenv("JIRA_API_TOKEN", "from-env")
	t.Setenv("JIRA_EMAIL", "a@example.com")
	t.Setenv("JIRA_SERVER", "https://example.atlassian.net")
	if _, err := LoadCredentials("", "", "", ""); err != nil {
		t.Fatal(err)
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "jx", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// The file holds the only copy of the credentials: a command that cannot read it
// must not write it.
func TestWritesLeaveABrokenFileAlone(t *testing.T) {
	const broken = "[projects.a]\ntoken = \"FAKEKEYa\"\n[projects.b\ntoken = \"FAKEKEYb\"\n"
	for name, write := range map[string]func() error{
		"add":    func() error { return AddProject("c", "a@example.com", "t", "https://example.atlassian.net") },
		"remove": func() error { return RemoveProject("a") },
		"use":    func() error { return SetDefaultProject("a") },
	} {
		t.Run(name, func(t *testing.T) {
			path := writeConfig(t, broken)
			err := write()
			if err == nil || !strings.Contains(err.Error(), "TOML error on line") {
				t.Errorf("error = %v, want the parse error", err)
			}
			if got, _ := os.ReadFile(path); string(got) != broken {
				t.Errorf("the file was changed to %q", got)
			}
		})
	}
}

func TestAddProjectKeepsTheOthers(t *testing.T) {
	path := writeConfig(t, "default_project = \"a\"\n[projects.a]\ntoken = \"FAKEKEYa\"\n")
	if err := AddProject("b", "b@example.com", "FAKEKEYb", "https://b.example.com"); err != nil {
		t.Fatal(err)
	}
	cfg, err := ListProjects()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultProject != "a" || cfg.Projects["a"].Token != "FAKEKEYa" || cfg.Projects["b"].Token != "FAKEKEYb" {
		t.Errorf("config = %+v", cfg)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func TestAddProjectWithoutAFile(t *testing.T) {
	writeConfig(t, "")
	if err := AddProject("a", "a@example.com", "FAKEKEYa", "https://example.atlassian.net"); err != nil {
		t.Fatal(err)
	}
	if cfg, err := ListProjects(); err != nil || cfg.DefaultProject != "a" {
		t.Errorf("config = %+v, %v", cfg, err)
	}
}
