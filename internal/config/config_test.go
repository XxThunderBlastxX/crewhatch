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
