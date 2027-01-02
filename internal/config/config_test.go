package config

import "testing"

func TestSource(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/x")
	for given, want := range map[string]string{
		"":                            "https://github.com/XxThunderBlastxX/crewhatch",
		"https://git.example.com/our": "https://git.example.com/our",
		"javascript:alert(1)":         "", // people click on it
	} {
		t.Setenv("CREWHATCH_SOURCE", given)
		c, err := Load()
		if (err != nil) != (want == "") || err == nil && c.Source != want {
			t.Errorf("%q: got %v, %v", given, c, err)
		}
	}
}

func TestLocalEmbeddingsOnly(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/x")
	for url, valid := range map[string]bool{
		"": true, "http://embeddings:11434": true, "http://127.0.0.1:11434/": true,
		"https://example.com": false, "http://localhost:11434@example.com": false,
	} {
		t.Setenv("CREWHATCH_EMBED_URL", url)
		if _, err := Load(); (err == nil) != valid {
			t.Fatalf("%s: %v", url, err)
		}
	}
}
