package main

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxOutChars = 1000000

func textResult(s string) ToolResult {
	if len(s) > maxOutChars {
		s = s[:maxOutChars] + fmt.Sprintf("\n...[cortado: %d chars]", len(s)-maxOutChars)
	}
	return ToolResult{Content: []ContentItem{{Type: "text", Text: s}}}
}

func strArg(a map[string]interface{}, k string) string {
	v, _ := a[k].(string)
	return v
}

func intArg(a map[string]interface{}, k string, def int) int {
	switch v := a[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return def
	}
}

func boolArg(a map[string]interface{}, k string, def bool) bool {
	if v, ok := a[k].(bool); ok {
		return v
	}
	return def
}

func paginateLines(text string, offset, limit, maxChars int) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if limit <= 0 || limit > 5000 {
		limit = 300
	}
	if maxChars <= 0 || maxChars > 250000 {
		maxChars = 70000
	}
	start := offset
	if offset < 0 {
		start = len(lines) + offset
		if start < 0 {
			start = 0
		}
	}
	if start > len(lines) {
		start = len(lines)
	}
	var sel []string
	chars := 0
	more := false
	for i := start; i < len(lines); i++ {
		if len(sel) >= limit || chars+len(lines[i])+1 > maxChars {
			more = true
			break
		}
		sel = append(sel, lines[i])
		chars += len(lines[i]) + 1
	}
	end := start + len(sel)
	status := "fim do arquivo"
	if more {
		status = "há mais conteúdo"
	}
	return fmt.Sprintf("[linhas %d-%d; próximo offset: %d; %s]\n%s", start+1, end, end, status, strings.Join(sel, "\n"))
}

var imageMimes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".bmp":  "image/bmp",
}

func readDocx(p string) (string, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return "", err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			defer rc.Close()
			dec := xml.NewDecoder(rc)
			var out strings.Builder
			inT := false
			for {
				tok, err := dec.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					return "", err
				}
				switch el := tok.(type) {
				case xml.StartElement:
					if el.Name.Local == "t" {
						inT = true
					}
				case xml.EndElement:
					if el.Name.Local == "t" {
						inT = false
					} else if el.Name.Local == "p" {
						out.WriteByte('\n')
					}
				case xml.CharData:
					if inT {
						out.Write(el)
					}
				}
			}
			return strings.TrimSpace(out.String()), nil
		}
	}
	return "", errors.New("word/document.xml não encontrado")
}

func readXlsx(p string) (string, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return "", err
	}
	defer zr.Close()

	var shared []string
	var sheets []*zip.File
	for _, f := range zr.File {
		if f.Name == "xl/sharedStrings.xml" {
			rc, err := f.Open()
			if err == nil {
				var sst struct {
					SI []struct {
						T string `xml:"t"`
						R []struct {
							T string `xml:"t"`
						} `xml:"r"`
					} `xml:"si"`
				}
				_ = xml.NewDecoder(rc).Decode(&sst)
				rc.Close()
				for _, si := range sst.SI {
					if si.T != "" {
						shared = append(shared, si.T)
					} else {
						var b strings.Builder
						for _, r := range si.R {
							b.WriteString(r.T)
						}
						shared = append(shared, b.String())
					}
				}
			}
		} else if strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml") {
			sheets = append(sheets, f)
		}
	}
	sort.Slice(sheets, func(i, j int) bool { return sheets[i].Name < sheets[j].Name })

	var out strings.Builder
	for _, sh := range sheets {
		rc, err := sh.Open()
		if err != nil {
			continue
		}
		var ws struct {
			Rows []struct {
				Cells []struct {
					T  string `xml:"t,attr"`
					V  string `xml:"v"`
					IS struct {
						T string `xml:"t"`
					} `xml:"is"`
				} `xml:"c"`
			} `xml:"sheetData>row"`
		}
		_ = xml.NewDecoder(rc).Decode(&ws)
		rc.Close()
		out.WriteString("=== " + filepath.Base(sh.Name) + " ===\n")
		for _, row := range ws.Rows {
			vals := make([]string, 0, len(row.Cells))
			for _, c := range row.Cells {
				if c.T == "s" {
					if idx, err := strconv.Atoi(c.V); err == nil && idx >= 0 && idx < len(shared) {
						vals = append(vals, shared[idx])
						continue
					}
				}
				if c.IS.T != "" {
					vals = append(vals, c.IS.T)
				} else {
					vals = append(vals, c.V)
				}
			}
			out.WriteString(strings.Join(vals, "\t") + "\n")
		}
	}
	return strings.TrimSpace(out.String()), nil
}

// shortcut: extrator simples FlateDecode+Tj/TJ em Go puro; atualizar se precisar PDFs escaneados/complexos
func extractPDFText(data []byte) string {
	streamRe := regexp.MustCompile(`(?s)stream\r?\n(.*?)\r?\nendstream`)
	btRe := regexp.MustCompile(`(?s)BT(.*?)ET`)
	opRe := regexp.MustCompile(`\(([^()\\]*(?:\\.[^()\\]*)*)\)\s*Tj|\[(.*?)\]\s*TJ`)
	innerRe := regexp.MustCompile(`\(([^()\\]*(?:\\.[^()\\]*)*)\)`)

	var out []string
	for _, sm := range streamRe.FindAllSubmatch(data, -1) {
		raw := sm[1]
		if zr, err := zlib.NewReader(bytes.NewReader(raw)); err == nil {
			if dec, err := io.ReadAll(zr); err == nil {
				raw = dec
			}
			zr.Close()
		}
		for _, bm := range btRe.FindAllSubmatch(raw, -1) {
			var line strings.Builder
			for _, om := range opRe.FindAllSubmatch(bm[1], -1) {
				if len(om[1]) > 0 {
					line.WriteString(unescapePDF(string(om[1])))
				} else if len(om[2]) > 0 {
					for _, im := range innerRe.FindAllSubmatch(om[2], -1) {
						line.WriteString(unescapePDF(string(im[1])))
					}
				}
			}
			if line.Len() > 0 {
				out = append(out, line.String())
			}
		}
	}
	if len(out) == 0 {
		return "[PDF sem texto extraível]"
	}
	return strings.Join(out, "\n")
}

func unescapePDF(s string) string {
	r := strings.NewReplacer(`\n`, "\n", `\r`, "\r", `\t`, "\t", `\(`, "(", `\)`, ")", `\\`, `\`)
	return r.Replace(s)
}

func buildTools(cfg *Config, cfgPath string, sessMgr *SessionManager) []ToolDef {
	fsTools := []ToolDef{
		{
			Name:        "read_file",
			Description: "Lê arquivo de texto (paginado), imagem (PNG/JPG/GIF/WEBP/BMP no formato MCP) ou documento (.pdf, .docx, .xlsx).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path":      map[string]interface{}{"type": "string"},
					"offset":    map[string]interface{}{"type": "number"},
					"limit":     map[string]interface{}{"type": "number"},
					"max_chars": map[string]interface{}{"type": "number"},
				},
				"required": []string{"path"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				p, err := assertPathAllowed(strArg(a, "path"), cfg)
				if err != nil {
					return ToolResult{}, err
				}
				ext := strings.ToLower(filepath.Ext(p))
				if mime, ok := imageMimes[ext]; ok {
					b, err := os.ReadFile(p)
					if err != nil {
						return ToolResult{}, err
					}
					return ToolResult{Content: []ContentItem{
						{Type: "image", Data: base64.StdEncoding.EncodeToString(b), MimeType: mime},
						{Type: "text", Text: fmt.Sprintf("[imagem: %s (%d bytes)]", filepath.Base(p), len(b))},
					}}, nil
				}
				off := intArg(a, "offset", 0)
				lim := intArg(a, "limit", 300)
				mc := intArg(a, "max_chars", 70000)
				switch ext {
				case ".docx":
					t, err := readDocx(p)
					if err != nil {
						return ToolResult{}, err
					}
					return textResult(paginateLines(t, off, lim, mc)), nil
				case ".xlsx":
					t, err := readXlsx(p)
					if err != nil {
						return ToolResult{}, err
					}
					return textResult(paginateLines(t, off, lim, mc)), nil
				case ".pdf":
					b, err := os.ReadFile(p)
					if err != nil {
						return ToolResult{}, err
					}
					return textResult(paginateLines(extractPDFText(b), off, lim, mc)), nil
				default:
					b, err := os.ReadFile(p)
					if err != nil {
						return ToolResult{}, err
					}
					return textResult(paginateLines(string(b), off, lim, mc)), nil
				}
			},
		},
		{
			Name:        "write_file",
			Description: "Cria ou sobrescreve arquivo (suporta append e encoding=base64).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path":     map[string]interface{}{"type": "string"},
					"content":  map[string]interface{}{"type": "string"},
					"append":   map[string]interface{}{"type": "boolean"},
					"encoding": map[string]interface{}{"type": "string"},
				},
				"required": []string{"path", "content"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				p, err := assertPathAllowed(strArg(a, "path"), cfg)
				if err != nil {
					return ToolResult{}, err
				}
				if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
					return ToolResult{}, err
				}
				var data []byte
				if strings.EqualFold(strArg(a, "encoding"), "base64") {
					data, err = base64.StdEncoding.DecodeString(strArg(a, "content"))
					if err != nil {
						return ToolResult{}, err
					}
				} else {
					data = []byte(strArg(a, "content"))
				}
				if boolArg(a, "append", false) {
					f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
					if err != nil {
						return ToolResult{}, err
					}
					_, werr := f.Write(data)
					cerr := f.Close()
					if werr != nil {
						return ToolResult{}, werr
					}
					return textResult("ok: appended " + p), cerr
				}
				if err := os.WriteFile(p, data, 0644); err != nil {
					return ToolResult{}, err
				}
				return textResult(fmt.Sprintf("ok: %s (%d bytes)", p, len(data))), nil
			},
		},
		{
			Name:        "edit_file",
			Description: "Substitui texto exato em um arquivo (exige correspondência única quando replace_all=false).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path":        map[string]interface{}{"type": "string"},
					"old_text":    map[string]interface{}{"type": "string"},
					"new_text":    map[string]interface{}{"type": "string"},
					"replace_all": map[string]interface{}{"type": "boolean"},
				},
				"required": []string{"path", "old_text", "new_text"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				p, err := assertPathAllowed(strArg(a, "path"), cfg)
				if err != nil {
					return ToolResult{}, err
				}
				b, err := os.ReadFile(p)
				if err != nil {
					return ToolResult{}, err
				}
				src := string(b)
				oldT := strArg(a, "old_text")
				newT := strArg(a, "new_text")
				if oldT == "" {
					return ToolResult{}, errors.New("old_text vazio")
				}
				cnt := strings.Count(src, oldT)
				if cnt == 0 {
					return ToolResult{}, errors.New("old_text não encontrado")
				}
				var out string
				if boolArg(a, "replace_all", false) {
					out = strings.ReplaceAll(src, oldT, newT)
				} else {
					if cnt > 1 {
						return ToolResult{}, fmt.Errorf("old_text aparece %d vezes; forneça mais contexto ou use replace_all=true", cnt)
					}
					out = strings.Replace(src, oldT, newT, 1)
				}
				if err := os.WriteFile(p, []byte(out), 0644); err != nil {
					return ToolResult{}, err
				}
				return textResult("ok: editado " + p), nil
			},
		},
		{
			Name:        "list_directory",
			Description: "Lista arquivos e subpastas de um diretório (com paginação e detalhes opcionais).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path":    map[string]interface{}{"type": "string"},
					"offset":  map[string]interface{}{"type": "number"},
					"limit":   map[string]interface{}{"type": "number"},
					"details": map[string]interface{}{"type": "boolean"},
				},
				"required": []string{"path"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				p, err := assertPathAllowed(strArg(a, "path"), cfg)
				if err != nil {
					return ToolResult{}, err
				}
				entries, err := os.ReadDir(p)
				if err != nil {
					return ToolResult{}, err
				}
				off := intArg(a, "offset", 0)
				if off < 0 {
					off = 0
				}
				if off > len(entries) {
					off = len(entries)
				}
				lim := intArg(a, "limit", 500)
				if lim <= 0 || lim > 2000 {
					lim = 500
				}
				end := off + lim
				if end > len(entries) {
					end = len(entries)
				}
				details := boolArg(a, "details", false)
				lines := make([]string, 0, end-off)
				for _, e := range entries[off:end] {
					kind := "FILE"
					if e.IsDir() {
						kind = "DIR "
					}
					if details && !e.IsDir() {
						if info, err := e.Info(); err == nil {
							lines = append(lines, fmt.Sprintf("[%s] %s (%d bytes)", kind, e.Name(), info.Size()))
							continue
						}
					}
					lines = append(lines, fmt.Sprintf("[%s] %s", kind, e.Name()))
				}
				if end < len(entries) {
					lines = append(lines, fmt.Sprintf("...[%d restantes; próximo offset=%d]", len(entries)-end, end))
				}
				return textResult(strings.Join(lines, "\n")), nil
			},
		},
		{
			Name:        "create_directory",
			Description: "Cria diretório (recursivamente).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{"path": map[string]interface{}{"type": "string"}},
				"required":   []string{"path"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				p, err := assertPathAllowed(strArg(a, "path"), cfg)
				if err != nil {
					return ToolResult{}, err
				}
				if err := os.MkdirAll(p, 0755); err != nil {
					return ToolResult{}, err
				}
				return textResult("ok: " + p), nil
			},
		},
		{
			Name:        "move_path",
			Description: "Move ou renomeia arquivo/diretório.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"source":      map[string]interface{}{"type": "string"},
					"destination": map[string]interface{}{"type": "string"},
				},
				"required": []string{"source", "destination"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				src, err := assertPathAllowed(strArg(a, "source"), cfg)
				if err != nil {
					return ToolResult{}, err
				}
				dst, err := assertPathAllowed(strArg(a, "destination"), cfg)
				if err != nil {
					return ToolResult{}, err
				}
				if err := os.Rename(src, dst); err != nil {
					return ToolResult{}, err
				}
				return textResult("ok: movido para " + dst), nil
			},
		},
		{
			Name:        "delete_path",
			Description: "Exclui arquivo ou diretório (envia para a Lixeira por padrão; use recycle=false para exclusão permanente).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path":      map[string]interface{}{"type": "string"},
					"recursive": map[string]interface{}{"type": "boolean"},
					"recycle":   map[string]interface{}{"type": "boolean"},
				},
				"required": []string{"path"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				p, err := assertPathAllowed(strArg(a, "path"), cfg)
				if err != nil {
					return ToolResult{}, err
				}
				info, err := os.Stat(p)
				if err != nil {
					return ToolResult{}, err
				}
				if info.IsDir() && !boolArg(a, "recursive", false) {
					return ToolResult{}, errors.New("path é um diretório; informe recursive=true para excluir")
				}
				if boolArg(a, "recycle", true) {
					if err := deleteToRecycleBin(p); err != nil {
						return ToolResult{}, err
					}
					return textResult("ok: enviado para a Lixeira " + p), nil
				}
				if info.IsDir() {
					err = os.RemoveAll(p)
				} else {
					err = os.Remove(p)
				}
				if err != nil {
					return ToolResult{}, err
				}
				return textResult("ok: removido permanentemente " + p), nil
			},
		},
		{
			Name:        "get_file_info",
			Description: "Retorna metadados de arquivo ou diretório.",
			InputSchema: map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{"path": map[string]interface{}{"type": "string"}},
				"required":   []string{"path"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				p, err := assertPathAllowed(strArg(a, "path"), cfg)
				if err != nil {
					return ToolResult{}, err
				}
				st, err := os.Stat(p)
				if err != nil {
					return ToolResult{}, err
				}
				b, _ := json.Marshal(map[string]interface{}{
					"path":     p,
					"is_dir":   st.IsDir(),
					"size":     st.Size(),
					"modified": st.ModTime().Format(time.RFC3339),
				})
				return textResult(string(b)), nil
			},
		},
		{
			Name:        "search_files",
			Description: "Busca recursiva por nome/glob ou texto/regex dentro de um diretório.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path":        map[string]interface{}{"type": "string"},
					"name":        map[string]interface{}{"type": "string"},
					"glob":        map[string]interface{}{"type": "string"},
					"text":        map[string]interface{}{"type": "string"},
					"regex":       map[string]interface{}{"type": "boolean"},
					"offset":      map[string]interface{}{"type": "number"},
					"max_results": map[string]interface{}{"type": "number"},
				},
				"required": []string{"path"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				root, err := assertPathAllowed(strArg(a, "path"), cfg)
				if err != nil {
					return ToolResult{}, err
				}
				nameQ := strings.ToLower(strArg(a, "name"))
				globQ := strings.ToLower(strArg(a, "glob"))
				textQ := strArg(a, "text")
				textLower := strings.ToLower(textQ)
				useRegex := boolArg(a, "regex", false)
				var re *regexp.Regexp
				if useRegex && textQ != "" {
					re, err = regexp.Compile(textQ)
					if err != nil {
						return ToolResult{}, fmt.Errorf("regex inválida: %w", err)
					}
				}
				off := intArg(a, "offset", 0)
				if off < 0 {
					off = 0
				}
				maxR := intArg(a, "max_results", 100)
				if maxR <= 0 || maxR > 1000 {
					maxR = 100
				}
				skipDirs := map[string]bool{
					".git": true, "node_modules": true, ".venv": true, "venv": true,
					"dist": true, "target": true, ".next": true, "__pycache__": true,
				}
				var hits []string
				matched := 0
				_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
					if err != nil || len(hits) >= maxR {
						return nil
					}
					if d.IsDir() {
						if skipDirs[d.Name()] {
							return filepath.SkipDir
						}
						return nil
					}
					lowName := strings.ToLower(d.Name())
					if nameQ != "" && !strings.Contains(lowName, nameQ) {
						return nil
					}
					if globQ != "" {
						ok, _ := filepath.Match(globQ, lowName)
						if !ok {
							return nil
						}
					}
					if textQ == "" {
						if matched >= off {
							hits = append(hits, p)
						}
						matched++
						return nil
					}
					if info, err := d.Info(); err == nil && info.Size() <= 4<<20 {
						if b, err := os.ReadFile(p); err == nil {
							lines := strings.Split(string(b), "\n")
							for i, l := range lines {
								hit := false
								if re != nil {
									hit = re.MatchString(l)
								} else {
									hit = strings.Contains(strings.ToLower(l), textLower)
								}
								if hit {
									if matched >= off {
										hits = append(hits, fmt.Sprintf("%s:%d: %s", p, i+1, strings.TrimSpace(l)))
										if len(hits) >= maxR {
											break
										}
									}
									matched++
								}
							}
						}
					}
					return nil
				})
				return textResult(strings.Join(hits, "\n")), nil
			},
		},
	}

	var all []ToolDef
	all = append(all, buildExecTools(cfg, sessMgr)...)
	all = append(all, fsTools...)
	all = append(all, buildDesktopTools(cfg)...)
	all = append(all, buildSystemAndNetTools(sessMgr)...)
	return all
}
