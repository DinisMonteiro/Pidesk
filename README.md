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
- `/var/run/docker.sock` — a página Docker lista, controla, consulta logs e remove contentores do anfitrião (o próprio contentor `pideck` está protegido contra remoção);
- volume `pideck-data` em `/data` + `PIDECK_DATA_DIR=/data` — guarda a configuração persistente do Cloudflare Tunnel;
- `PIDECK_CONTAINER_NAME=pideck` — identifica o contentor do próprio PiDeck para bloquear a sua remoção.

A consola fica disponível em `http://<ip-do-raspberry>:8000`.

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

## Cloudflare Tunnel

A página **Cloudflare Tunnel** (`#tunnel`) permite expor o PiDeck remotamente através do `cloudflared`, em dois modos:

- **Rápido (URL aleatório)** — inicia `cloudflared tunnel --url http://127.0.0.1:<PORT>`, cria um URL temporário `https://<nome>.trycloudflare.com` e mostra-o na interface com botão para copiar. Não precisa de conta nem domínio.
- **Domínio próprio (token)** — usa `cloudflared tunnel run` com o token do Cloudflare Tunnel (variável `TUNNEL_TOKEN`) e mostra o domínio configurado. O token e o domínio são guardados num ficheiro JSON com permissões restritas (`PIDECK_DATA_DIR/cloudflare.json`, `PIDECK_CLOUDFLARE_CONFIG` ou pasta de configuração do utilizador); o token nunca é devolvido pela API.

Controlos disponíveis: iniciar, parar, ver estado/URL ativo, alternar modo e guardar configuração. Se o PiDeck estiver com credenciais por omissão (`admin`/`admin`) ou sem `SECRET_KEY` segura, a interface mostra um aviso claro enquanto o túnel estiver ativo.

> Expor o PiDeck publicamente dá acesso ao terminal e ao socket Docker. Use credenciais fortes e defina `SECRET_KEY` antes de ativar o túnel; de preferência proteja também o acesso ao túnel com Cloudflare Access.

Endpoints: `GET /api/tunnel`, `POST /api/tunnel/config`, `POST /api/tunnel/start`, `POST /api/tunnel/stop` (todos protegidos por JWT).

No Docker, o `cloudflared` já está incluído na imagem. Localmente (Windows/Linux fora de contentor) é necessário ter `cloudflared` no `PATH`; a interface indica se o binário não for encontrado.

## Desenvolvimento local

Sem `ADMIN_PASSWORD_HASH` definido, o servidor cria uma hash temporária para o
utilizador `admin` com a palavra-passe `admin` (apenas para desenvolvimento).
Abra `http://localhost:8000` e inicie sessão.

O frontend é servido a partir de `web/` (`index.html`, `styles.css`, `app.js`),
embutido no binário Go através de `embed.FS`.

## Dados reais

O painel mostra dados reais da máquina onde o servidor corre, sem valores fictícios:

- **Painel / Métricas** (`GET /api/metrics`) – CPU total e por núcleo, RAM, swap/ficheiro de paginação, disco, rede (IP local, gateway, DNS, MAC, adaptador, débito rx/tx), IP público (best-effort), uptime e histórico em memória.
- **Processos** (`GET /api/processes`) – principais processos por memória residente.
- **Docker** (`GET /api/docker`, `GET /api/docker/logs`, `POST /api/docker/action`) – usa a CLI `docker`; lista, arranca, para, reinicia, consulta logs e remove contentores (com opção `force`), protegendo o próprio contentor do PiDeck contra remoção. Se a CLI não estiver instalada ou o daemon estiver parado, mostra o estado real em vez de dados inventados.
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
- `PIDECK_CONTAINER_NAME` – nome do contentor do próprio PiDeck (ex.: `pideck`), usado para bloquear a sua remoção  
- `PIDECK_SELF_CONTAINER_ID` / `PIDECK_SELF_CONTAINER` – override opcional para identificar o contentor do próprio PiDeck por ID/nome

## Licença

Este projeto está licenciado sob a licença MIT © 2026 PiDeck.