package bots

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/model"
	"github.com/crewhatch/crewhatch/internal/tools"
)

const filePart = 30 << 10 // bytes of a file a bot reads at a time

var anID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// fileLines names the files a message carries, so a bot can open them.
func (s *scene) fileLines(list []db.File) string {
	out := ""
	for _, f := range list {
		if f.Deleted {
			continue
		}
		s.files = true
		out += fmt.Sprintf("\n[file %q, %d KB, id %s]", f.Name, f.Size/1024+1, f.ID)
	}
	return out
}

func (e *Engine) fileTool(r *run) tool {
	return tool{
		Tool: model.Tool{
			Name:        "read_file",
			Description: "Read a file someone put in this chat. Works for text, code, CSV, Excel and Word files, not for pictures or PDF. A long file comes in parts.",
			Properties: map[string]any{
				"id":   map[string]any{"type": "string", "description": "The file's id, as listed"},
				"from": map[string]any{"type": "integer", "description": "Where to go on in a long file. Leave out to start at the beginning."},
			},
			Required: []string{"id"},
		},
		call: func(ctx context.Context, input json.RawMessage) (string, bool) {
			var in struct {
				ID   string
				From int
			}
			json.Unmarshal(input, &in)
			if why := e.tight(ctx, r, wrapTime/2); why != "" {
				return why, true
			}
			id, err := uuid.Parse(in.ID)
			var f db.File
			if err == nil {
				f, err = e.Chat.Q.GetFile(ctx, id)
			}
			// Only files from this chat, which the person who asked can open too.
			if err != nil || f.ChannelID != r.channel.ID || f.MessageID == nil || f.Deleted {
				return "There is no file with that id in this chat.", true
			}
			data, err := e.Chat.Q.GetFileData(ctx, id)
			if err != nil {
				slog.Error("a bot couldn't open a file", "error", err)
				return "The file couldn't be opened.", true
			}
			text, err := fileText(f.Name, data)
			if err != nil {
				return err.Error(), true
			}
			from := min(max(in.From, 0), len(text))
			part := text[from:]
			if len(part) > filePart {
				part = part[:filePart]
			}
			end := from + len(part)
			part = strings.ToValidUTF8(part, "")
			if end < len(text) {
				part += fmt.Sprintf("\n\n(The file goes on. Read more with from %d of %d.)", end, len(text))
			}
			if strings.TrimSpace(part) == "" {
				return "The file is empty.", false
			}
			return part, false
		},
	}
}

var errKind = errors.New("You can't read this kind of file yet. Say so, and ask the person to paste the part that matters.")

func fileText(name string, data []byte) (string, error) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".xlsx", ".xlsm":
		return tools.BookText(data)
	case ".docx":
		return wordText(data)
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", errKind
	}
	return string(data), nil
}

// wordText takes the words out of a .docx file and leaves the looks behind.
func wordText(data []byte) (string, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", errKind
	}
	f, err := z.Open("word/document.xml")
	if err != nil {
		return "", errKind
	}
	defer f.Close()
	d := xml.NewDecoder(io.LimitReader(f, 32<<20)) // a small file can unpack into gigabytes
	var b strings.Builder
	inText := false
	for {
		t, err := d.Token()
		if err != nil {
			if err != io.EOF && b.Len() == 0 {
				return "", errKind
			}
			return b.String(), nil
		}
		switch t := t.(type) {
		case xml.StartElement:
			inText = t.Name.Local == "t"
			if t.Name.Local == "tab" {
				b.WriteByte('\t')
			}
		case xml.EndElement:
			inText = false
			switch t.Name.Local {
			case "p", "br":
				b.WriteByte('\n')
			case "tc":
				b.WriteString("| ")
			}
		case xml.CharData:
			if inText {
				b.Write(t)
			}
		}
	}
}
