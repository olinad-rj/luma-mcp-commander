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
