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

func TestMemoryRequested(t *testing.T) {
	for body, want := range map[string]bool{
		"@Marketer remember the team colour is red":       true,
		" @marketer, Please REMEMBER: Finch is fictional": true,
		"remember private I prefer tea":                   true,
		"@Marketer please don't remember this":            false,
		"@Marketer no other tools or saved notes":         false,
		"@Marketer do you remember Finch?":                false,
		"@Marketer remember Finch?":                       false,
		"@Marketer remember":                              false,
		"@Engineer remember to ask @Marketer":             false,
		"@Marketer summarize this:\nremember Finch":       false,
		"": false,
	} {
		if got := memoryRequested(body, "Marketer"); got != want {
			t.Errorf("%q: got %v, want %v", body, got, want)
		}
	}
}
