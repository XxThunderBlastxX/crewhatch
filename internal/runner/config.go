// Package runner runs coding agents on the computer it is installed on.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/zalando/go-keyring"
)

type Repo struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Allow lists extra commands Claude Code and OpenCode may run here, in
	// Claude Code's format, such as "Bash(npm test:*)".
	Allow []string `json:"allow,omitempty"`
}

type Config struct {
	Server    string `json:"server"`
	RunnerID  string `json:"runner_id"`
	Name      string `json:"name"`
	Workspace string `json:"workspace"`
	Repos     []Repo `json:"repos"`

	dir string
}

const secretFile = "token"

// Open reads the runner's settings, or starts empty ones.
func Open() (*Config, error) {
	dir := os.Getenv("CREWHATCH_RUNNER_HOME")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(base, "crewhatch")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c := &Config{dir: dir}
	data, err := os.ReadFile(filepath.Join(dir, "runner.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("%s can't be read: %w", filepath.Join(dir, "runner.json"), err)
	}
	return c, nil
}

func (c *Config) Dir() string { return c.dir }

// Agents finds the coding agents on this computer. They are asked from an empty
// folder, so that no project's settings change the answer.
func (c *Config) Agents(ctx context.Context) []Installed {
	dir := filepath.Join(c.dir, "empty")
	os.MkdirAll(dir, 0o700)
	return Find(ctx, dir)
}

func (c *Config) Save() error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(filepath.Join(c.dir, "runner.json"), data)
}

func writePrivate(path string, data []byte) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SaveToken keeps the runner's secret in the computer's own secure storage. On
// a server without one, it goes in a file only this user can read.
func (c *Config) SaveToken(token string) (inFile bool, err error) {
	file := filepath.Join(c.dir, secretFile)
	if os.Getenv("CREWHATCH_TOKEN_FILE") == "" {
		if keyring.Set("crewhatch-runner", c.RunnerID, token) == nil {
			os.Remove(file)
			return false, nil
		}
	}
	return true, writePrivate(file, []byte(token))
}

func (c *Config) Token() (string, error) {
	if data, err := os.ReadFile(filepath.Join(c.dir, secretFile)); err == nil {
		return string(data), nil
	}
	return keyring.Get("crewhatch-runner", c.RunnerID)
}

func (c *Config) Forget() error {
	keyring.Delete("crewhatch-runner", c.RunnerID)
	os.Remove(filepath.Join(c.dir, secretFile))
	c.Server, c.RunnerID, c.Name, c.Workspace = "", "", "", ""
	return c.Save()
}

func (c *Config) Repo(name string) *Repo {
	for i := range c.Repos {
		if c.Repos[i].Name == name {
			return &c.Repos[i]
		}
	}
	return nil
}
