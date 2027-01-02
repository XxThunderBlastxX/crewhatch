// Package config reads the server's settings from the environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"os"
	"strings"
)

type Config struct {
	Addr        string
	DatabaseURL string
	PublicURL   string   // where people open the app, used in invite links and cookies
	Signup      string   // "open" or "invite"
	Proxies     []string // addresses whose word on who is asking is trusted
	Secret      string   // encrypts the keys of connected tools and AI providers
	LocalTools  []string // host:port of tool and model servers allowed inside the private network
	EmbedURL    string   // optional local Ollama server for semantic memory
	RunnerDir   string   // holds the runner programs people can download
	Source      string   // where people get the source code of what runs here, as the AGPL asks

	SMTPHost     string // host:port of the mail server, or empty when there is none
	SMTPUser     string
	SMTPPassword string
	MailFrom     string

	GoogleID     string // empty turns Google sign-in off
	GoogleSecret string
	GoogleIssuer string // only changed to test with a stand-in
}

func env(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func Load() (*Config, error) {
	c := &Config{
		Addr:         env("CREWHATCH_ADDR", "127.0.0.1:8080"),
		DatabaseURL:  env("DATABASE_URL", ""),
		PublicURL:    strings.TrimRight(env("CREWHATCH_URL", "http://localhost:8080"), "/"),
		Signup:       env("CREWHATCH_SIGNUP", "open"),
		Proxies:      strings.Split(env("CREWHATCH_PROXIES", "127.0.0.1,::1"), ","),
		Secret:       env("CREWHATCH_SECRET", ""),
		LocalTools:   strings.Split(env("CREWHATCH_LOCAL_TOOLS", ""), ","),
		EmbedURL:     strings.TrimRight(env("CREWHATCH_EMBED_URL", ""), "/"),
		RunnerDir:    env("CREWHATCH_RUNNERS", "runners"),
		Source:       env("CREWHATCH_SOURCE", "https://github.com/XxThunderBlastxX/crewhatch"),
		SMTPHost:     env("CREWHATCH_SMTP_HOST", ""),
		SMTPUser:     env("CREWHATCH_SMTP_USER", ""),
		SMTPPassword: env("CREWHATCH_SMTP_PASSWORD", ""),
		MailFrom:     env("CREWHATCH_MAIL_FROM", ""),
		GoogleID:     env("CREWHATCH_GOOGLE_ID", ""),
		GoogleSecret: env("CREWHATCH_GOOGLE_SECRET", ""),
		GoogleIssuer: env("CREWHATCH_GOOGLE_ISSUER", "https://accounts.google.com"),
	}
	// Embeddings can include private notes. Only the bundled service or a
	// loopback Ollama instance may receive them.
	switch c.EmbedURL {
	case "", "http://embeddings:11434", "http://localhost:11434", "http://127.0.0.1:11434", "http://[::1]:11434":
	default:
		return nil, errors.New("CREWHATCH_EMBED_URL must point to local Ollama on port 11434 or the Compose embeddings service")
	}
	if c.DatabaseURL == "" {
		return nil, errors.New("DATABASE_URL is not set")
	}
	if c.Signup != "open" && c.Signup != "invite" {
		return nil, fmt.Errorf("CREWHATCH_SIGNUP must be open or invite, not %q", c.Signup)
	}
	if !strings.HasPrefix(c.Source, "https://") && !strings.HasPrefix(c.Source, "http://") {
		return nil, errors.New("CREWHATCH_SOURCE must be the web address of the source code, such as https://github.com/you/crewhatch")
	}
	if c.SMTPHost != "" {
		if _, _, err := net.SplitHostPort(c.SMTPHost); err != nil {
			return nil, errors.New("CREWHATCH_SMTP_HOST must be a mail server and its port, such as smtp.example.com:587")
		}
		if _, err := mail.ParseAddress(c.MailFrom); err != nil {
			return nil, errors.New("CREWHATCH_MAIL_FROM must be the address that emails come from, such as crewhatch@example.com")
		}
		if (c.SMTPUser == "") != (c.SMTPPassword == "") {
			return nil, errors.New("set both CREWHATCH_SMTP_USER and CREWHATCH_SMTP_PASSWORD, or neither")
		}
	}
	if (c.GoogleID == "") != (c.GoogleSecret == "") {
		return nil, errors.New("set both CREWHATCH_GOOGLE_ID and CREWHATCH_GOOGLE_SECRET, or neither")
	}
	return c, nil
}

// Retired lists settings that are still there but no longer do anything.
func Retired() []string {
	var out []string
	for _, n := range []string{"CREWHATCH_PROVIDER", "CREWHATCH_MODEL", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "OPENAI_BASE_URL"} {
		if env(n, "") != "" {
			out = append(out, n)
		}
	}
	return out
}

// Secure reports whether the app is served over HTTPS, so cookies can demand it.
func (c *Config) Secure() bool { return strings.HasPrefix(c.PublicURL, "https://") }
