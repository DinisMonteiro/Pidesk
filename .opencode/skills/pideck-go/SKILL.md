# SKILL.md

## Regras

- Arquitetura: um único servidor HTTP em Go (`net/http`) que embute `web/` via `//go:embed` e expõe `/api/*`.
- Zero Python: proibido criar `.venv`, `requirements.txt`, `pip`, MSYS2 ou qualquer dependência externa de runtime.
- Zero caminhos hardcoded: nunca usar `/app/frontend`, `C:\...` ou `../frontend` fixos.
- Autenticação: `golang.org/x/crypto/bcrypt` para palavras‑passe e `github.com/golang-jwt/jwt/v5` (HS256, expiração explícita) para sessões JWT.
- Portabilidade: compilar e correr igualmente bem no Windows (PowerShell 5.1, sem usar `&&` — usa `;` ou linhas separadas) e em Docker / Raspberry Pi 3 B+ (`linux/arm/v7`, `linux/arm64`, `linux/amd64`) com `CGO_ENABLED=0`.
- Qualidade: validar sempre com `go vet ./...` e `go test ./...`.

## Estrutura completa a criar

```
PiDeck/
├── .gitignore
├── LICENSE
├── README.md
├── .env.example
├── go.mod
├── go.sum
├── Dockerfile
├── docker-compose.yml
├── .opencode/
│   └── skills/
│       └── pideck-go/
│           └── SKILL.md
├── cmd/
│   └── pideck/
│       └── main.go
├── internal/
│   ├── auth/
│   │   └── auth.go
│   ├── config/
│   │   └── config.go
│   └── system/
│       └── metrics.go
└── web/
    └── index.html
```

## Requisitos por ficheiro

1. **`.gitignore`**  
   - Ignorar binários (`pideck`, `pideck.exe`, `dist/`, `coverage.out`), segredos (`.env`, `*.local`) e ficheiros de IDE/SO (`.vscode/`, `.idea/`, `.DS_Store`, `Thumbs.db`).

2. **`LICENSE`**  
   - Licença MIT com ano 2026 e titular `PiDeck`.

3. **`README.md`**  
   - Descrição curta em PT‑PT.  
   - Comandos exatos para Windows PowerShell 5.1 (`Copy-Item .env.example .env`, `go vet ./...`, `go test ./...`, `go run ./cmd/pideck`).  
   - Comandos para Docker / Raspberry Pi 3 B+ (`docker compose up -d --build`).  
   - Secção de variáveis de ambiente e referência à licença MIT.

4. **`.env.example`**  
   - `PORT=8000`  
   - `SECRET_KEY=muda-esta-chave-secreta-em-producao`  
   - `ADMIN_USER=admin`  
   - `ADMIN_PASSWORD_HASH=` (com comentário a explicar que é um hash bcrypt)  
   - `JWT_TTL_MINUTES=60`

5. **`internal/config/config.go`**  
   - Ler `PORT`, `SECRET_KEY`, `ADMIN_USER`, `ADMIN_PASSWORD_HASH` e `JWT_TTL_MINUTES` a partir do ambiente.  
   - Fornecer defaults seguros apenas para arranque local imediato (se `ADMIN_PASSWORD_HASH` estiver vazio em dev, gerar um hash bcrypt em memória para `admin` e imprimir aviso claro no log para nunca usar em produção).

6. **`internal/auth/auth.go`**  
   - Funções para `HashPassword`, `VerifyPassword` (bcrypt), `GenerateToken` e `ValidateToken` (JWT HS256 com `exp` e `iat`).  
   - Middleware HTTP `RequireAuth` que valida `Authorization: Bearer <token>` e devolve `401` JSON se inválido ou expirado.

7. **`internal/system/metrics.go`**  
   - Recolha de métricas cross‑platform sem falhar no Windows: `hostname`, `os`, `arch`, `num_cpu`, `go_version`, `uptime_sec`, uso de memória Go/sistema e temperatura CPU (em Linux/Raspberry Pi ler `/sys/class/thermal/thermal_zone0/temp` com fallback gracioso para `null` no Windows).

8. **`cmd/pideck/main.go`**  
   - Embutir `web/*` via `//go:embed`.  
   - Rotas:  
     - `GET /api/health` → `200 OK` JSON (`{"status":"ok"}`)  
     - `POST /api/login` → valida credenciais JSON (`username`, `password`) contra `config` + `auth` e devolve `{"token":"...","expires_in":...}`  
     - `GET /api/metrics` → protegida por `RequireAuth`, devolve métricas JSON  
     - `/` → serve `web/index.html` e ficheiros estáticos embutidos.  
   - Escutar em `0.0.0.0:<PORT>`.

9. **`web/index.html`**  
   - Interface **PiDeck** completa em **PT‑PT**, **modo escuro**, responsiva e sem dependências externas obrigatórias (CSS e JS inline limpos).  
   - Ecrã de login ligado a `POST /api/login` (guarda token em `localStorage`).  
   - Painel principal ligado a `GET /api/metrics` com atualização automática a cada 5 s, cartões de CPU/Memória/Sistema/Temperatura (quando disponível), estado online/offline e botão de terminar sessão.

10. **`Dockerfile`** e **`docker-compose.yml`**:  
    - `Dockerfile` multi‑stage: `golang:1.23-alpine` com `CGO_ENABLED=0` para compilar `./cmd/pideck` e `alpine:3.20` (ou `scratch` com ca‑certificates) para correr.  
    - `docker-compose.yml`: serviço `pideck`, porta `8000:8000`, `env_file: .env`, `restart: unless-stopped`.

## Validação final

1. Executar `go mod tidy`.  
2. Executar `go vet ./...` e `go test ./...` (criar pelo menos testes unitários básicos para `internal/auth`).  
3. Testar o build local: `go build -o pideck.exe ./cmd/pideck` (remover ou manter ignorado no `.gitignore`).  
4. Apresentar resumo dos ficheiros criados e os comandos exatos para arrancar no PowerShell 5.1 e no Docker.