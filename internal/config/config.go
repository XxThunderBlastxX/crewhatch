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
	Secret      string   // encrypts the keys of connected tools
	LocalTools  []string // host:port of tool servers allowed inside the private network
	RunnerDir   string   // holds the runner programs people can download

	SMTPHost     string // host:port of the mail server, or empty when there is none
	SMTPUser     string
	SMTPPassword string
	MailFrom     string

	GoogleID     string // empty turns Google sign-in off
	GoogleSecret string
	GoogleIssuer string // only changed to test with a stand-in

	Provider      string // "anthropic", "openai" or "standin"
	Model         string
	AnthropicKey  string
	OpenAIKey     string
	OpenAIBaseURL string
}

func env(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func Load() (*Config, error) {
	// Docker Compose passes unset values as empty ones, and the providers' kits
	// would take an empty address as the address.
	for _, n := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "OPENAI_API_KEY", "OPENAI_BASE_URL"} {
		if strings.TrimSpace(os.Getenv(n)) == "" {
			os.Unsetenv(n)
		}
	}
	c := &Config{
		Addr:          env("CREWHATCH_ADDR", "127.0.0.1:8080"),
		DatabaseURL:   env("DATABASE_URL", ""),
		PublicURL:     strings.TrimRight(env("CREWHATCH_URL", "http://localhost:8080"), "/"),
		Signup:        env("CREWHATCH_SIGNUP", "open"),
		Proxies:       strings.Split(env("CREWHATCH_PROXIES", "127.0.0.1,::1"), ","),
		Secret:        env("CREWHATCH_SECRET", ""),
		LocalTools:    strings.Split(env("CREWHATCH_LOCAL_TOOLS", ""), ","),
		RunnerDir:     env("CREWHATCH_RUNNERS", "runners"),
		SMTPHost:      env("CREWHATCH_SMTP_HOST", ""),
		SMTPUser:      env("CREWHATCH_SMTP_USER", ""),
		SMTPPassword:  env("CREWHATCH_SMTP_PASSWORD", ""),
		MailFrom:      env("CREWHATCH_MAIL_FROM", ""),
		GoogleID:      env("CREWHATCH_GOOGLE_ID", ""),
		GoogleSecret:  env("CREWHATCH_GOOGLE_SECRET", ""),
		GoogleIssuer:  env("CREWHATCH_GOOGLE_ISSUER", "https://accounts.google.com"),
		Provider:      env("CREWHATCH_PROVIDER", ""),
		Model:         env("CREWHATCH_MODEL", ""),
		AnthropicKey:  env("ANTHROPIC_API_KEY", ""),
		OpenAIKey:     env("OPENAI_API_KEY", ""),
		OpenAIBaseURL: env("OPENAI_BASE_URL", ""),
	}
	if c.DatabaseURL == "" {
		return nil, errors.New("DATABASE_URL is not set")
	}
	if c.Signup != "open" && c.Signup != "invite" {
		return nil, fmt.Errorf("CREWHATCH_SIGNUP must be open or invite, not %q", c.Signup)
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
	if c.Provider == "" {
		switch {
		case c.AnthropicKey != "":
			c.Provider = "anthropic"
		case c.OpenAIKey != "" || c.OpenAIBaseURL != "":
			c.Provider = "openai"
		default:
			c.Provider = "standin"
		}
	}
	switch c.Provider {
	case "standin":
	case "anthropic", "openai":
		if c.Model == "" {
			return nil, fmt.Errorf("CREWHATCH_MODEL is not set. Name the %s model the bots should use", c.Provider)
		}
	default:
		return nil, fmt.Errorf("CREWHATCH_PROVIDER must be anthropic, openai or standin, not %q", c.Provider)
	}
	return c, nil
}

// Secure reports whether the app is served over HTTPS, so cookies can demand it.
func (c *Config) Secure() bool { return strings.HasPrefix(c.PublicURL, "https://") }
