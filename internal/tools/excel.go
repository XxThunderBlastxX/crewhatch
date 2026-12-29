package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"github.com/crewhatch/crewhatch/internal/roles"
)

const (
	MaxWorkbook = 5 << 20 // bytes in an uploaded file
	maxRows     = 200     // rows one read returns
)

func schema(s string) json.RawMessage { return json.RawMessage(s) }

// excelActions is what a bot can do with a built-in Excel file. Nothing deletes
// rows, so a row keeps its number until someone uploads a different file.
var excelActions = []Action{
	{Name: "read_rows", Title: "Read rows",
		Description: "Read the team's Excel file. Without a sheet it lists every sheet with its columns. With a sheet it returns rows, each with its row number.",
		Schema: schema(`{"type":"object","properties":{
			"sheet":{"type":"string","description":"The sheet's name"},
			"find":{"type":"string","description":"Only rows where some cell holds this text"},
			"skip":{"type":"integer","description":"Matching rows to skip, to read further"}},"required":[]}`)},
	{Name: "add_row", Title: "Add a row", Changes: true,
		Description: "Add one row to a sheet. Read the sheet's columns first. Write dates as YYYY-MM-DD.",
		Schema: schema(`{"type":"object","properties":{
			"sheet":{"type":"string"},
			"values":{"type":"object","description":"Column name to value","additionalProperties":{"type":["string","number","boolean"]}}},"required":["sheet","values"]}`)},
	{Name: "change_row", Title: "Change a row", Changes: true,
		Description: "Change cells in one row. Read the row first, and only pass the columns that change. Write dates as YYYY-MM-DD.",
		Schema: schema(`{"type":"object","properties":{
			"sheet":{"type":"string"},
			"row":{"type":"integer","description":"The row number, as read_rows gave it"},
			"first_cell":{"type":"string","description":"What the row's first column holds now. Checked, so the wrong row is never changed"},
			"values":{"type":"object","description":"Column name to new value. null empties the cell","additionalProperties":{"type":["string","number","boolean","null"]}}},"required":["sheet","row","first_cell","values"]}`)},
}

type excelInput struct {
	Sheet     string         `json:"sheet"`
	Find      string         `json:"find"`
	Skip      int            `json:"skip"`
	Row       int            `json:"row"`
	FirstCell string         `json:"first_cell"`
	Values    map[string]any `json:"values"`
}

func openBook(data []byte) (*excelize.File, error) {
	// The limits stop a small file that unpacks into gigabytes.
	return excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 100 << 20, UnzipXMLSizeLimit: 32 << 20})
}

// CheckWorkbook says whether an uploaded file can be used.
func CheckWorkbook(data []byte) error {
	f, err := openBook(data)
	if err != nil {
		return mistake("That isn't an Excel file Crewhatch can read. Use an .xlsx file without a password.")
	}
	defer f.Close()
	for _, name := range f.GetSheetList() {
		if s, err := loadSheet(f, name); err == nil && len(s.columns) > 0 {
			return nil
		}
	}
	return mistake("The first row of a sheet must hold the column names.")
}

func newBook(sheets []roles.Sheet) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		return nil, err
	}
	for i, s := range sheets {
		if i == 0 {
			err = f.SetSheetName("Sheet1", s.Name)
		} else {
			_, err = f.NewSheet(s.Name)
		}
		if err != nil {
			return nil, err
		}
		if err := f.SetSheetRow(s.Name, "A1", &s.Columns); err != nil {
			return nil, err
		}
		last, _ := excelize.ColumnNumberToName(len(s.Columns))
		if err := f.SetCellStyle(s.Name, "A1", last+"1", bold); err != nil {
			return nil, err
		}
		if err := f.SetColWidth(s.Name, "A", last, 18); err != nil {
			return nil, err
		}
	}
	b, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

type sheet struct {
	name    string
	rows    [][]string
	head    int // the header's row number, 1 for the first
	columns []string
}

func (s *sheet) cell(row, col int) string {
	if row-1 < len(s.rows) && col < len(s.rows[row-1]) {
		return s.rows[row-1][col]
	}
	return ""
}

func loadSheet(f *excelize.File, name string) (*sheet, error) {
	for _, n := range f.GetSheetList() {
		if !strings.EqualFold(n, strings.TrimSpace(name)) {
			continue
		}
		rows, err := f.GetRows(n)
		if err != nil {
			return nil, err
		}
		s := &sheet{name: n, rows: rows, head: 1}
		for i, r := range rows {
			if !blank(r) {
				s.head, s.columns = i+1, r
				break
			}
		}
		return s, nil
	}
	return nil, mistake("There is no sheet called %q. The sheets are: %s.", name, strings.Join(f.GetSheetList(), ", "))
}

func blank(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func quote(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v)
	return strings.TrimSpace(b.String())
}

func readRows(data []byte, in excelInput) (string, error) {
	f, err := openBook(data)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var b strings.Builder
	if strings.TrimSpace(in.Sheet) == "" {
		for _, name := range f.GetSheetList() {
			s, err := loadSheet(f, name)
			if err != nil {
				return "", err
			}
			n := 0
			for _, r := range s.rows[min(s.head, len(s.rows)):] {
				if !blank(r) {
					n++
				}
			}
			fmt.Fprintf(&b, "Sheet %s, %d rows, columns %s\n", quote(name), n, quote(s.columns))
		}
		return b.String(), nil
	}
	s, err := loadSheet(f, in.Sheet)
	if err != nil {
		return "", err
	}
	find := strings.ToLower(strings.TrimSpace(in.Find))
	fmt.Fprintf(&b, "Sheet %s. Row number, then the cells in this order: %s\n", quote(s.name), quote(s.columns))
	matched, shown := 0, 0
	for i := s.head; i < len(s.rows); i++ {
		cells := make([]string, len(s.columns))
		for c := range cells {
			cells[c] = s.cell(i+1, c)
			// A file changed by a program may hold a formula without its result.
			if cells[c] == "" {
				ref, _ := excelize.CoordinatesToCellName(c+1, i+1)
				if formula, _ := f.GetCellFormula(s.name, ref); formula != "" {
					cells[c], _ = f.CalcCellValue(s.name, ref)
				}
			}
		}
		if blank(cells) || find != "" && !strings.Contains(strings.ToLower(strings.Join(cells, "\n")), find) {
			continue
		}
		if matched++; matched <= in.Skip || shown == maxRows {
			continue
		}
		shown++
		fmt.Fprintf(&b, "%d %s\n", i+1, quote(cells))
	}
	fmt.Fprintf(&b, "%d of %d matching rows shown.", shown, matched)
	return b.String(), nil
}

var isoDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// changeBook makes one change and says in words what it was. It is also run
// before asking a person, so they see exactly what would happen and mistakes
// come back to the bot straight away.
func changeBook(data []byte, action string, in excelInput) (out []byte, said string, err error) {
	f, err := openBook(data)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	s, err := loadSheet(f, in.Sheet)
	if err != nil {
		return nil, "", err
	}
	type edit struct {
		col   int
		value any
	}
	var edits []edit
	for name, v := range in.Values {
		col := -1
		for i, c := range s.columns {
			if col < 0 && strings.TrimSpace(c) != "" && strings.EqualFold(strings.TrimSpace(c), strings.TrimSpace(name)) {
				col = i
			}
		}
		if col < 0 {
			return nil, "", mistake("%s has no column called %q. Its columns are: %s.", s.name, name, strings.Join(s.columns, ", "))
		}
		switch x := v.(type) {
		case string:
			if len(x) > 5000 {
				return nil, "", mistake("%s is too long for a cell.", name)
			}
		case float64:
			if math.IsInf(x, 0) || math.IsNaN(x) {
				return nil, "", mistake("%s isn't a number.", name)
			}
		case bool, nil:
		default:
			return nil, "", mistake("%s must be text, a number, or true or false.", name)
		}
		for _, e := range edits {
			if e.col == col {
				return nil, "", mistake("%s is there twice.", name)
			}
		}
		edits = append(edits, edit{col, v})
	}
	if len(edits) == 0 {
		return nil, "", mistake("There is nothing to write.")
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].col < edits[j].col })

	row := in.Row
	switch action {
	case "add_row":
		row = s.head
		for i := s.head; i < len(s.rows); i++ {
			if !blank(s.rows[i]) {
				row = i + 1
			}
		}
		row++
	case "change_row":
		if row <= s.head || row > len(s.rows) || blank(s.rows[row-1]) {
			return nil, "", mistake("%s has no row %d. Read the sheet again.", s.name, row)
		}
		if now := s.cell(row, 0); !strings.EqualFold(strings.TrimSpace(now), strings.TrimSpace(in.FirstCell)) {
			return nil, "", mistake("Row %d of %s doesn't start with %q any more. Read the sheet again.", row, s.name, in.FirstCell)
		}
	default:
		return nil, "", mistake("There is no action called %q.", action)
	}
	day, err := f.NewStyle(&excelize.Style{CustomNumFmt: new("yyyy-mm-dd")})
	if err != nil {
		return nil, "", err
	}
	var parts []string
	for _, e := range edits {
		ref, err := excelize.CoordinatesToCellName(e.col+1, row)
		if err != nil {
			return nil, "", err
		}
		if formula, _ := f.GetCellFormula(s.name, ref); formula != "" {
			return nil, "", mistake("%s in row %d is worked out by a formula, so it can't be written over.", s.columns[e.col], row)
		}
		if action == "add_row" && row > s.head+1 { // look like the row above
			above, _ := excelize.CoordinatesToCellName(e.col+1, row-1)
			if style, err := f.GetCellStyle(s.name, above); err == nil {
				f.SetCellStyle(s.name, ref, ref, style)
			}
		}
		switch x := e.value.(type) {
		case string:
			if t, bad := time.Parse(time.DateOnly, x); isoDate.MatchString(x) && bad == nil {
				if err = f.SetCellValue(s.name, ref, t); err == nil {
					err = f.SetCellStyle(s.name, ref, ref, day)
				}
			} else {
				err = f.SetCellStr(s.name, ref, x) // never a formula, whatever it starts with
			}
		default:
			err = f.SetCellValue(s.name, ref, x)
		}
		if err != nil {
			return nil, "", err
		}
		to := "empty"
		if e.value != nil {
			to = fmt.Sprint(e.value)
		}
		if action == "add_row" {
			parts = append(parts, s.columns[e.col]+": "+to)
		} else {
			from := s.cell(row, e.col)
			if from == "" {
				from = "empty"
			}
			parts = append(parts, fmt.Sprintf("%s: %s → %s", s.columns[e.col], from, to))
		}
	}
	// Results kept from before this change may be wrong now, so drop them. Excel
	// and readRows work them out again.
	if err := f.UpdateLinkedValue(); err != nil {
		return nil, "", err
	}
	b, err := f.WriteToBuffer()
	if err != nil {
		return nil, "", err
	}
	if b.Len() > 2*MaxWorkbook {
		return nil, "", mistake("The Excel file has become too large.")
	}
	if action == "add_row" {
		said = "Add to " + s.name
	} else {
		said = fmt.Sprintf("Change %s in %s, row %d", s.cell(row, 0), s.name, row)
	}
	return b.Bytes(), said + "\n" + strings.Join(parts, "\n"), nil
}

// BookText is a whole Excel file as text, for one that someone put in a chat.
func BookText(data []byte) (string, error) {
	f, err := openBook(data)
	if err != nil {
		return "", mistake("That Excel file can't be read. It may have a password.")
	}
	defer f.Close()
	var b strings.Builder
	for _, name := range f.GetSheetList() {
		fmt.Fprintf(&b, "# Sheet %q\n", name)
		rows, err := f.Rows(name)
		if err != nil {
			continue
		}
		for rows.Next() && b.Len() < 2*MaxWorkbook {
			cells, err := rows.Columns()
			if err != nil {
				break
			}
			b.WriteString(strings.Join(cells, "\t") + "\n")
		}
		rows.Close()
	}
	return b.String(), nil
}
