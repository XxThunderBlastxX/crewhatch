package roles

import (
	"testing"

	rolefiles "github.com/crewhatch/crewhatch/roles"
	"testing/fstest"
)

func TestBuiltInRolesLoad(t *testing.T) {
	c, err := Load(rolefiles.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Roles) != 7 || c.Roles[0].ID != "chief-of-staff" {
		t.Fatalf("got %d roles, first %s", len(c.Roles), c.Roles[0].ID)
	}
	for _, r := range c.Roles {
		for _, s := range r.Skills {
			if s.Body == "" {
				t.Errorf("%s/%s has no text", r.ID, s.Name)
			}
		}
	}
}

func TestBadRolesAreRefused(t *testing.T) {
	good := "id: x\nname: X\nhandle: X\ndescription: d\nneeds: [docs]\nskills: [s]\n"
	base := func(role string) fstest.MapFS {
		return fstest.MapFS{
			"tools.yaml":          {Data: []byte("- {id: docs, name: Docs, options: [{id: a, name: A}]}\n")},
			"x/role.yaml":         {Data: []byte(role)},
			"x/skills/s/SKILL.md": {Data: []byte("---\nname: s\ndescription: d\n---\n\nbody\n")},
		}
	}
	if _, err := Load(base(good)); err != nil {
		t.Fatalf("good role refused: %v", err)
	}
	for name, role := range map[string]string{
		"unknown category": "id: x\nname: X\nhandle: X\ndescription: d\nneeds: [nope]\nskills: [s]\n",
		"unknown field":    good + "colour: red\n",
		"no needs":         "id: x\nname: X\nhandle: X\ndescription: d\nskills: [s]\n",
		"wrong folder":     "id: y\nname: X\nhandle: X\ndescription: d\nneeds: [docs]\nskills: [s]\n",
		"missing skill":    "id: x\nname: X\nhandle: X\ndescription: d\nneeds: [docs]\nskills: [s, gone]\n",
		"asks a stranger":  good + "asks: {ghost: data}\n",
	} {
		if _, err := Load(base(role)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
