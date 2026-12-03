package tools

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	_ "modernc.org/sqlite"
)

const (
	maxDocumentBytes    = 50 * 1024 * 1024
	maxXLSXRowsPerSheet = 5000
	maxXLSXCols         = 256
	sqlitePreviewRows   = 5
	sqliteMaxTables     = 200
	sqliteCellChars     = 80
	maxNotebookOutChars = 20_000
)

var (
	extractableExt = map[string]bool{
		".ipynb": true, ".docx": true, ".xlsx": true,
		".db": true, ".sqlite": true, ".sqlite3": true,
	}
	nsW         = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsS         = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	nsRel       = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsPkg       = "http://schemas.openxmlformats.org/package/2006/relationships"
	cellLabels  = map[string]string{"markdown": "Markdown", "code": "Code", "raw": "Raw"}
	sqliteMagic = []byte("SQLite format 3\x00")
)

func isExtractableDocument(p string) bool {
	return extractableExt[strings.ToLower(filepath.Ext(p))]
}

func extractDocument(path string, data []byte) (string, error) {
	if len(data) > maxDocumentBytes {
		return "", fmt.Errorf("Document too large to convert (%s bytes, limit is %s)", commaInt(len(data)), commaInt(maxDocumentBytes))
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".ipynb":
		return extractNotebook(data, path)
	case ".docx":
		return extractDOCX(data)
	case ".xlsx":
		return extractXLSX(data)
	case ".db", ".sqlite", ".sqlite3":
		return extractSQLite(path, data)
	default:
		return "", fmt.Errorf("Unsupported document type: %q", path)
	}
}

func extractNotebook(data []byte, displayPath string) (string, error) {
	var nb map[string]any
	if err := json.Unmarshal(data, &nb); err != nil {
		return "", fmt.Errorf("Not a valid notebook: %v", err)
	}
	type cellRef struct {
		ptr  string
		cell map[string]any
	}
	var cells []cellRef
	if raw, ok := nb["cells"].([]any); ok {
		for i, c := range raw {
			m, _ := c.(map[string]any)
			cells = append(cells, cellRef{fmt.Sprintf(".cells[%d].outputs", i), m})
		}
	} else if sheets, ok := nb["worksheets"].([]any); ok {
		for wi, ws := range sheets {
			m, _ := ws.(map[string]any)
			list, _ := m["cells"].([]any)
			for ci, c := range list {
				cm, _ := c.(map[string]any)
				cells = append(cells, cellRef{fmt.Sprintf(".worksheets[%d].cells[%d].outputs", wi, ci), cm})
			}
		}
	}
	if len(cells) == 0 {
		return "", fmt.Errorf("Notebook contains no cells")
	}
	counts := map[string]int{"markdown": 0, "code": 0, "raw": 0}
	var out []string
	for _, cr := range cells {
		if cr.cell == nil {
			continue
		}
		typ, _ := cr.cell["cell_type"].(string)
		label, ok := cellLabels[typ]
		if !ok {
			continue
		}
		counts[typ]++
		suffix := ""
		if typ != "raw" {
			suffix = fmt.Sprintf(" %d", counts[typ])
		}
		source := strings.TrimRight(notebookSource(cr.cell["source"]), "\n")
		out = append(out, "# ── "+label+" cell"+suffix+" ──", source, "")
		if typ == "code" {
			rendered := notebookOutputs(cr.cell, cr.ptr, displayPath)
			if rendered != "" {
				out = append(out, fmt.Sprintf("# ── Output (cell %d) ──", counts[typ]), strings.TrimRight(rendered, "\n"), "")
			}
		}
	}
	return joinExtracted(out, "Notebook contains no readable cells")
}

func notebookSource(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var b strings.Builder
		for _, x := range t {
			if s, ok := x.(string); ok {
				b.WriteString(s)
			}
		}
		return b.String()
	default:
		return ""
	}
}

func notebookOutputs(cell map[string]any, jq, filename string) string {
	outs, _ := cell["outputs"].([]any)
	var parts []string
	for _, o := range outs {
		m, _ := o.(map[string]any)
		if s := notebookOutputText(m); s != "" {
			parts = append(parts, s)
		}
	}
	joined := strings.Join(parts, "\n")
	if len(joined) <= maxNotebookOutChars {
		return joined
	}
	hint := ""
	if jq != "" && filename != "" {
		hint = fmt.Sprintf(" — full output: jq -r '%s' %s", jq, filename)
	}
	omitted := len(joined) - maxNotebookOutChars
	return joined[:maxNotebookOutChars] + fmt.Sprintf("\n… [%s output chars truncated%s]", commaInt(omitted), hint)
}

func notebookOutputText(output map[string]any) string {
	if output == nil {
		return ""
	}
	otype, _ := output["output_type"].(string)
	if otype == "stream" {
		return strings.TrimRight(notebookSource(output["text"]), "\n") // keep body if non-blank later
	}
	if otype == "error" || otype == "pyerr" {
		header := strings.TrimRight(fmt.Sprintf("Error: %v: %v", output["ename"], output["evalue"]), ": ")
		var tb []string
		if arr, ok := output["traceback"].([]any); ok {
			for _, x := range arr {
				if s, ok := x.(string); ok {
					tb = append(tb, s)
				}
			}
		}
		return strings.TrimRight(header+"\n"+strings.Join(tb, "\n"), "\n")
	}
	if otype != "execute_result" && otype != "display_data" && otype != "pyout" {
		if otype == "stream" {
			body := strings.TrimSpace(notebookSource(output["text"]))
			if body == "" {
				return ""
			}
			return notebookSource(output["text"])
		}
		return ""
	}
	data, _ := output["data"].(map[string]any)
	if data == nil {
		return ""
	}
	if _, ok := data["application/vnd.jupyter.widget-view+json"]; ok {
		return "[interactive widget — omitted]"
	}
	for _, mime := range []string{"text/plain", "text/markdown"} {
		if v, ok := data[mime]; ok {
			body := notebookSource(v)
			if strings.TrimSpace(body) != "" {
				return body
			}
		}
	}
	return ""
}

func joinExtracted(lines []string, empty string) (string, error) {
	ok := false
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			ok = true
			break
		}
	}
	if !ok {
		return "", fmt.Errorf("%s", empty)
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n", nil
}

func extractDOCX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("Not a valid DOCX: %v", err)
	}
	var raw []byte
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			raw, err = io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return "", err
			}
			break
		}
	}
	if raw == nil {
		return "", fmt.Errorf("Missing word/document.xml")
	}
	type node struct {
		XMLName xml.Name
		Text    string `xml:",chardata"`
		Nodes   []node `xml:",any"`
	}
	var root node
	if err := xml.Unmarshal(raw, &root); err != nil {
		return "", fmt.Errorf("Malformed XML in word/document.xml: %v", err)
	}
	var lines []string
	var walkP func(node)
	var collect func(node, *strings.Builder, map[*node]bool)
	collect = func(n node, b *strings.Builder, skip map[*node]bool) {
		// skip handled by not descending into w:rt
		if n.XMLName.Space == nsW && n.XMLName.Local == "rt" {
			return
		}
		if n.XMLName.Space == nsW && n.XMLName.Local == "t" {
			b.WriteString(n.Text)
		}
		if n.XMLName.Space == nsW && (n.XMLName.Local == "tab") {
			b.WriteByte('\t')
		}
		if n.XMLName.Space == nsW && (n.XMLName.Local == "br" || n.XMLName.Local == "cr") {
			b.WriteByte('\n')
		}
		for _, c := range n.Nodes {
			collect(c, b, skip)
		}
	}
	walkP = func(n node) {
		if n.XMLName.Space == nsW && n.XMLName.Local == "p" {
			var b strings.Builder
			collect(n, &b, nil)
			lines = append(lines, strings.Split(b.String(), "\n")...)
			return
		}
		for _, c := range n.Nodes {
			walkP(c)
		}
	}
	walkP(root)
	return joinExtracted(lines, "DOCX contains no extractable text")
}

func extractXLSX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("Not a valid XLSX: %v", err)
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	read := func(name string) ([]byte, error) {
		f := files[name]
		if f == nil {
			return nil, fmt.Errorf("missing %s", name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}
	shared := readSharedStrings(optionalBytes(read("xl/sharedStrings.xml")))
	rels := readRels(optionalBytes(read("xl/_rels/workbook.xml.rels")))
	wb, err := read("xl/workbook.xml")
	if err != nil {
		return "", err
	}
	var out []string
	dec := xml.NewDecoder(bytes.NewReader(wb))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Space != nsS || se.Name.Local != "sheet" {
			continue
		}
		name, id, state := "", "", "visible"
		for _, a := range se.Attr {
			switch {
			case a.Name.Local == "name":
				name = a.Value
			case a.Name.Local == "id" && a.Name.Space == nsRel:
				id = a.Value
			case a.Name.Local == "state":
				state = a.Value
			}
		}
		if state == "hidden" || state == "veryHidden" {
			continue
		}
		target := strings.TrimPrefix(rels[id], "/")
		part := path.Clean(target)
		if !strings.HasPrefix(part, "xl/") {
			part = path.Join("xl", target)
		}
		raw, err := read(part)
		if err != nil {
			continue
		}
		rows := parseSheetRows(raw, shared)
		out = append(out, "# ── Sheet: "+name+" ──")
		if len(rows) == 0 {
			out = append(out, "(empty)", "")
		} else {
			for _, row := range rows {
				out = append(out, strings.Join(row, "\t"))
			}
			out = append(out, "")
		}
	}
	return joinExtracted(out, "XLSX has no visible sheets with content")
}

func optionalBytes(b []byte, err error) []byte {
	if err != nil {
		return nil
	}
	return b
}

func readSharedStrings(raw []byte) []string {
	if raw == nil {
		return nil
	}
	type tnode struct {
		XMLName xml.Name
		Text    string  `xml:",chardata"`
		Nodes   []tnode `xml:",any"`
	}
	var root tnode
	if xml.Unmarshal(raw, &root) != nil {
		return nil
	}
	var out []string
	var textOf func(tnode) string
	textOf = func(n tnode) string {
		if n.XMLName.Space == nsS && n.XMLName.Local == "t" {
			return n.Text
		}
		if n.XMLName.Space == nsS && n.XMLName.Local == "rPh" {
			return ""
		}
		var b strings.Builder
		for _, c := range n.Nodes {
			b.WriteString(textOf(c))
		}
		return b.String()
	}
	var walkSI func(tnode)
	walkSI = func(n tnode) {
		if n.XMLName.Space == nsS && n.XMLName.Local == "si" {
			out = append(out, textOf(n))
			return
		}
		for _, c := range n.Nodes {
			walkSI(c)
		}
	}
	walkSI(root)
	return out
}

func readRels(raw []byte) map[string]string {
	rels := map[string]string{}
	if raw == nil {
		return rels
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" {
			continue
		}
		id, target := "", ""
		for _, a := range se.Attr {
			if a.Name.Local == "Id" {
				id = a.Value
			}
			if a.Name.Local == "Target" {
				target = a.Value
			}
		}
		if id != "" {
			rels[id] = target
		}
	}
	return rels
}

func parseSheetRows(raw []byte, shared []string) [][]string {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var rows [][]string
	var cells map[int]string
	maxCol := -1
	nRows := 0
	inRow := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch se := tok.(type) {
		case xml.StartElement:
			if se.Name.Space == nsS && se.Name.Local == "row" {
				if nRows >= maxXLSXRowsPerSheet {
					inRow = false
					continue
				}
				inRow = true
				cells = map[int]string{}
				maxCol = -1
				nRows++
			} else if inRow && se.Name.Space == nsS && se.Name.Local == "c" {
				ref, typ := "", ""
				for _, a := range se.Attr {
					if a.Name.Local == "r" {
						ref = a.Value
					}
					if a.Name.Local == "t" {
						typ = a.Value
					}
				}
				col := maxCol + 1
				if ref != "" {
					col = colIndex(ref)
				}
				val := readCellInner(dec, typ, shared)
				if col < maxXLSXCols {
					cells[col] = val
					if col > maxCol {
						maxCol = col
					}
				}
			}
		case xml.EndElement:
			if se.Name.Space == nsS && se.Name.Local == "row" && inRow {
				row := make([]string, maxCol+1)
				for i := 0; i <= maxCol; i++ {
					row[i] = cells[i]
				}
				rows = append(rows, row)
				inRow = false
			}
		}
	}
	for len(rows) > 0 {
		empty := true
		for _, v := range rows[len(rows)-1] {
			if strings.TrimSpace(v) != "" {
				empty = false
				break
			}
		}
		if !empty {
			break
		}
		rows = rows[:len(rows)-1]
	}
	return rows
}

func readCellInner(dec *xml.Decoder, typ string, shared []string) string {
	var v, inline string
	depth := 1
	inV, inT, inIS := false, false, false
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch se := tok.(type) {
		case xml.StartElement:
			depth++
			switch se.Name.Local {
			case "v":
				inV = true
			case "t":
				inT = true
			case "is":
				inIS = true
			}
		case xml.EndElement:
			depth--
			switch se.Name.Local {
			case "v":
				inV = false
			case "t":
				inT = false
			case "is":
				inIS = false
			}
		case xml.CharData:
			if inV {
				v += string(se)
			} else if inT && (inIS || typ == "inlineStr") {
				inline += string(se)
			}
		}
	}
	switch typ {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || i < 0 || i >= len(shared) {
			return ""
		}
		return shared[i]
	case "inlineStr":
		return inline
	case "b":
		if strings.TrimSpace(v) == "1" || strings.EqualFold(strings.TrimSpace(v), "true") {
			return "TRUE"
		}
		return "FALSE"
	case "e":
		if v == "" {
			return "#ERROR"
		}
		return v
	default:
		return v
	}
}

func colIndex(ref string) int {
	acc := 0
	for _, ch := range ref {
		if !unicode.IsLetter(ch) {
			break
		}
		acc = acc*26 + int(unicode.ToUpper(ch)-'A') + 1
	}
	if acc-1 < 0 {
		return 0
	}
	return acc - 1
}

func extractSQLite(path string, data []byte) (string, error) {
	if len(data) < len(sqliteMagic) || !bytes.Equal(data[:len(sqliteMagic)], sqliteMagic) {
		return "", fmt.Errorf("not a SQLite database (magic bytes do not match)")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	dsn := "file:" + filepath.ToSlash(abs) + "?mode=ro&immutable=1"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return "", fmt.Errorf("SQLite read failed: %v", err)
	}
	defer db.Close()
	q, err := db.Query(`SELECT type, name, sql FROM sqlite_master WHERE sql IS NOT NULL ORDER BY type DESC, name`)
	if err != nil {
		return "", fmt.Errorf("SQLite read failed: %v", err)
	}
	type obj struct{ typ, name, sql string }
	var tables, others []obj
	for q.Next() {
		var o obj
		if err := q.Scan(&o.typ, &o.name, &o.sql); err != nil {
			q.Close()
			return "", fmt.Errorf("SQLite read failed: %v", err)
		}
		if o.typ == "table" {
			tables = append(tables, o)
		} else {
			others = append(others, o)
		}
	}
	q.Close()
	out := []string{"# SQLite database", "", fmt.Sprintf("%d table(s), %d index/view/trigger(s)", len(tables), len(others))}
	shown := tables
	if len(shown) > sqliteMaxTables {
		shown = tables[:sqliteMaxTables]
	}
	for _, t := range shown {
		quoted := `"` + strings.ReplaceAll(t.name, `"`, `""`) + `"`
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM " + quoted).Scan(&count); err != nil {
			return "", fmt.Errorf("SQLite read failed: %v", err)
		}
		out = append(out, "", fmt.Sprintf("## %s  (%s rows)", t.name, commaInt(count)), strings.TrimSpace(t.sql))
		qr, err := db.Query("SELECT * FROM " + quoted + " LIMIT " + strconv.Itoa(sqlitePreviewRows))
		if err != nil {
			return "", fmt.Errorf("SQLite read failed: %v", err)
		}
		cols, _ := qr.Columns()
		var preview [][]string
		for qr.Next() {
			raw := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range raw {
				ptrs[i] = &raw[i]
			}
			if err := qr.Scan(ptrs...); err != nil {
				qr.Close()
				return "", fmt.Errorf("SQLite read failed: %v", err)
			}
			row := make([]string, len(cols))
			for i, v := range raw {
				row[i] = sqliteCell(v)
			}
			preview = append(preview, row)
		}
		qr.Close()
		if len(preview) > 0 {
			out = append(out, "| "+strings.Join(cols, " | ")+" |")
			out = append(out, "|"+strings.Repeat("---|", len(cols)))
			for _, row := range preview {
				out = append(out, "| "+strings.Join(row, " | ")+" |")
			}
		}
	}
	if len(tables) > sqliteMaxTables {
		out = append(out, fmt.Sprintf("\n... %d more tables omitted", len(tables)-sqliteMaxTables))
	}
	if len(others) > 0 {
		out = append(out, "", "## Indexes / views / triggers")
		for _, o := range others {
			out = append(out, fmt.Sprintf("- %s %s", o.typ, o.name))
		}
	}
	out = append(out, "", "Query it with the terminal: sqlite3 <path> 'SELECT ...'  (or Python's sqlite3 module).")
	return strings.Join(out, "\n"), nil
}

func sqliteCell(v any) string {
	if v == nil {
		return "NULL"
	}
	if b, ok := v.([]byte); ok {
		return fmt.Sprintf("<blob %d bytes>", len(b))
	}
	text := strings.ReplaceAll(fmt.Sprint(v), "|", "\\|")
	text = strings.ReplaceAll(text, "\n", " ")
	if len(text) <= sqliteCellChars {
		return text
	}
	return text[:sqliteCellChars-1] + "…"
}
