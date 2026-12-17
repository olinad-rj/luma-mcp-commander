package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestConfigAndPathIsolation(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "work")
	_ = os.MkdirAll(work, 0755)
	cfg.AllowedDirs = []string{work}

	if _, err := assertPathAllowed(filepath.Join(work, "a.txt"), cfg); err != nil {
		t.Fatalf("deveria permitir dentro de work: %v", err)
	}
	if _, err := assertPathAllowed(filepath.Join(dir, "fora.txt"), cfg); err == nil {
		t.Fatal("deveria bloquear caminho fora de AllowedDirs")
	}
	if err := assertCommandAllowed("format c:", cfg); err == nil {
		t.Fatal("deveria bloquear comando perigoso")
	}
}

func TestMCPOAuthAndToolsEndToEnd(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AllowedDirs = []string{dir}

	srv := NewMCPServer(cfg, cfgPath, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Sem token -> 401
	resp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("esperado 401, veio %d", resp.StatusCode)
	}

	// 2. OAuth2 PKCE
	verifier := "verifier_seguro_123456"
	sum := sha256.Sum256([]byte(verifier))
	chal := base64.RawURLEncoding.EncodeToString(sum[:])

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	authURL := ts.URL + "/oauth/authorize?redirect_uri=" + url.QueryEscape("https://claude.ai/callback") +
		"&state=s1&code_challenge=" + chal + "&code_challenge_method=S256"
	ares, err := client.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	ares.Body.Close()
	if ares.StatusCode != http.StatusFound {
		t.Fatalf("esperado 302, veio %d", ares.StatusCode)
	}
	loc, _ := url.Parse(ares.Header.Get("Location"))
	code := loc.Query().Get("code")

	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}}
	tres, err := http.PostForm(ts.URL+"/oauth/token", form)
	if err != nil {
		t.Fatal(err)
	}
	var tok map[string]interface{}
	_ = json.NewDecoder(tres.Body).Decode(&tok)
	tres.Body.Close()
	if tok["access_token"] != cfg.Token {
		t.Fatalf("access_token inesperado: %v", tok["access_token"])
	}

	// 3. write_file + read_file (texto e PNG) + list_processes
	call := func(method string, params interface{}) map[string]interface{} {
		body, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		req.Header.Set("Content-Type", "application/json")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var out map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&out)
		return out
	}

	txtPath := filepath.Join(dir, "ola.txt")
	call("tools/call", map[string]interface{}{"name": "write_file", "arguments": map[string]interface{}{"path": txtPath, "content": "linha1\nlinha2"}})
	rTxt := call("tools/call", map[string]interface{}{"name": "read_file", "arguments": map[string]interface{}{"path": txtPath}})
	resBytes, _ := json.Marshal(rTxt)
	if !strings.Contains(string(resBytes), "linha2") {
		t.Fatalf("read_file texto falhou: %s", string(resBytes))
	}

	pngPath := filepath.Join(dir, "p.png")
	_ = os.WriteFile(pngPath, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, 0644)
	rImg := call("tools/call", map[string]interface{}{"name": "read_file", "arguments": map[string]interface{}{"path": pngPath}})
	imgBytes, _ := json.Marshal(rImg)
	if !strings.Contains(string(imgBytes), `"type":"image"`) {
		t.Fatalf("read_file imagem falhou: %s", string(imgBytes))
	}

	// 4. Rotação de token invalida token antigo
	oldTok := cfg.Token
	cfg.Token = randomHex(24)
	if err := saveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	rOld, err := http.Post(ts.URL+"/mcp/"+oldTok, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	rOld.Body.Close()
	if rOld.StatusCode != http.StatusNotFound {
		t.Fatalf("esperado 404 para URL antiga após rotação, veio %d", rOld.StatusCode)
	}
}

func TestV2ToolsSessionsFilesAndWin32(t *testing.T) {
	if unsafe.Sizeof(winMouseInput{}) != 40 || unsafe.Sizeof(winKeybdInput{}) != 40 {
		t.Fatalf("tamanho INPUT x64 inválido: mouse=%d key=%d", unsafe.Sizeof(winMouseInput{}), unsafe.Sizeof(winKeybdInput{}))
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AllowedDirs = []string{dir}

	srv := NewMCPServer(cfg, cfgPath, nil)
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	call := func(method string, params interface{}) map[string]interface{} {
		body, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		req.Header.Set("Content-Type", "application/json")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var out map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&out)
		return out
	}

	// 1. Verificar contagem de tools (>= 23)
	tl := call("tools/list", nil)
	toolsArr := tl["result"].(map[string]interface{})["tools"].([]interface{})
	if len(toolsArr) < 23 {
		t.Fatalf("esperado >= 23 tools, veio %d", len(toolsArr))
	}

	// 2. edit_file exige unicidade + search_files regex/glob + delete_path
	f := filepath.Join(dir, "dup.go")
	_ = os.WriteFile(f, []byte("foo\nbar\nfoo\n"), 0644)
	edErr := call("tools/call", map[string]interface{}{
		"name":      "edit_file",
		"arguments": map[string]interface{}{"path": f, "old_text": "foo", "new_text": "baz"},
	})
	if res, _ := edErr["result"].(map[string]interface{}); res["isError"] != true {
		t.Fatalf("edit_file deveria rejeitar múltiplas ocorrências sem replace_all: %v", edErr)
	}
	sr := call("tools/call", map[string]interface{}{
		"name":      "search_files",
		"arguments": map[string]interface{}{"path": dir, "glob": "*.go", "text": `^bar$`, "regex": true},
	})
	if b, _ := json.Marshal(sr); !strings.Contains(string(b), "dup.go:2: bar") {
		t.Fatalf("search_files regex/glob falhou: %s", string(b))
	}
	del := call("tools/call", map[string]interface{}{
		"name":      "delete_path",
		"arguments": map[string]interface{}{"path": f, "recycle": false},
	})
	if res, _ := del["result"].(map[string]interface{}); res["isError"] == true {
		t.Fatalf("delete_path falhou: %v", del)
	}

	// 3. run_command(background=true) + process_session(output/input/stop)
	bg := call("tools/call", map[string]interface{}{
		"name": "run_command",
		"arguments": map[string]interface{}{
			"shell":      "cmd",
			"background": true,
			"session_id": "test_sess",
			"command":    "set /p line= & call echo ECHO:%line% & ping -n 4 127.0.0.1 >nul",
		},
	})
	if res, _ := bg["result"].(map[string]interface{}); res["isError"] == true {
		t.Fatalf("run_command background falhou: %v", bg)
	}
	_ = call("tools/call", map[string]interface{}{
		"name":      "process_session",
		"arguments": map[string]interface{}{"action": "input", "session_id": "test_sess", "input": "oi_luma"},
	})
	deadline := time.Now().Add(4 * time.Second)
	gotEcho := false
	for time.Now().Before(deadline) {
		out := call("tools/call", map[string]interface{}{
			"name":      "process_session",
			"arguments": map[string]interface{}{"action": "output", "session_id": "test_sess"},
		})
		if b, _ := json.Marshal(out); strings.Contains(string(b), "ECHO:oi_luma") {
			gotEcho = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !gotEcho {
		t.Fatalf("process_session não capturou entrada/saída")
	}
	_ = call("tools/call", map[string]interface{}{
		"name":      "process_session",
		"arguments": map[string]interface{}{"action": "stop", "session_id": "test_sess"},
	})

	// 4. system_info, list_processes, dev_env, network_diag, windows_tasks
	for _, tc := range []struct {
		name string
		args map[string]interface{}
		want string
	}{
		{"system_info", map[string]interface{}{}, `"memory":`},
		{"list_processes", map[string]interface{}{"limit": 5}, "PID="},
		{"dev_env", map[string]interface{}{}, `"active_sessions":`},
		{"network_diag", map[string]interface{}{"action": "interfaces"}, `"addrs":`},
		{"windows_tasks", map[string]interface{}{"action": "startup_list"}, `[`},
	} {
		r := call("tools/call", map[string]interface{}{"name": tc.name, "arguments": tc.args})
		res := r["result"].(map[string]interface{})
		if res["isError"] == true {
			t.Fatalf("%s retornou erro: %v", tc.name, res)
		}
		txt := res["content"].([]interface{})[0].(map[string]interface{})["text"].(string)
		if !strings.Contains(txt, tc.want) {
			t.Fatalf("%s inesperado: %s", tc.name, txt)
		}
	}
}
