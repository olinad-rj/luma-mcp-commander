package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type ContentItem struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

type ToolResult struct {
	Content []ContentItem `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type ToolDef struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"inputSchema"`
	Run         func(args map[string]interface{}) (ToolResult, error)
}

type authCode struct {
	Challenge string
	Method    string
	CreatedAt time.Time
}

type MCPServer struct {
	cfg      *Config
	cfgPath  string
	sessions *SessionManager
	tools    map[string]ToolDef
	order    []string
	mu        sync.Mutex
	codes     map[string]authCode
	onLog     func(string)
	callCount atomic.Int64
}

func NewMCPServer(cfg *Config, cfgPath string, onLog func(string)) *MCPServer {
	sm := NewSessionManager()
	s := &MCPServer{
		cfg:      cfg,
		cfgPath:  cfgPath,
		sessions: sm,
		tools:    make(map[string]ToolDef),
		codes:    make(map[string]authCode),
		onLog:    onLog,
	}
	for _, t := range buildTools(cfg, cfgPath, sm) {
		s.tools[t.Name] = t
		s.order = append(s.order, t.Name)
	}
	return s
}

func (s *MCPServer) CallCount() int64 {
	return s.callCount.Load()
}

func (s *MCPServer) Close() {
	if s.sessions != nil {
		s.sessions.StopAll()
	}
}

func (s *MCPServer) log(msg string) {
	if s.onLog != nil {
		s.onLog(msg)
	}
}

func (s *MCPServer) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Mcp-Session-Id")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		path := r.URL.Path
		switch {
		case path == "/health":
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "tools": len(s.tools)})
		case path == "/.well-known/oauth-protected-resource" || strings.HasPrefix(path, "/.well-known/oauth-protected-resource/"):
			base := originOf(r)
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"resource":                 base + "/mcp",
				"authorization_servers":    []string{base},
				"bearer_methods_supported": []string{"header"},
			})
		case path == "/.well-known/oauth-authorization-server":
			base := originOf(r)
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"issuer":                                base,
				"authorization_endpoint":                base + "/oauth/authorize",
				"token_endpoint":                        base + "/oauth/token",
				"registration_endpoint":                 base + "/oauth/register",
				"response_types_supported":              []string{"code"},
				"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
				"code_challenge_methods_supported":      []string{"S256", "plain"},
				"token_endpoint_auth_methods_supported": []string{"none", "client_secret_post"},
			})
		case path == "/oauth/register" && r.Method == http.MethodPost:
			body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			var reqBody map[string]interface{}
			_ = json.Unmarshal(body, &reqBody)
			if reqBody == nil {
				reqBody = map[string]interface{}{}
			}
			writeJSON(w, http.StatusCreated, map[string]interface{}{
				"client_id":                  "mcp-client-" + randomHex(6),
				"client_id_issued_at":        time.Now().Unix(),
				"redirect_uris":              reqBody["redirect_uris"],
				"grant_types":                []string{"authorization_code", "refresh_token"},
				"response_types":             []string{"code"},
				"token_endpoint_auth_method": "none",
			})
		case path == "/oauth/authorize" && r.Method == http.MethodGet:
			q := r.URL.Query()
			redir := q.Get("redirect_uri")
			if redir == "" {
				http.Error(w, "redirect_uri ausente", http.StatusBadRequest)
				return
			}
			u, err := url.Parse(redir)
			if err != nil {
				http.Error(w, "redirect_uri inválida", http.StatusBadRequest)
				return
			}
			code := randomHex(16)
			s.mu.Lock()
			s.codes[code] = authCode{
				Challenge: q.Get("code_challenge"),
				Method:    q.Get("code_challenge_method"),
				CreatedAt: time.Now(),
			}
			s.mu.Unlock()
			uq := u.Query()
			uq.Set("code", code)
			if st := q.Get("state"); st != "" {
				uq.Set("state", st)
			}
			u.RawQuery = uq.Encode()
			http.Redirect(w, r, u.String(), http.StatusFound)
		case path == "/oauth/token" && r.Method == http.MethodPost:
			s.handleToken(w, r)
		case path == "/mcp" || path == "/mcp/"+s.cfg.Token:
			s.handleMCP(w, r, path == "/mcp/"+s.cfg.Token)
		default:
			http.NotFound(w, r)
		}
	})
}

func (s *MCPServer) handleToken(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	params := map[string]string{}
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		_ = json.Unmarshal(body, &params)
	} else {
		if vals, err := url.ParseQuery(string(body)); err == nil {
			for k, v := range vals {
				if len(v) > 0 {
					params[k] = v[0]
				}
			}
		}
	}
	code := params["code"]
	s.mu.Lock()
	entry, ok := s.codes[code]
	if ok {
		delete(s.codes, code)
	}
	s.mu.Unlock()

	if ok && entry.Challenge != "" {
		verifier := params["code_verifier"]
		if verifier == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
		if entry.Method == "S256" {
			sum := sha256.Sum256([]byte(verifier))
			calc := base64.RawURLEncoding.EncodeToString(sum[:])
			if calc != entry.Challenge {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
				return
			}
		} else if verifier != entry.Challenge {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"access_token":  s.cfg.Token,
		"token_type":    "Bearer",
		"expires_in":    86400 * 30,
		"refresh_token": s.cfg.Token,
	})
}

func (s *MCPServer) authorized(r *http.Request, urlTokenOK bool) bool {
	if urlTokenOK {
		return true
	}
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		got := strings.TrimPrefix(auth, "Bearer ")
		return subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.Token)) == 1
	}
	if qtok := r.URL.Query().Get("token"); qtok != "" {
		return subtle.ConstantTimeCompare([]byte(qtok), []byte(s.cfg.Token)) == 1
	}
	return false
}

func (s *MCPServer) handleMCP(w http.ResponseWriter, r *http.Request, urlTokenOK bool) {
	if !s.authorized(r, urlTokenOK) {
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource"`, originOf(r)))
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(": ok\n\n"))
		return
	}
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, rpcErr(nil, -32700, "erro ao ler corpo"))
		return
	}
	var req struct {
		JSONRPC string                 `json:"jsonrpc"`
		ID      interface{}            `json:"id"`
		Method  string                 `json:"method"`
		Params  map[string]interface{} `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, rpcErr(nil, -32700, "JSON inválido"))
		return
	}

	switch req.Method {
	case "initialize":
		writeJSON(w, http.StatusOK, rpcOK(req.ID, map[string]interface{}{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]interface{}{"tools": map[string]interface{}{}},
			"serverInfo":      map[string]string{"name": "luma-mcp-commander", "version": "2.0.0"},
		}))
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "ping":
		writeJSON(w, http.StatusOK, rpcOK(req.ID, map[string]interface{}{}))
	case "tools/list":
		list := make([]map[string]interface{}, 0, len(s.order))
		for _, name := range s.order {
			t := s.tools[name]
			list = append(list, map[string]interface{}{
				"name":        t.Name,
				"description": t.Description,
				"inputSchema": t.InputSchema,
			})
		}
		writeJSON(w, http.StatusOK, rpcOK(req.ID, map[string]interface{}{"tools": list}))
	case "tools/call":
		name, _ := req.Params["name"].(string)
		t, ok := s.tools[name]
		if !ok {
			writeJSON(w, http.StatusOK, rpcErr(req.ID, -32602, "Ferramenta desconhecida: "+name))
			return
		}
		args, _ := req.Params["arguments"].(map[string]interface{})
		if args == nil {
			args = map[string]interface{}{}
		}
		s.callCount.Add(1)
		res, err := t.Run(args)
		if err != nil {
			s.log("tool: " + name + " -> ERRO: " + err.Error())
			writeJSON(w, http.StatusOK, rpcOK(req.ID, ToolResult{
				Content: []ContentItem{{Type: "text", Text: "ERRO: " + err.Error()}},
				IsError: true,
			}))
			return
		}
		s.log("tool: " + name + " -> ok")
		writeJSON(w, http.StatusOK, rpcOK(req.ID, res))
	default:
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, rpcErr(req.ID, -32601, "Método não suportado: "+req.Method))
	}
}

func originOf(r *http.Request) string {
	proto := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		proto = "https"
	}
	return proto + "://" + r.Host
}

func rpcOK(id interface{}, result interface{}) map[string]interface{} {
	return map[string]interface{}{"jsonrpc": "2.0", "id": id, "result": result}
}

func rpcErr(id interface{}, code int, msg string) map[string]interface{} {
	return map[string]interface{}{"jsonrpc": "2.0", "id": id, "error": map[string]interface{}{"code": code, "message": msg}}
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
