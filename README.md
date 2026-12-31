# PiDeck

Dashboard de sysadmin leve em Go para Raspberry Pi e Windows.

## Requisitos

- Go 1.26+

## Instalação (Windows PowerShell 5.1)

```powershell
Copy-Item .env.example .env
go vet ./...
go test ./...
go run ./cmd/pideck
```

## Docker / Raspberry Pi

O `Dockerfile` é multi-arquitetura (`linux/arm/v7` para Raspberry Pi 3/Zero 2 W, `linux/arm64` para Pi 4/5 com SO de 64 bits, `linux/amd64`) e a imagem final inclui a CLI `docker` e o `cloudflared`. O `.dockerignore` impede que `.env`, binários e assets locais entrem na imagem.

### Opção A — construir na própria Raspberry Pi (recomendado)

```bash
docker compose up -d --build
```

Sem `.env`, o PiDeck arranca em modo desenvolvimento (`admin`/`admin` e `SECRET_KEY` insegura). Para uso normal, copie `.env.example` para `.env` e defina `SECRET_KEY` e `ADMIN_PASSWORD_HASH` fortes antes de arrancar.

O `docker-compose.yml` arranca o contentor com:

- `network_mode: host` e `pid: host` — métricas de CPU, RAM, rede, temperatura e processos reais do Raspberry Pi;
- `/:/host:ro` + `PIDECK_HOST_ROOT`/`PIDECK_FILE_ROOT` — o gestor de ficheiros vê o sistema de ficheiros do anfitrião (só leitura);
- `/var/run/docker.sock` — a página Docker lista, controla, consulta logs e remove contentores do anfitrião (o próprio contentor `pideck` está protegido contra remoção e não pode ser exposto pelo túnel);
- volume `pideck-data` em `/data` + `PIDECK_DATA_DIR=/data` — guarda a configuração persistente do Cloudflare Tunnel;
- `PIDECK_CONTAINER_NAME=pideck` — identifica o contentor do próprio PiDeck para bloquear a sua remoção e exposição.

A consola fica disponível em `http://<ip-do-raspberry>:8000`. Em Windows/local, use o IP da Raspberry Pi e confirme que não está a correr outro `pideck` local na mesma porta (`http://localhost:8000` aponta para o PC, não para a Raspberry Pi).

### Opção B — construir no PC e enviar para a Raspberry Pi

Com registry (multi-arquitetura):

```bash
docker buildx build --platform linux/arm/v7,linux/arm64,linux/amd64 -t <utilizador>/pideck:latest --push .
```

Na Raspberry Pi, usar a imagem publicada (`docker pull <utilizador>/pideck:latest`) e no `docker-compose.yml` trocar `build: .` por `image: <utilizador>/pideck:latest`, ou arrancar diretamente com `docker run`.

Sem registry: `docker buildx build --platform linux/arm/v7 -t pideck:latest --load .`, depois `docker save pideck:latest | gzip > pideck.tar.gz`, copiar por `scp` e correr `docker load < pideck.tar.gz` na Raspberry Pi.

### Notas

- Em contentor, o terminal executa comandos **dentro do contentor Alpine** (não no anfitrião); com `go run ./cmd/pideck` executa no próprio sistema.
- O IP público é obtido via `api.ipify.org` (requer saída para a Internet).
- Montar o socket Docker dá acesso equivalente a root ao anfitrião: use credenciais fortes e não exponha a porta 8000 diretamente à Internet.
- A deteção do contentor do próprio PiDeck usa apenas referências seguras (nome/ID do contentor, hostname, cgroup e overlay da raiz); montagens do anfitrião como `/:/host` não marcam outros contentores como `Protegido`.

## Projetos Docker a partir de pasta

Na página **Docker** (`#docker`), o painel **Projeto Docker a partir de pasta** permite gerir uma stack sem sair da interface:

- A pasta é indicada relativa à raiz do gestor de ficheiros (ex.: `opt/meu-projeto`) ou como caminho absoluto dentro dessa raiz (ex.: `/opt/meu-projeto`). Funciona com qualquer projeto Docker, não apenas com stacks conhecidas.
- **Analisar pasta** verifica se `docker` e `docker compose` estão disponíveis, deteta `compose.yaml`, `compose.yml`, `docker-compose.yml`, `docker-compose.yaml` (e o respetivo ficheiro de override), ou `Dockerfile`, e apresenta avisos/erros claros em PT-PT quando falta ferramenta ou ficheiros.
- **Arrancar projeto (up -d)** executa `docker compose up -d` (respeitando o nome do projeto definido no compose ou nos labels existentes, e incluindo ficheiros de override; num projeto apenas com `Dockerfile`, constrói a imagem e publica as portas `EXPOSE` TCP). Num contentor, os caminhos de bind montados em `/host/...` são traduzidos para os caminhos reais do anfitrião antes do `compose up`.
- As portas publicadas são detetadas e testadas por TCP (em contentores com `network_mode: host` são usadas as portas `EXPOSE`); a interface mostra links para abrir no IP local/LAN e um botão **Expor túnel** que cria e inicia o túnel num clique. Portas de base de dados comuns (MySQL 3306, PostgreSQL 5432, Redis 6379, MongoDB 27017, etc.) ficam bloqueadas por omissão.
- **Parar stack**, **Reiniciar stack** e **Remover stack (down)** atuam apenas no projeto Docker: não desligam túneis Cloudflare (a interface avisa) e `down` não apaga volumes nomeados. Um projeto que inclua o próprio contentor do PiDeck fica bloqueado.
- A última pasta analisada fica guardada no navegador para sobreviver a recargas da interface.

Endpoints protegidos: `POST /api/docker/projects/inspect`, `POST /api/docker/projects/up`, `POST /api/docker/projects/action` (`up`, `start`, `stop`, `restart`, `down`).

## Cloudflare Tunnel

A página **Cloudflare Tunnel** (`#tunnel`) permite expor qualquer contentor Docker ativo do anfitrião (web, API, painel, etc.) através do `cloudflared`, com estado e URL por contentor:

- **Seleção de contentor e porta** — escolha um contentor ativo (o próprio contentor `pideck` é excluído) e a porta local do anfitrião em `127.0.0.1:<porta>`. A interface sugere automaticamente as portas publicadas pelo contentor e **Expor contentor** cria e inicia o túnel num clique.
- **Rápido (URL temporário)** — sem domínio próprio, cada contentor exposto usa o seu próprio processo `cloudflared tunnel --url http://127.0.0.1:<porta>`, com um URL temporário `https://<nome>.trycloudflare.com` independente, aviso de que é temporário e botão para copiar. Podem existir vários contentores ativos em simultâneo; o URL muda quando o túnel é reiniciado.
- **Domínio próprio (token)** — usa `cloudflared tunnel run` com o token do Cloudflare Tunnel (`TUNNEL_TOKEN`) e mostra `https://<domínio>`. Neste modo só pode existir um contentor ativo de cada vez. Como os túneis com token são geridos remotamente pelo Cloudflare, o encaminhamento para `http://127.0.0.1:<porta>` é configurado no painel Cloudflare Zero Trust em **Public Hostname**; o PiDeck valida o alvo, associa o domínio e mostra o estado. O tipo de exposição pode ser escolhido diretamente no cartão **Expor Contentor Docker**.
- **Proteção do PiDeck e bases de dados** — nenhum túnel é criado por omissão; a validação bloqueia o contentor do próprio PiDeck, a porta do PiDeck e portas de base de dados comuns (MySQL/MariaDB 3306, PostgreSQL 5432/5433, Redis 6379, MongoDB 27017, SQL Server, Oracle, CouchDB, Cassandra, Memcached), e só permite contentores em execução.
- **Controlos separados** — parar/iniciar/reiniciar um contentor ou stack Docker não desliga o túnel (a interface avisa); parar um túnel ou todos os túneis mata apenas o(s) processo(s) `cloudflared` e não para contentores nem bases de dados. O túnel é um proxy transparente e preserva cookies/headers das aplicações (ex.: `Set-Cookie`, sessões, `X-Forwarded-*`).
- **Configuração e estado persistentes** — token, domínio, alvos, modo e estado `enabled` ficam guardados em JSON com permissões restritas (`PIDECK_DATA_DIR/cloudflare.json`, `PIDECK_CLOUDFLARE_CONFIG` ou pasta de configuração do utilizador); o token nunca é devolvido pela API e o estado da API inclui o PID de cada `cloudflared` ativo. Os túneis ativos antes de um reinício do PiDeck são retomados automaticamente no arranque seguinte; os que foram parados explicitamente não são retomados.

Controlos disponíveis: expor/remover contentor+porta, iniciar/parar/remover por contentor, parar todos os túneis (com confirmação de que os contentores continuam), copiar o URL público de cada contentor, alternar modo e guardar a configuração. Se o PiDeck estiver com credenciais por omissão (`admin`/`admin`) ou sem `SECRET_KEY` segura, a interface mostra um aviso claro enquanto existirem túneis ativos.

> Expor contentores publicamente dá acesso às aplicações e serviços desses contentores. Use credenciais fortes, defina `SECRET_KEY` e proteja os túneis com Cloudflare Access sempre que possível. O terminal e o socket Docker do PiDeck não devem ficar acessíveis publicamente.

Endpoints (todos protegidos por JWT): `GET /api/tunnel`, `POST /api/tunnel/config`, `POST /api/tunnel/targets`, `POST /api/tunnel/targets/start` (alias `POST /api/tunnel/start`), `POST /api/tunnel/targets/stop`, `POST /api/tunnel/targets/remove`, `POST /api/tunnel/stop`.

No Docker, o `cloudflared` já está incluído na imagem e o compose usa `network_mode: host`, pelo que `127.0.0.1:<porta>` alcança os serviços publicados no Raspberry Pi. Localmente (Windows/Linux fora de contentor) é necessário ter `cloudflared` no `PATH`; a interface indica se o binário não for encontrado.

## Desenvolvimento local

Sem `ADMIN_PASSWORD_HASH` definido, o servidor cria uma hash temporária para o
utilizador `admin` com a palavra-passe `admin` (apenas para desenvolvimento).
Abra `http://localhost:8000` e inicie sessão.

O frontend é servido a partir de `web/` (`index.html`, `styles.css`, `app.js`),
embutido no binário Go através de `embed.FS`.

## Aplicação no telemóvel (PWA)

O PiDeck pode ser instalado no ecrã principal do telemóvel como aplicação (PWA), sem barra do browser nem necessidade de abrir o URL manualmente:

- O manifesto (`/manifest.webmanifest`), ícones e **service worker** (`/sw.js`) são servidos pelo próprio PiDeck; o service worker faz cache apenas do app-shell e nunca guarda respostas `/api/*`.
- A instalação (e o service worker) exigem **HTTPS** ou `localhost`. Com Tailscale, ative HTTPS na tailnet:
  ```bash
  sudo tailscale serve --bg 8000
  ```
  e abra `https://<nome-da-pi>.<tailnet>.ts.net` no telemóvel.
- No Android/Chrome use o botão **Instalar app** na barra lateral (ou menu do browser → *Instalar aplicação*). No iPhone/Safari: botão **Instalar app** (mostra as instruções) ou *Partilhar → Adicionar ao Ecrã Principal*.
- Se o Chrome ficar em *Instalando…* e o ícone não aparecer: confirme em `chrome://webapks` se o PiDeck está listado (senão a instalação WebAPK falhou), procure **PiDeck** na gaveta de aplicações e, em ROMs como MIUI/HyperOS/ColorOS, autorize o Chrome em *Definições → Aplicações → Chrome → Permissões → Atalhos no ecrã principal* (ou equivalente). Como alternativa, use *Adicionar ao ecrã principal* noutro browser ou uma app WebView/atalho.
- Depois de instalada, a app abre diretamente no PiDeck com ícone próprio e ecrã completo.

## Dados reais

O painel mostra dados reais da máquina onde o servidor corre, sem valores fictícios:

- **Painel / Métricas** (`GET /api/metrics`) – CPU total e por núcleo, RAM, swap/ficheiro de paginação, disco, rede (IP local, gateway, DNS, MAC, adaptador, débito rx/tx), IP público (best-effort), uptime e histórico em memória.
- **Processos** (`GET /api/processes`) – principais processos por memória residente.
- **Docker** (`GET /api/docker`, `GET /api/docker/logs`, `POST /api/docker/action`, `/api/docker/projects/*`) – usa a CLI `docker`; lista, arranca, para, reinicia, consulta logs e remove contentores (com opção `force`), protege o próprio contentor do PiDeck contra remoção e gere projetos Docker a partir de uma pasta com `compose`/`Dockerfile`. Se a CLI não estiver instalada ou o daemon estiver parado, mostra o estado real em vez de dados inventados.
- **Terminal** (`POST /api/terminal`) – executa comandos reais no computador local (cmd.exe no Windows, sh no Linux) com timeout de 15 s.
- **Gestor de ficheiros** (`GET /api/files`, `GET /api/file`) – listagem e pré-visualização em modo lote, limitada à pasta pessoal do utilizador (ou `PIDECK_FILE_ROOT`).
- **Definições** (`GET /api/system`) – informação real do sistema, rede e servidor.

> O terminal executa comandos com os privilégios do processo do servidor. Proteja as credenciais e não exponha o PiDeck diretamente à Internet.

## Variáveis de ambiente

- `PORT` – porta onde o servidor escuta (default 8000)  
- `SECRET_KEY` – chave secreta para assinar JWT (substitua em produção)  
- `ADMIN_USER` – usuário admin (default `admin`)  
- `ADMIN_PASSWORD_HASH` – hash bcrypt do password do admin (gerar se vazio em dev)  
- `JWT_TTL_MINUTES` – tempo de validade do token em minutos (default 60)  
- `PIDECK_FILE_ROOT` – raiz do gestor de ficheiros (default: pasta pessoal do utilizador)  
- `PIDECK_HOST_ROOT` – pasta onde o sistema de ficheiros do anfitrião está montado dentro de um contentor (ex.: `/host`); usado para ler `os-release`, DNS e disco reais  
- `PIDECK_DATA_DIR` – diretório de dados persistentes (ex.: `/data` no Docker); guarda `cloudflare.json`  
- `PIDECK_CLOUDFLARE_CONFIG` – caminho explícito do ficheiro de configuração do Cloudflare Tunnel  
- `PIDECK_CLOUDFLARE_MODE` – modo inicial do túnel (`quick` ou `token`) se não existir configuração guardada  
- `CLOUDFLARE_TUNNEL_TOKEN` / `TUNNEL_TOKEN` – token do Cloudflare Tunnel (alternativa à configuração pela UI)  
- `CLOUDFLARE_TUNNEL_DOMAIN` – domínio público do túnel (alternativa à configuração pela UI)  
- `PIDECK_CONTAINER_NAME` – nome do contentor do próprio PiDeck (ex.: `pideck`), usado para bloquear a sua remoção e exposição pelo túnel  
- `PIDECK_SELF_CONTAINER_ID` / `PIDECK_SELF_CONTAINER` – override opcional para identificar o contentor do próprio PiDeck por ID/nome

## Licença

Este projeto está licenciado sob a licença MIT © 2026 PiDeck.