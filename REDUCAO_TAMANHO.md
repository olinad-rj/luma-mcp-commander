# Redução de Tamanho do Executável

Resumo das otimizações aplicadas em [build.ps1](build.ps1) para reduzir o tamanho do `Luma MCP Commander.exe` sem remover o Tailscale Funnel embutido (`tsnet`).

## Comparativo medido (`windows/amd64`, `CGO_ENABLED=0`)

| Etapa | Flags / Ferramenta | Tamanho | Redução |
|---|---|---|---|
| Base (`v2.0`) | `go build -ldflags="-s -w -H=windowsgui"` | 23.828.992 bytes (~22,7 MB) | — |
| Tailscale enxuto (`ts_omit_*`) | `-tags="$tsOmitTags" -trimpath -ldflags="-s -w -H=windowsgui"` | 20.166.144 bytes (~19,2 MB) | -15,4% |
| UPX 5.3.1 | `upx --best --lzma --compress-resources=0` | 5.899.264 bytes (~5,63 MB) | -75,2% |

## 1. Build tags `ts_omit_*` do `tailscale.com`

O pacote `tailscale.com/tsnet` compila por padrão recursos não utilizados pelo Luma MCP Commander (como `webclient`, `ssh`, `taildrop`, `drive`, `aws`, `kube`, `cloud`, `debug`, `logtail`, `systray`, `completion`, entre outros).

Em [build.ps1](build.ps1), esses módulos são excluídos em tempo de compilação com `-tags="ts_omit_..."`, mantendo os recursos necessários para o funcionamento do `tsnet` + Tailscale Funnel:

- `serve` e `acme` (Funnel e certificados HTTPS `*.ts.net`)
- `netstack`, `dns`, `bakedroots`, `udptransport`, `nattraversal` e `portmapper`
- `peerapiserver` (necessário para o Funnel Ingress da Tailscale encaminhar conexões HTTPS de entrada até o nó; durante os testes, omitir `ts_omit_peerapiserver` causava `EOF` no handshake TLS)

## 2. Compressão com UPX

Quando `upx` está disponível, [build.ps1](build.ps1) executa:

```powershell
upx --best --lzma --compress-resources=0 "Luma MCP Commander.exe"
```

- `--compress-resources=0` mantém o bloco `.rsrc` (ícone e manifesto) intacto para o Windows Explorer.
- Para compilar sem UPX (binário de ~19,2 MB, sem descompressão em memória na abertura e com menor risco de falso positivo no Windows Defender/SmartScreen):

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1 -NoUpx
```
