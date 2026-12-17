//go:build windows

package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func buildDesktopTools(cfg *Config) []ToolDef {
	return []ToolDef{
		{
			Name:        "take_screenshot",
			Description: "Captura screenshot da tela principal, de todos os monitores (monitor=all) ou de uma janela específica (hwnd/window_title) em PNG.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path":         map[string]interface{}{"type": "string"},
					"monitor":      map[string]interface{}{"type": "string", "enum": []string{"primary", "all"}},
					"window_title": map[string]interface{}{"type": "string"},
					"hwnd":         map[string]interface{}{"type": "number"},
				},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				var (
					pngBytes []byte
					w, h     int
					err      error
				)
				hwndVal := intArg(a, "hwnd", 0)
				winTitle := strArg(a, "window_title")
				if hwndVal > 0 || winTitle != "" {
					win, ferr := findWindow(hwndVal, winTitle)
					if ferr != nil {
						return ToolResult{}, ferr
					}
					pngBytes, w, h, err = captureWindowPNG(win.HWND)
				} else if strings.EqualFold(strArg(a, "monitor"), "all") {
					pngBytes, w, h, err = captureAllMonitorsPNG()
				} else {
					pngBytes, w, h, err = captureScreenPNG()
				}
				if err != nil {
					return ToolResult{}, err
				}

				savePath := ""
				if raw := strArg(a, "path"); raw != "" {
					p, err := assertPathAllowed(raw, cfg)
					if err != nil {
						return ToolResult{}, err
					}
					if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
						return ToolResult{}, err
					}
					if err := os.WriteFile(p, pngBytes, 0644); err != nil {
						return ToolResult{}, err
					}
					savePath = p
				}
				meta, _ := json.Marshal(map[string]interface{}{"width": w, "height": h, "path": savePath})
				return ToolResult{Content: []ContentItem{
					{Type: "image", Data: base64.StdEncoding.EncodeToString(pngBytes), MimeType: "image/png"},
					{Type: "text", Text: string(meta)},
				}}, nil
			},
		},
		{
			Name:        "clipboard",
			Description: "Lê (get) ou escreve (set) texto na área de transferência do Windows.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action": map[string]interface{}{"type": "string", "enum": []string{"get", "set"}},
					"text":   map[string]interface{}{"type": "string"},
				},
				"required": []string{"action"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				switch strArg(a, "action") {
				case "get":
					t, err := getClipboardText()
					if err != nil {
						return ToolResult{}, err
					}
					return textResult(t), nil
				case "set":
					t := strArg(a, "text")
					if err := setClipboardText(t); err != nil {
						return ToolResult{}, err
					}
					return textResult(fmt.Sprintf("ok: %d caracteres copiados", len(t))), nil
				default:
					return ToolResult{}, errors.New(`action deve ser "get" ou "set"`)
				}
			},
		},
		{
			Name:        "windows_manage",
			Description: "Gerencia janelas e aplicativos do Windows: list, focus, minimize, maximize, restore, close, launch ou inspect_ui (árvore UI Automation).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action":    map[string]interface{}{"type": "string", "enum": []string{"list", "focus", "minimize", "maximize", "restore", "close", "launch", "inspect_ui"}},
					"hwnd":      map[string]interface{}{"type": "number"},
					"title":     map[string]interface{}{"type": "string"},
					"target":    map[string]interface{}{"type": "string"},
					"args":      map[string]interface{}{"type": "string"},
					"max_nodes": map[string]interface{}{"type": "number"},
				},
				"required": []string{"action"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				act := strArg(a, "action")
				switch act {
				case "list":
					wins, err := listWindows()
					if err != nil {
						return ToolResult{}, err
					}
					q := strings.ToLower(strings.TrimSpace(strArg(a, "title")))
					if q != "" {
						var filtered []WindowInfo
						for _, w := range wins {
							if strings.Contains(strings.ToLower(w.Title), q) {
								filtered = append(filtered, w)
							}
						}
						wins = filtered
					}
					b, _ := json.Marshal(wins)
					return textResult(string(b)), nil
				case "launch":
					target := strArg(a, "target")
					if strings.TrimSpace(target) == "" {
						return ToolResult{}, errors.New("target obrigatório para launch")
					}
					if err := launchTarget(target, strArg(a, "args")); err != nil {
						return ToolResult{}, err
					}
					return textResult("ok: aberto " + target), nil
				case "inspect_ui":
					hwnd := uintptr(intArg(a, "hwnd", 0))
					if hwnd == 0 && strArg(a, "title") != "" {
						w, err := findWindow(0, strArg(a, "title"))
						if err != nil {
							return ToolResult{}, err
						}
						hwnd = w.HWND
					}
					out, err := inspectWindowUI(hwnd, intArg(a, "max_nodes", 80))
					if err != nil {
						return ToolResult{}, err
					}
					return textResult(out), nil
				case "focus", "minimize", "maximize", "restore", "close":
					w, err := findWindow(intArg(a, "hwnd", 0), strArg(a, "title"))
					if err != nil {
						return ToolResult{}, err
					}
					if err := controlWindow(w.HWND, act); err != nil {
						return ToolResult{}, err
					}
					return textResult(fmt.Sprintf("ok: %s em %q (hwnd=%d)", act, w.Title, w.HWND)), nil
				default:
					return ToolResult{}, errors.New("action inválida")
				}
			},
		},
		{
			Name:        "desktop_input",
			Description: "Simula mouse e teclado no Windows (click, double_click, right_click, move, scroll, type, hotkey, key).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action": map[string]interface{}{"type": "string", "enum": []string{"click", "double_click", "right_click", "move", "scroll", "type", "hotkey", "key"}},
					"x":      map[string]interface{}{"type": "number"},
					"y":      map[string]interface{}{"type": "number"},
					"delta":  map[string]interface{}{"type": "number"},
					"text":   map[string]interface{}{"type": "string"},
					"key":    map[string]interface{}{"type": "string"},
					"keys":   map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
				},
				"required": []string{"action"},
			},
			Run: func(a map[string]interface{}) (ToolResult, error) {
				act := strArg(a, "action")
				x := intArg(a, "x", 0)
				y := intArg(a, "y", 0)
				switch act {
				case "click":
					if err := sendMouseClick(x, y, "left", false); err != nil {
						return ToolResult{}, err
					}
					return textResult(fmt.Sprintf("ok: click (%d,%d)", x, y)), nil
				case "double_click":
					if err := sendMouseClick(x, y, "left", true); err != nil {
						return ToolResult{}, err
					}
					return textResult(fmt.Sprintf("ok: double_click (%d,%d)", x, y)), nil
				case "right_click":
					if err := sendMouseClick(x, y, "right", false); err != nil {
						return ToolResult{}, err
					}
					return textResult(fmt.Sprintf("ok: right_click (%d,%d)", x, y)), nil
				case "move":
					if err := sendMouseMove(x, y); err != nil {
						return ToolResult{}, err
					}
					return textResult(fmt.Sprintf("ok: move (%d,%d)", x, y)), nil
				case "scroll":
					_, hasX := a["x"]
					_, hasY := a["y"]
					delta := intArg(a, "delta", -120)
					if err := sendMouseScroll(x, y, delta, hasX && hasY); err != nil {
						return ToolResult{}, err
					}
					return textResult(fmt.Sprintf("ok: scroll delta=%d", delta)), nil
				case "type":
					t := strArg(a, "text")
					if t == "" {
						return ToolResult{}, errors.New("text vazio")
					}
					if err := sendUnicodeText(t); err != nil {
						return ToolResult{}, err
					}
					return textResult(fmt.Sprintf("ok: digitados %d caracteres", len(t))), nil
				case "key":
					k := strArg(a, "key")
					if k == "" {
						return ToolResult{}, errors.New("key vazio")
					}
					if err := sendHotkey([]string{k}); err != nil {
						return ToolResult{}, err
					}
					return textResult("ok: key " + k), nil
				case "hotkey":
					var keys []string
					if raw, ok := a["keys"].([]interface{}); ok {
						for _, item := range raw {
							if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
								keys = append(keys, strings.TrimSpace(s))
							}
						}
					} else if s := strArg(a, "keys"); s != "" {
						for _, part := range strings.Split(s, "+") {
							if p := strings.TrimSpace(part); p != "" {
								keys = append(keys, p)
							}
						}
					}
					if err := sendHotkey(keys); err != nil {
						return ToolResult{}, err
					}
					return textResult("ok: hotkey " + strings.Join(keys, "+")), nil
				default:
					return ToolResult{}, errors.New("action inválida")
				}
			},
		},
	}
}
