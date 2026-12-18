# Luma MCP Commander — redesign final (para colar no Gemini)

## Prompt para o Gemini

Você é um designer/dev de UI. Recrie a interface abaixo exatamente como especificada, em HTML + CSS + JS puro (um único arquivo, sem frameworks). É a janela de um app desktop (WebView2, Windows) de 420 x 600 px, tema escuro, cantos arredondados, sem barra de título nativa (a barra é desenhada no HTML). Todo o texto da interface é em português do Brasil. Estilo: cores foscas e planas. Proibido usar degradês, sombras, brilhos (glow) ou blur. Use exatamente as cores, medidas e estados desta especificação. Devolva apenas o arquivo HTML completo.

## 1. Paleta (fosca, sem brilho)

### Base
| Token | Hex | Uso |
|---|---|---|
| `--bg` | `#0E1116` | Fundo da janela, inputs e caixa de log |
| `--card` | `#151A21` | Cartões |
| `--card-2` | `#1B222B` | Botões secundários, botões quadrados, etiqueta "sistema" |
| `--border` | `#242B35` | Borda de janela, cartões, inputs, chips |
| `--border-2` | `#2E3744` | Borda de botões |

### Texto
| Token | Hex | Uso |
|---|---|---|
| `--text` | `#E8EBF0` | Texto principal |
| `--text-2` | `#AEB6C2` | Texto do log, ícones de ação |
| `--muted` | `#7C8696` | Rótulos, legendas, ícones inativos |
| `--faint` | `#566070` | Horários do log |
| `--faint-2` | `#5C6675` | `https://` apagado na URL |

### Azul (ação e destaque)
| Token | Hex | Uso |
|---|---|---|
| `--blue` | `#3F6FA8` | Botão primário "Copiar", selinho do logo |
| `--blue-text` | `#7FA9DB` | Filtro ativo, etiqueta "tool" |
| `--blue-icon` | `#6C9BD1` | Ícone de link no título "URL do conector" |
| `--blue-bg` | `#1C2A3B` | Fundo do filtro ativo e da etiqueta "tool" |
| `--blue-border` | `#2F4863` | Borda do filtro ativo |
| `--on-blue` | `#F2F6FB` | Texto sobre o azul |

### Verde (status online)
| Token | Hex | Uso |
|---|---|---|
| `--green-tile` | `#2B7A5B` | Bloco do ícone no cartão de status |
| `--green-card` | `#14211C` | Fundo do cartão de status online |
| `--green-border` | `#244036` | Borda e divisor do cartão de status |
| `--green-text` | `#8FA89D` | Domínio e rótulos do cartão de status |
| `--green-tag` | `#6FB596` | Texto da etiqueta "online" |
| `--green-tag-bg` | `#16261F` | Fundo da etiqueta "online" |
| `--on-green` | `#E8F3EE` | Ícone sobre o bloco verde |

### Vermelho e âmbar
| Token | Hex | Uso |
|---|---|---|
| `--red-bg` | `#2A1B1E` | Fundo do botão "Parar" |
| `--red-border` | `#4A2A2F` | Borda do botão "Parar" |
| `--red-text` | `#E08A8E` | Texto do botão "Parar" e linhas de erro |
| `--amber` | `#C99A4E` | "Gerar nova URL" e confirmação |

Fundo da página de demonstração (fora da janela): `#05070A`.

## 2. Tipografia

- Interface: `"Inter", "Segoe UI", system-ui, sans-serif`, 13 px base, pesos 400 e 500 apenas.
- Monoespaçada (URLs, token, log): `"Cascadia Code", "Consolas", monospace`.
- Tamanhos: título da janela 13 px/500; "Servidor online" 15 px/500; títulos de cartão 12.5 px/500; números das métricas 14 px/500; rótulos 10.5 a 11 px; botões 12.5 px (primário 500); URL 11.5 px mono; log 11 px mono; etiquetas do log 9.5 px.
- Sem seleção de texto na interface, exceto inputs e log.

## 3. Medidas e espaçamento

- Janela: 420 x 600, borda 1 px `--border`, raio 16 px, `overflow:hidden`.
- Barra de título: padding `12px 12px 6px 18px`.
- Corpo: padding `6px 14px 16px`, coluna, gap 10 px entre cartões.
- Cartões: raio 14 px, padding 14 px, borda 1 px.
- Inputs: raio 10 px, padding `9px 11px` (os de Avançado `6px 10px`).
- Botões: raio 10 px, padding `7px 12px`, ícone 14 px, gap 6 px.
- Botões quadrados de ícone: 31 x 31 px, raio 9 px. Botões de janela e de ação do log: 26 x 26 px, raio 6 px.
- Bloco do ícone de status: 44 x 44 px, raio 12 px, ícone 22 px.
- Selinho do logo: 22 x 22 px, raio 6 px, ícone 13 px.
- Chips de filtro: raio 99 px, padding `3px 10px`. Etiquetas do log: raio 5 px, altura 16 px, padding `0 6px`.

## 4. Estrutura e posicionamento (de cima para baixo)

1. **Barra de título** (arrastável)
   - Esquerda: selinho azul com ícone sparkles, "Luma MCP Commander", "v2.0" apagado.
   - Direita: botões minimizar e fechar; fechar fica vermelho `#DC4444` no hover, ícone branco.
2. **Cartão de status** (fundo `--green-card`, borda `--green-border`)
   - Linha 1 (gap 13 px, centralizada na vertical): bloco verde 44 px com ícone de plug; texto (flex 1): "Servidor online" 15 px e abaixo o domínio em `--green-text` 12 px, uma linha com reticências; à direita o botão "Parar" com ícone de stop.
   - Linha 2: grade de 3 colunas, margem superior 13 px, padding superior 11 px, divisor 1 px `--green-border`. Cada coluna: rótulo 10.5 px `--green-text` e número 14 px/500. Colunas: "Tools", "Chamadas", "Ativo há".
   - "Login Tailscale" só aparece no estado "Login pendente", como faixa âmbar abaixo da linha 1.
3. **Cartão de conexão**
   - Cabeçalho: ícone de link azul + "URL do conector" à esquerda; "ChatGPT · Claude · Gemini" em `--muted` 11 px à direita.
   - Linha: input readonly (`https://` em `--faint-2`, resto em `--text`, reticências no fim) + botão primário azul "Copiar" com ícone.
   - Legenda com cadeado, 11.5 px `--muted`: "Contém o token. Não compartilhe."
   - Divisor 1 px, margem superior 13 px, padding superior 11 px.
   - Linha "Opções avançadas" (chevron + texto, `--muted`) à esquerda; "Gerar nova URL" (ícone refresh, `--amber`) à direita. Clicar vira "Confirmar?" por 3,5 s.
   - Ao expandir: duas linhas compactas (gap 8 px, margem superior 9 px): rótulo de 50 px (`OAuth2`, `Bearer`) + input mono 11 px + botões quadrados. OAuth2: copiar. Bearer: valor mascarado, mostrar/ocultar e copiar.
4. **Cartão de atividade** (ocupa o resto da altura)
   - Cabeçalho: "Atividade" 12.5 px/500 à esquerda; três botões de ícone à direita: copiar log, limpar, expandir.
   - Filtros em chips: "Tudo" (ativo, azul), "Tools", "Erros".
   - Caixa de log: fundo `--bg`, borda `--border`, raio 10 px, padding vertical 6 px, scroll vertical com barra de 7 px (`rgba(255,255,255,.14)`), rolagem automática para o fim.
   - Cada linha (padding `3px 11px`, gap 9 px): horário em `--faint`, etiqueta e mensagem. Etiquetas: "sistema" (`--card-2` / `--muted`), "online" (`--green-tag-bg` / `--green-tag`), "tool" (`--blue-bg` / `--blue-text`), "erro" (`--red-bg` / `--red-text`).

## 5. Estados

| Estado | Bloco do ícone | Cartão de status | Texto | Botão |
|---|---|---|---|---|
| Parado | `#3A4350`, ícone `--muted` | `--card` com borda `--border` | "Servidor parado" | Iniciar (azul) |
| Conectando | `--amber` fosco `#8A6A30` | `--card` | "Conectando…" | Parar |
| Login pendente | `#8A6A30` | `--card` + faixa âmbar | "Login pendente" | Parar |
| Online | `--green-tile` | `--green-card` | "Servidor online" | Parar |
| Erro | `#8F3A3F` | `--card` | "Erro" | Iniciar (azul) |

Transições: 150 ms em fundo e borda, sem animação de brilho. Foco de input: borda `#3F6FA8`. Botão "Copiar" vira "Copiado" por 1,2 s.

## 6. Código completo

```html
<!doctype html>
<html lang="pt-BR">
<head>
<meta charset="utf-8">
<title>Luma MCP Commander</title>
<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/@tabler/icons-webfont@latest/dist/tabler-icons.min.css">
<style>
:root{
  --bg:#0E1116;--card:#151A21;--card-2:#1B222B;--border:#242B35;--border-2:#2E3744;
  --text:#E8EBF0;--text-2:#AEB6C2;--muted:#7C8696;--faint:#566070;--faint-2:#5C6675;
  --blue:#3F6FA8;--blue-text:#7FA9DB;--blue-icon:#6C9BD1;--blue-bg:#1C2A3B;--blue-border:#2F4863;--on-blue:#F2F6FB;
  --green-tile:#2B7A5B;--green-card:#14211C;--green-border:#244036;--green-text:#8FA89D;
  --green-tag:#6FB596;--green-tag-bg:#16261F;--on-green:#E8F3EE;
  --red-bg:#2A1B1E;--red-border:#4A2A2F;--red-text:#E08A8E;--amber:#C99A4E;
  --mono:"Cascadia Code","Consolas",monospace;
}
*{box-sizing:border-box;user-select:none}
html,body{margin:0;height:100%;background:#05070A;display:grid;place-items:center;
  font-family:"Inter","Segoe UI",system-ui,sans-serif;font-size:13px;color:var(--text)}
.app{width:420px;height:600px;background:var(--bg);border:1px solid var(--border);border-radius:16px;
  display:flex;flex-direction:column;overflow:hidden}
.tb{padding:12px 12px 6px 18px;display:flex;align-items:center;justify-content:space-between;flex:none}
.logo{display:flex;align-items:center;gap:9px;font-weight:500}
.mark{width:22px;height:22px;border-radius:6px;background:var(--blue);color:var(--on-blue);display:grid;place-items:center;font-size:13px}
.logo .v{font-size:11px;color:var(--muted);font-weight:400}
.wb{display:flex;gap:2px}
.ib{width:26px;height:26px;border:0;border-radius:6px;background:transparent;color:var(--muted);
  font-size:15px;display:grid;place-items:center;cursor:pointer;padding:0;transition:background .15s}
.ib:hover{background:var(--card-2);color:var(--text)}
.ib.close:hover{background:#DC4444;color:#fff}
.body{flex:1;min-height:0;padding:6px 14px 16px;display:flex;flex-direction:column;gap:10px}
.card{background:var(--card);border:1px solid var(--border);border-radius:14px;padding:14px;transition:background .15s,border-color .15s}

.hrow{display:flex;align-items:center;gap:13px}
.tile{width:44px;height:44px;flex:none;border-radius:12px;background:#3A4350;color:var(--muted);display:grid;place-items:center;font-size:22px;transition:background .15s}
.hero .t{flex:1;min-width:0}
.hero .a{font-size:15px;font-weight:500}
.hero .b{font-size:12px;color:var(--muted);margin-top:2px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.stats{display:none;grid-template-columns:repeat(3,1fr);margin-top:13px;padding-top:11px;border-top:1px solid var(--green-border)}
.stats div{display:flex;flex-direction:column;gap:1px}
.stats span{font-size:10.5px;color:var(--green-text)}
.stats b{font-weight:500;font-size:14px}
[data-state=online] .hero{background:var(--green-card);border-color:var(--green-border)}
[data-state=online] .tile{background:var(--green-tile);color:var(--on-green)}
[data-state=online] .hero .b{color:var(--green-text)}
[data-state=online] .stats{display:grid}
[data-state=starting] .tile,[data-state=auth] .tile{background:#8A6A30;color:#FBF3E3}
[data-state=error] .tile{background:#8F3A3F;color:#FBEAEA}

.btn{border:1px solid var(--border-2);background:var(--card-2);color:var(--text);border-radius:10px;
  padding:7px 12px;font:inherit;font-size:12.5px;display:inline-flex;align-items:center;gap:6px;cursor:pointer;
  transition:background .15s,border-color .15s}
.btn:hover{background:#252E3A}
.btn.p{background:var(--blue);border-color:var(--blue);color:var(--on-blue);font-weight:500}
.btn.p:hover{background:#4A7DBA;border-color:#4A7DBA}
.btn.d{background:var(--red-bg);border-color:var(--red-border);color:var(--red-text)}
.btn.d:hover{background:#34222A}

.lbl{display:flex;justify-content:space-between;align-items:center;margin-bottom:9px}
.lbl .m{font-weight:500;font-size:12.5px;display:flex;align-items:center;gap:7px}
.lbl .m i{color:var(--blue-icon);font-size:15px}
.lbl .s{font-size:11px;color:var(--muted)}
.row{display:flex;gap:6px}
.in{flex:1;min-width:0;background:var(--bg);border:1px solid var(--border);border-radius:10px;padding:9px 11px;
  font:11.5px var(--mono);color:var(--text);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;user-select:text;outline:none}
.in:focus{border-color:var(--blue)}
.in em{font-style:normal;color:var(--faint-2)}
.help{font-size:11.5px;color:var(--muted);margin-top:9px;display:flex;align-items:center;gap:6px}
.adv{margin-top:13px;padding-top:11px;border-top:1px solid var(--border)}
.advh{display:flex;justify-content:space-between;align-items:center;font-size:12px;color:var(--muted)}
.advh button{background:none;border:0;font:inherit;color:inherit;display:flex;align-items:center;gap:6px;cursor:pointer;padding:0}
.advh .rot{color:var(--amber)}
.advb{display:none}.adv.open .advb{display:block}
.mini{display:flex;align-items:center;gap:8px;margin-top:9px}
.mini .k{width:50px;flex:none;font-size:11px;color:var(--muted)}
.mini .in{padding:6px 10px;font-size:11px}
.sq{width:31px;height:31px;flex:none;border:1px solid var(--border-2);border-radius:9px;background:var(--card-2);
  color:var(--text-2);display:grid;place-items:center;font-size:14px;cursor:pointer;padding:0}
.sq:hover{background:#252E3A}

.act{flex:1;min-height:0;display:flex;flex-direction:column}
.logh{display:flex;align-items:center;justify-content:space-between;margin-bottom:10px}
.logh b{font-weight:500;font-size:12.5px}
.seg{display:flex;gap:6px;margin-bottom:9px}
.f{font:inherit;font-size:11px;padding:3px 10px;border-radius:99px;border:1px solid var(--border);background:none;color:var(--muted);cursor:pointer}
.f.on{background:var(--blue-bg);border-color:var(--blue-border);color:var(--blue-text)}
.log{flex:1;min-height:0;background:var(--bg);border:1px solid var(--border);border-radius:10px;padding:6px 0;
  font:11px/1.5 var(--mono);color:var(--text-2);overflow-y:auto;user-select:text;cursor:text}
.log::-webkit-scrollbar{width:7px}
.log::-webkit-scrollbar-thumb{background:rgba(255,255,255,.14);border-radius:99px}
.ln{display:flex;gap:9px;align-items:center;padding:3px 11px}
.ln i{font-style:normal;color:var(--faint);flex:none}
.tag{font:9.5px/16px "Inter","Segoe UI",sans-serif;padding:0 6px;border-radius:5px;flex:none}
.sy{background:var(--card-2);color:var(--muted)}
.ok{background:var(--green-tag-bg);color:var(--green-tag)}
.tg{background:var(--blue-bg);color:var(--blue-text)}
.er{background:var(--red-bg);color:var(--red-text)}
</style>
</head>
<body>
<div class="app" id="app" data-state="online">
  <div class="tb">
    <div class="logo"><span class="mark"><i class="ti ti-sparkles"></i></span>Luma MCP Commander<span class="v">v2.0</span></div>
    <div class="wb">
      <button class="ib" title="Minimizar"><i class="ti ti-minus"></i></button>
      <button class="ib close" title="Fechar"><i class="ti ti-x"></i></button>
    </div>
  </div>

  <div class="body">
    <div class="card hero">
      <div class="hrow">
        <div class="tile"><i class="ti ti-plug-connected"></i></div>
        <div class="t">
          <div class="a" id="stTxt">Servidor online</div>
          <div class="b">luma-mcp.tail8ad265.ts.net</div>
        </div>
        <button class="btn d" id="toggle"><i class="ti ti-player-stop"></i><span>Parar</span></button>
      </div>
      <div class="stats">
        <div><span>Tools</span><b>38</b></div>
        <div><span>Chamadas</span><b id="calls">2</b></div>
        <div><span>Ativo há</span><b id="up">0 min</b></div>
      </div>
    </div>

    <div class="card">
      <div class="lbl"><span class="m"><i class="ti ti-link"></i>URL do conector</span><span class="s">ChatGPT · Claude · Gemini</span></div>
      <div class="row">
        <input class="in" id="uTok" readonly value="https://luma-mcp.tail8ad265.ts.net/mcp/e8f3a1c2d4b5">
        <button class="btn p" data-copy="uTok"><i class="ti ti-copy"></i><span>Copiar</span></button>
      </div>
      <div class="help"><i class="ti ti-lock"></i>Contém o token. Não compartilhe.</div>
      <div class="adv" id="adv">
        <div class="advh">
          <button id="advBtn"><i class="ti ti-chevron-down"></i>Opções avançadas</button>
          <button class="rot" id="rot"><i class="ti ti-refresh"></i><span>Gerar nova URL</span></button>
        </div>
        <div class="advb">
          <div class="mini"><span class="k">OAuth2</span>
            <input class="in" id="uOauth" readonly value="https://luma-mcp.tail8ad265.ts.net/mcp">
            <button class="sq" data-copy="uOauth" title="Copiar"><i class="ti ti-copy"></i></button></div>
          <div class="mini"><span class="k">Bearer</span>
            <input class="in" id="bTok" readonly type="password" value="ee984379795610614dc4ca38e2df7c4baf8e4894">
            <button class="sq" id="eye" title="Mostrar"><i class="ti ti-eye"></i></button>
            <button class="sq" data-copy="bTok" title="Copiar"><i class="ti ti-copy"></i></button></div>
        </div>
      </div>
    </div>

    <div class="card act">
      <div class="logh">
        <b>Atividade</b>
        <div class="wb">
          <button class="ib" id="cpLog" title="Copiar log"><i class="ti ti-copy"></i></button>
          <button class="ib" id="clLog" title="Limpar"><i class="ti ti-trash"></i></button>
          <button class="ib" title="Expandir"><i class="ti ti-arrows-maximize"></i></button>
        </div>
      </div>
      <div class="seg">
        <button class="f on" data-f="all">Tudo</button>
        <button class="f" data-f="tg">Tools</button>
        <button class="f" data-f="er">Erros</button>
      </div>
      <div class="log" id="log"></div>
    </div>
  </div>
</div>

<script>
const $=s=>document.querySelector(s), app=$('#app'), log=$('#log');
const tagName={sy:'sistema',ok:'online',tg:'tool',er:'erro'};
const lines=[
 ['14:02:11','sy','Nó Tailscale iniciado'],
 ['14:02:14','sy','Funnel HTTPS ativo'],
 ['14:02:15','ok','MCP pronto'],
 ['14:03:40','tg','system_info'],
 ['14:04:02','tg','list_files'],
];
let filter='all';
function render(){
  log.innerHTML='';
  lines.filter(l=>filter==='all'||l[1]===filter).forEach(l=>{
    const d=document.createElement('div');d.className='ln';
    const t=document.createElement('i');t.textContent=l[0];
    const g=document.createElement('span');g.className='tag '+l[1];g.textContent=tagName[l[1]];
    d.append(t,g,l[2]);log.append(d)});
  log.scrollTop=log.scrollHeight;
}
document.querySelectorAll('.f').forEach(b=>b.onclick=()=>{
  document.querySelectorAll('.f').forEach(x=>x.classList.remove('on'));
  b.classList.add('on');filter=b.dataset.f;render()});
$('#clLog').onclick=()=>{lines.length=0;render()};
$('#cpLog').onclick=()=>navigator.clipboard.writeText(lines.map(l=>`[${l[0]}] ${l[2]}`).join('\n'));

document.querySelectorAll('[data-copy]').forEach(b=>b.onclick=()=>{
  navigator.clipboard.writeText(document.getElementById(b.dataset.copy).value);
  const s=b.querySelector('span');if(s){const o=s.textContent;s.textContent='Copiado';setTimeout(()=>s.textContent=o,1200)}});
$('#advBtn').onclick=()=>$('#adv').classList.toggle('open');
$('#eye').onclick=()=>{const i=$('#bTok');i.type=i.type==='password'?'text':'password'};

let rt;$('#rot').onclick=function(){
  const s=this.querySelector('span');
  if(s.textContent!=='Confirmar?'){s.textContent='Confirmar?';rt=setTimeout(()=>s.textContent='Gerar nova URL',3500)}
  else{clearTimeout(rt);s.textContent='Gerar nova URL'}};

const labels={stopped:'Servidor parado',starting:'Conectando…',auth:'Login pendente',online:'Servidor online',error:'Erro'};
function setState(s){app.dataset.state=s;$('#stTxt').textContent=labels[s];
  const on=(s==='online'||s==='starting'||s==='auth');
  $('#toggle').className='btn '+(on?'d':'p');
  $('#toggle').innerHTML=on?'<i class="ti ti-player-stop"></i><span>Parar</span>':'<i class="ti ti-player-play"></i><span>Iniciar</span>'}
$('#toggle').onclick=()=>setState(app.dataset.state==='online'?'stopped':'online');

let min=0;setInterval(()=>{if(app.dataset.state==='online')$('#up').textContent=(++min)+' min'},60000);
render();
</script>
</body>
</html>
```
