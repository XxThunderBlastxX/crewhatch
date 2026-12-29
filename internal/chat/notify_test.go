package chat

import (
	"testing"

	"github.com/google/uuid"

	"github.com/crewhatch/crewhatch/internal/db"
)

func TestPeople(t *testing.T) {
	list := []db.ListMembersRow{{ID: uuid.New(), Name: "Asha"}, {ID: uuid.New(), Name: "Asha Rao"}, {ID: uuid.New(), Name: "आशा"}, {ID: uuid.New(), Name: "Ben"}, {ID: uuid.New(), Name: "ben"}}
	names := map[uuid.UUID]string{}
	for i, m := range list {
		names[m.ID] = string(rune('0' + i))
	}
	for body, want := range map[string]string{
		"@Asha Rao, look":      "1",
		"@asha look":           "0",
		"ask @Asha then @ASHA": "0",
		"(@Asha Raoul)":        "0",
		"@Ben":                 "34",
		"नमस्ते @आशा, देखो": "2",
		"@आशाा":                  "",
		"mail me at x@Ben.com":   "",
		"@Benjamin":              "",
		"`@Ben` and ```\n@Asha":  "",
		"@@Ben":                  "",
		"no one @ all":           "",
		"@Ben @Asha Rao @nobody": "341",
	} {
		got := ""
		for _, id := range People(body, list) {
			got += names[id]
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
}
