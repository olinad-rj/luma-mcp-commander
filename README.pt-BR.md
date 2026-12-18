# Luma MCP Commander

[![English](https://img.shields.io/badge/lang-English-blue.svg)](README.md)
![Plataforma](https://img.shields.io/badge/plataforma-Windows%20x64-0078D6)
![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8)

Ponte **Model Context Protocol (MCP)** leve em executável único para Windows, com **Tailscale Funnel embutido** (`tsnet`) e interface **Dark Smoked Glass** inspirada no [Luma](https://github.com/olinad-rj/luma).

Conecte **ChatGPT**, **Claude.ai** ou **Gemini** diretamente ao seu PC Windows — sem precisar de Node.js, sem instalar o app do Tailscale separado e sem janela de `cmd`.

---

## Recursos

- **Executável único (~5,6 MB com UPX / ~19,1 MB sem UPX)**: zero dependências externas em runtime; feito em Go puro (`CGO_ENABLED=0`) com Edge WebView2 e build tags `ts_omit_*` no Tailscale.
- **Tailscale Funnel embutido (`tsnet`)**: cria o próprio nó Tailscale e expõe uma URL HTTPS fixa `*.ts.net` direto de dentro do app.
- **URL do Conector pronta**: exibe o link `https://<host>.ts.net/mcp/<token>` pronto para colar no ChatGPT/Claude/Gemini, além de endpoints OAuth2 + PKCE opcionais e botão **Trocar URL** (com confirmação em 2 cliques).
- **23 Ferramentas MCP nativas**:
  - **Execução e Sessões**: `run_command` (síncrono ou `background=true` com limpeza via Job Object), `process_session` (`list`, `output`, `input`, `stop`), `kill_process`
  - **Sistema, Serviços e Rede**: `system_info` (CPU%, RAM, discos, GPU, uptime), `list_processes` (Win32 nativo), `windows_service`, `windows_tasks`, `event_logs`, `network_diag`, `dev_env`
  - **Arquivos e Documentos**: `read_file` (texto paginado, imagens no formato `image` do MCP, `.pdf`, `.docx`, `.xlsx`), `write_file`, `edit_file`, `list_directory`, `create_directory`, `move_path`, `delete_path` (Lixeira por padrão), `get_file_info`, `search_files` (regex/glob)
  - **Desktop Windows**: `take_screenshot` (tela principal, `all` monitores ou janela), `clipboard`, `windows_manage` (listar/focar/controlar/abrir/`inspect_ui`), `desktop_input` (mouse/teclado/atalhos via `SendInput`)

---

## Como usar

1. Baixe o **`Luma MCP Commander.exe`** na página de [Releases](https://github.com/olinad-rj/luma-mcp-commander/releases/latest).
2. Abra o `.exe` e clique em **Iniciar MCP**.
3. Na primeira vez, clique em **Login Tailscale** para autenticar o dispositivo na sua conta Tailscale (confirme que **Funnel** e **HTTPS** estão habilitados nas configurações da sua tailnet).
4. Copie a **URL do Conector** (`https://<host>.ts.net/mcp/<token>`) e cole no ChatGPT, Claude.ai ou Gemini como conector MCP personalizado.

> **Nota:** A sessão do Tailscale (`tsnet-state/`) e o token (`config.json`) ficam salvos localmente ao lado do `.exe`.

---

## Compilar do código-fonte

Requer **Go 1.24+** no Windows:

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1
```
