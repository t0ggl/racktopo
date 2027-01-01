package main

import (
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/t0ggl/racktopo/internal/demo"
	"github.com/t0ggl/racktopo/web"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func newMux(version string, assets fs.FS) http.Handler {
	data := demo.Build()
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(version + "\n"))
	})

	// map and rack read-only demo endpoints for Map & Racks
	mux.HandleFunc("GET /api/session", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"mode":          "none",
			"authenticated": true,
			"demo":          true,
		})
	})
	mux.HandleFunc("GET /api/about", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"version":           version,
			"ask_releases":      false,
			"racktopo_releases": false,
		})
	})
	mux.HandleFunc("GET /api/setup", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"done": true})
	})
	mux.HandleFunc("GET /api/topology", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, data.Topology)
	})
	mux.HandleFunc("GET /api/racks", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, data.Racks)
	})
	mux.HandleFunc("GET /api/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		dev, ok := data.Devices[id]
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "device not found"})
			return
		}
		writeJSON(w, http.StatusOK, dev)
	})
	mux.HandleFunc("GET /api/devices/{id}/ports", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		p, ok := data.Ports[id]
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "device not found"})
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
	mux.HandleFunc("GET /api/faceplates", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"devices": []any{},
			"catalog": map[string]any{"commit": "", "commit_date": "", "types": 0},
		})
	})
	mux.HandleFunc("GET /api/gear", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"gear": []any{}, "own": []any{}})
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"events": []any{}})
	})
	mux.HandleFunc("GET /api/services", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"services": []any{}})
	})
	mux.HandleFunc("GET /api/power", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"racks": []any{}, "meters": []any{}, "total": map[string]any{"watts": 0}})
	})
	mux.HandleFunc("GET /api/ipam", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"subnets":   []any{},
			"outside":   []any{},
			"conflicts": []any{},
			"vlans":     []any{},
			"switches":  []any{},
			"have":      map[string]int{"routers": 0, "dhcp": 0, "port_vlans": 0},
		})
	})
	mux.HandleFunc("GET /api/devices", func(w http.ResponseWriter, _ *http.Request) {
		list := make([]demo.Map, 0, len(data.Devices))
		for _, d := range data.Devices {
			list = append(list, d)
		}
		writeJSON(w, http.StatusOK, map[string]any{"devices": list})
	})
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
	})
	mux.HandleFunc("GET /api/alerts", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"alerts": []any{}})
	})
	mux.HandleFunc("GET /api/suggestions", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"suggestions": []any{}})
	})
	mux.HandleFunc("GET /api/media/apps", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"apps": []any{}})
	})
	mux.HandleFunc("GET /api/home/backdrop", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/incidents", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"incidents": []any{}})
	})
	mux.HandleFunc("GET /api/settings/ui", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"start_page": "map", "nav": []string{"map", "racks"}})
	})
	mux.HandleFunc("PUT /api/layout", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{})
	})
	mux.HandleFunc("GET /api/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("event: hello\ndata: {\"demo\":true}\n\n"))
		flusher.Flush()
		<-r.Context().Done()
	})

	fileServer := http.FileServerFS(assets)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" || clean == "." {
			fileServer.ServeHTTP(w, r)
			return
		}
		if _, err := fs.Stat(assets, clean); err != nil && !strings.HasPrefix(clean, "api/") {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
			return
		}
		fileServer.ServeHTTP(w, r)
	})

	return mux
}

func readVersion() string {
	data, err := os.ReadFile("/version")
	if err != nil {
		return "dev"
	}
	v := strings.TrimSpace(string(data))
	if v == "" {
		return "dev"
	}
	return v
}

func main() {
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	assets, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		log.Fatalf("load embedded web assets: %v", err)
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           newMux(readVersion(), assets),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("racktopo listening on %s (demo mode)", addr)
	log.Fatal(srv.ListenAndServe())
}
