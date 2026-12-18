# Luma MCP Commander

[![PT-BR](https://img.shields.io/badge/lang-pt--BR-green.svg)](README.pt-BR.md)
![Platform](https://img.shields.io/badge/platform-Windows%20x64-0078D6)
![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8)

A lightweight, single-executable **Model Context Protocol (MCP)** bridge for Windows with **embedded Tailscale Funnel** (`tsnet`) and a **Dark Smoked Glass** native UI inspired by [Luma](https://github.com/olinad-rj/luma).

Connect **ChatGPT**, **Claude.ai**, or **Gemini** directly to your Windows PC—no external Node.js runtime, no separate Tailscale app required, and no console window.

---

## Features

- **Single `.exe` (~5.6 MB with UPX / ~19.1 MB unpacked)**: Zero external runtime dependencies; built in pure Go (`CGO_ENABLED=0`) with Edge WebView2 and Tailscale `ts_omit_*` build tags.
- **Built-in Tailscale Funnel (`tsnet`)**: Starts its own Tailscale node and exposes a fixed HTTPS `*.ts.net` endpoint directly from the app.
- **One-click Connector URL**: Generates the ready-to-paste `https://<host>.ts.net/mcp/<token>` URL, plus optional OAuth2 + PKCE endpoints and instant token rotation (*Trocar URL*).
- **23 Native MCP Tools**:
  - **Execution & Sessions**: `run_command` (sync or `background=true` with Job Object tree cleanup), `process_session` (`list`, `output`, `input`, `stop`), `kill_process`
  - **System, Services & Network**: `system_info` (CPU%, RAM, disks, GPU, uptime), `list_processes` (native Win32), `windows_service`, `windows_tasks`, `event_logs`, `network_diag`, `dev_env`
  - **Files & Docs**: `read_file` (paginated text, MCP `image` blocks, `.pdf`, `.docx`, `.xlsx`), `write_file`, `edit_file`, `list_directory`, `create_directory`, `move_path`, `delete_path` (Recycle Bin by default), `get_file_info`, `search_files` (regex/glob)
  - **Windows Desktop**: `take_screenshot` (primary, `all` monitors, or window), `clipboard`, `windows_manage` (list/focus/control/launch/`inspect_ui`), `desktop_input` (mouse/keyboard/hotkeys via `SendInput`)

---

## Quick Start

1. Download **`Luma MCP Commander.exe`** from the [Releases](https://github.com/olinad-rj/luma-mcp-commander/releases/latest) page.
2. Run the `.exe` and click **Iniciar MCP**.
3. On first run, click **Login Tailscale** to authenticate the node in your Tailscale account (ensure **Funnel** is enabled in your tailnet DNS/ACL settings).
4. Copy the **URL do Conector** (`https://<host>.ts.net/mcp/<token>`) and paste it into ChatGPT, Claude.ai, or Gemini as a custom MCP connector.

> **Note:** Your session state (`tsnet-state/`) and token (`config.json`) are stored locally next to the `.exe`.

---

## Build from Source

Requires **Go 1.24+** on Windows:

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1
```
