package bots

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/crewhatch/crewhatch/internal/db"
)

func TestMentioned(t *testing.T) {
	team := []db.Bot{{ID: uuid.New(), Handle: "Engineer"}, {ID: uuid.New(), Handle: "HR"}, {ID: uuid.New(), Handle: "ChiefofStaff"}}
	for body, want := range map[string]string{
		"@Engineer fix it":               "Engineer",
		"ask @hr, then @engineer. @HR":   "HR Engineer",
		"(@HR)":                          "HR",
		"नमस्ते @HR":                     "HR",
		"mail me at a@hr.example":        "",
		"@Engineers are great":           "",
		"write `@HR` or\n```\n@Engineer": "",
		"@@HR":                           "",
		"no one":                         "",
	} {
		var got []string
		for _, b := range Mentioned(body, team) {
			got = append(got, b.Handle)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: got %v, want %q", body, got, want)
		}
	}
}
