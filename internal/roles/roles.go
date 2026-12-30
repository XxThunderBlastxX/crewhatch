// Package roles reads the role folders that describe each kind of bot.
package roles

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type Option struct {
	ID      string `yaml:"id" json:"id"`
	Name    string `yaml:"name" json:"name"`
	BuiltIn bool   `yaml:"built_in" json:"built_in"` // works without another account
	Later   bool   `yaml:"later" json:"later"`       // can't be used yet
}

type Category struct {
	ID          string   `yaml:"id" json:"id"`
	Name        string   `yaml:"name" json:"name"`
	Description string   `yaml:"description" json:"description"`
	Options     []Option `yaml:"options" json:"options"`
	// Private categories hold things about people or money. Until an admin
	// shares one, only owners and admins can use it, in a private chat.
	Private bool `yaml:"private" json:"private"`
	// Sheets is what a new built-in Excel file starts with.
	Sheets []Sheet `yaml:"sheets" json:"-"`
}

type Sheet struct {
	Name    string   `yaml:"name"`
	Columns []string `yaml:"columns"`
}

type Skill struct {
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description" json:"description"`
	Body        string `yaml:"-" json:"-"`
}

type Role struct {
	ID          string            `yaml:"id" json:"id"`
	Version     int               `yaml:"version" json:"version"`
	Name        string            `yaml:"name" json:"name"`
	Title       string            `yaml:"title" json:"title"`
	Handle      string            `yaml:"handle" json:"handle"`
	Color       string            `yaml:"color" json:"color"`
	Look        string            `yaml:"look" json:"look"` // which animal it is, from web/src/looks.tsx
	Recommended bool              `yaml:"recommended" json:"recommended"`
	Description string            `yaml:"description" json:"description"`
	Handles     []string          `yaml:"handles" json:"handles"`
	Asks        map[string]string `yaml:"asks" json:"asks"`
	Needs       []string          `yaml:"needs" json:"needs"`
	Extras      []string          `yaml:"extras" json:"extras"`
	Rules       []string          `yaml:"rules" json:"rules"`
	SkillNames  []string          `yaml:"skills" json:"-"`
	Skills      []Skill           `yaml:"-" json:"skills"`
}

type Catalog struct {
	Roles      []Role
	Categories []Category
	byID       map[string]*Role
	cats       map[string]*Category
}

// The order roles are offered in on the first screen.
var order = []string{"chief-of-staff", "cto", "engineer", "designer", "marketer", "sales", "hr"}

func strict(data []byte, into any) error {
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	return d.Decode(into)
}

// Load reads and checks every role. A mistake in a role file stops the server
// from starting instead of showing up later as a bot that behaves oddly.
func Load(fsys fs.FS) (*Catalog, error) {
	c := &Catalog{byID: map[string]*Role{}, cats: map[string]*Category{}}
	data, err := fs.ReadFile(fsys, "tools.yaml")
	if err != nil {
		return nil, err
	}
	if err := strict(data, &c.Categories); err != nil {
		return nil, fmt.Errorf("tools.yaml: %w", err)
	}
	for i := range c.Categories {
		cat := &c.Categories[i]
		if len(cat.Options) == 0 {
			return nil, fmt.Errorf("tools.yaml: %s has no options", cat.ID)
		}
		for _, o := range cat.Options {
			if o.BuiltIn && len(cat.Sheets) == 0 {
				return nil, fmt.Errorf("tools.yaml: %s has a built-in option but no sheets", cat.ID)
			}
		}
		c.cats[cat.ID] = cat
	}
	files, err := fs.Glob(fsys, "*/role.yaml")
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		r, err := c.loadRole(fsys, file)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		c.Roles = append(c.Roles, *r)
	}
	sort.SliceStable(c.Roles, func(i, j int) bool { return rank(c.Roles[i].ID) < rank(c.Roles[j].ID) })
	handles := map[string]string{}
	for i := range c.Roles {
		r := &c.Roles[i]
		h := strings.ToLower(r.Handle)
		if other, taken := handles[h]; taken {
			return nil, fmt.Errorf("%s and %s share the handle %s", other, r.ID, r.Handle)
		}
		handles[h] = r.ID
		c.byID[r.ID] = r
	}
	for _, r := range c.Roles {
		for other := range r.Asks {
			if c.byID[other] == nil {
				return nil, fmt.Errorf("%s asks unknown role %q", r.ID, other)
			}
		}
	}
	if len(c.Roles) == 0 {
		return nil, errors.New("no roles found")
	}
	return c, nil
}

func rank(id string) int {
	for i, o := range order {
		if o == id {
			return i
		}
	}
	return len(order)
}

func (c *Catalog) loadRole(fsys fs.FS, file string) (*Role, error) {
	data, err := fs.ReadFile(fsys, file)
	if err != nil {
		return nil, err
	}
	var r Role
	if err := strict(data, &r); err != nil {
		return nil, err
	}
	dir := path.Dir(file)
	switch {
	case r.ID != dir:
		return nil, fmt.Errorf("id %q doesn't match its folder", r.ID)
	case r.Name == "" || r.Handle == "" || r.Description == "":
		return nil, errors.New("name, handle and description are required")
	case strings.ContainsAny(r.Handle, " @"):
		return nil, fmt.Errorf("handle %q can't hold a space or @", r.Handle)
	case len(r.Needs) == 0:
		return nil, errors.New("a role needs at least one tool category")
	case len(r.SkillNames) == 0:
		return nil, errors.New("a role needs at least one skill")
	}
	for _, id := range append(append([]string{}, r.Needs...), r.Extras...) {
		if c.cats[id] == nil {
			return nil, fmt.Errorf("unknown tool category %q", id)
		}
	}
	for _, name := range r.SkillNames {
		data, err := fs.ReadFile(fsys, path.Join(dir, "skills", name, "SKILL.md"))
		if err != nil {
			return nil, err
		}
		s, err := parseSkill(string(data))
		if err != nil {
			return nil, fmt.Errorf("skill %s: %w", name, err)
		}
		if s.Name != name {
			return nil, fmt.Errorf("skill %s calls itself %q", name, s.Name)
		}
		r.Skills = append(r.Skills, *s)
	}
	return &r, nil
}

func parseSkill(text string) (*Skill, error) {
	rest, ok := strings.CutPrefix(text, "---\n")
	head, body, ok2 := strings.Cut(rest, "\n---\n")
	if !ok || !ok2 {
		return nil, errors.New("missing the block between --- lines")
	}
	var s Skill
	if err := yaml.Unmarshal([]byte(head), &s); err != nil {
		return nil, err
	}
	if s.Description == "" {
		return nil, errors.New("missing description")
	}
	s.Body = strings.TrimSpace(body)
	return &s, nil
}

func (c *Catalog) Role(id string) *Role         { return c.byID[id] }
func (c *Catalog) Category(id string) *Category { return c.cats[id] }

// Option returns the option of a category, or nil when it doesn't exist.
func (c *Catalog) Option(category, option string) *Option {
	cat := c.cats[category]
	if cat == nil {
		return nil
	}
	for i := range cat.Options {
		if cat.Options[i].ID == option {
			return &cat.Options[i]
		}
	}
	return nil
}
