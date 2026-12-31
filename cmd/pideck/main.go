package main

import (
	"encoding/json"
	"log"
	"mime"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dinis/pideck/internal/auth"
	"github.com/dinis/pideck/internal/config"
	"github.com/dinis/pideck/internal/docker"
	"github.com/dinis/pideck/internal/files"
	"github.com/dinis/pideck/internal/system"
	"github.com/dinis/pideck/internal/terminal"
	"github.com/dinis/pideck/internal/tunnel"
	"github.com/dinis/pideck/web"
)

func main() {
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	cfg := config.Load()
	log.Printf("Starting PiDeck server on :%d", cfg.Port)

	tunnelMgr := tunnel.New(tunnel.DefaultConfigPath())
	tunnelMgr.SetTargetValidator(func(containerID, containerName string, port int) error {
		return docker.ValidateTunnelTarget(containerID, port, cfg.Port)
	})
	tunnelSecurity := tunnel.SecurityInfo{
		DefaultCredentials: cfg.DefaultCredentials,
		InsecureSecret:     cfg.InsecureSecret,
	}

	// Garante que o cloudflared não fica órfão quando o PiDeck termina, mantendo
	// o estado persistido para retomar os túneis no próximo arranque.
	stopSignals := make(chan os.Signal, 1)
	signal.Notify(stopSignals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stopSignals
		tunnelMgr.Shutdown()
		os.Exit(0)
	}()
	go tunnelMgr.ResumeEnabled()

	mux := http.NewServeMux()

	// Health check
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Login
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var cred struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&cred); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}

		if cred.Username != cfg.AdminUser || cred.Password == "" {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "Credenciais inválidas")
			return
		}

		if err := auth.VerifyPassword(cfg.AdminPasswordHash, cred.Password); err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "Credenciais inválidas")
			return
		}

		token, err := auth.GenerateToken(cfg.AdminUser, cfg.JWTTTLMinutes)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "internal", "Falha ao gerar token")
			return
		}

		writeJSON(w, http.StatusOK, map[string]interface{}{
			"token":      token,
			"expires_in": cfg.JWTTTLMinutes,
		})
	})

	// Metrics (protected)
	mux.Handle("GET /api/metrics", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, system.Collect())
	})))

	// Running processes (protected)
	mux.Handle("GET /api/processes", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		procs := system.Processes()
		if procs == nil {
			procs = []system.Process{}
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"processes": procs})
	})))

	// System details (protected)
	mux.Handle("GET /api/system", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := system.StaticInfo()
		info["version"] = "1.0"
		info["port"] = cfg.Port
		info["jwt_ttl_minutes"] = cfg.JWTTTLMinutes
		info["file_root"] = files.Root()
		writeJSON(w, http.StatusOK, info)
	})))

	// Docker (protected)
	mux.Handle("GET /api/docker", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, docker.Snapshot())
	})))

	mux.Handle("POST /api/docker/action", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID     string `json:"id"`
			Action string `json:"action"`
			Force  bool   `json:"force"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		var err error
		if body.Action == "remove" {
			err = docker.Remove(body.ID, body.Force)
		} else {
			err = docker.Action(body.ID, body.Action)
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, "docker_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})))

	mux.Handle("GET /api/docker/logs", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
		logs, err := docker.Logs(r.URL.Query().Get("id"), tail)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "docker_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"logs": logs})
	})))

	// Docker projects (compose / Dockerfile) (protected)
	mux.Handle("POST /api/docker/projects/inspect", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		info, err := docker.InspectProject(body.Path)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "docker_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, info)
	})))

	mux.Handle("POST /api/docker/projects/up", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		info, err := docker.UpProject(body.Path)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "docker_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, info)
	})))

	mux.Handle("POST /api/docker/projects/action", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path   string `json:"path"`
			Action string `json:"action"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		if err := docker.ProjectAction(body.Path, body.Action); err != nil {
			writeErr(w, http.StatusBadRequest, "docker_error", err.Error())
			return
		}
		info, err := docker.InspectProject(body.Path)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "docker_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, info)
	})))

	// Cloudflare Tunnel (protected)
	mux.Handle("GET /api/tunnel", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, tunnelMgr.Status(tunnelSecurity))
	})))

	mux.Handle("POST /api/tunnel/config", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body tunnel.Input
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		if err := tunnelMgr.Save(body); err != nil {
			writeErr(w, http.StatusBadRequest, "tunnel_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, tunnelMgr.Status(tunnelSecurity))
	})))

	mux.Handle("POST /api/tunnel/targets", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body tunnel.TargetInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		if err := tunnelMgr.AddTarget(body); err != nil {
			writeErr(w, http.StatusBadRequest, "tunnel_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, tunnelMgr.Status(tunnelSecurity))
	})))

	mux.Handle("POST /api/tunnel/targets/start", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body tunnel.StartInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		if err := tunnelMgr.StartTarget(body); err != nil {
			writeErr(w, http.StatusBadRequest, "tunnel_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, tunnelMgr.Status(tunnelSecurity))
	})))

	// Alias retrocompatível para iniciar um alvo.
	mux.Handle("POST /api/tunnel/start", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body tunnel.StartInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		if err := tunnelMgr.StartTarget(body); err != nil {
			writeErr(w, http.StatusBadRequest, "tunnel_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, tunnelMgr.Status(tunnelSecurity))
	})))

	mux.Handle("POST /api/tunnel/targets/stop", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		if strings.TrimSpace(body.ID) == "" {
			writeErr(w, http.StatusBadRequest, "badrequest", "Identificador do alvo vazio")
			return
		}
		if err := tunnelMgr.StopTarget(body.ID); err != nil {
			writeErr(w, http.StatusBadRequest, "tunnel_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, tunnelMgr.Status(tunnelSecurity))
	})))

	mux.Handle("POST /api/tunnel/targets/remove", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		if err := tunnelMgr.RemoveTarget(body.ID); err != nil {
			writeErr(w, http.StatusBadRequest, "tunnel_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, tunnelMgr.Status(tunnelSecurity))
	})))

	mux.Handle("POST /api/tunnel/stop", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := tunnelMgr.StopAll(); err != nil {
			writeErr(w, http.StatusBadRequest, "tunnel_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, tunnelMgr.Status(tunnelSecurity))
	})))

	// File manager (protected)
	mux.Handle("GET /api/files", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		listing, err := files.List(files.Root(), r.URL.Query().Get("path"))
		if err != nil {
			writeErr(w, http.StatusBadRequest, "files_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, listing)
	})))

	mux.Handle("GET /api/file", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content, err := files.Read(files.Root(), r.URL.Query().Get("path"))
		if err != nil {
			writeErr(w, http.StatusBadRequest, "files_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, content)
	})))

	// Local terminal (protected)
	mux.Handle("POST /api/terminal", auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Command string `json:"command"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "badrequest", "JSON inválido")
			return
		}
		cmd := strings.TrimSpace(body.Command)
		if cmd == "" {
			writeErr(w, http.StatusBadRequest, "badrequest", "Comando vazio")
			return
		}
		if len(cmd) > 4096 {
			writeErr(w, http.StatusBadRequest, "badrequest", "Comando demasiado longo")
			return
		}
		writeJSON(w, http.StatusOK, terminal.Run(cmd, 15*time.Second))
	})))

	// Static frontend (embedded)
	fsHandler := http.FileServer(http.FS(web.FS))
	mux.Handle("/", http.StripPrefix("/", fsHandler))

	addr := ":" + strconv.Itoa(cfg.Port)
	log.Printf("HTTP server listening on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, key, msg string) {
	writeJSON(w, status, map[string]string{"error": key, "message": msg})
}
