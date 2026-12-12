package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"convertarr/internal/controller"
	"convertarr/internal/database"
	"convertarr/internal/discovery"
	"convertarr/internal/scanner"
	"convertarr/internal/updater"
	"convertarr/internal/version"
)

type controllerFileConfig struct {
	Listen          string `json:"listen"`
	DB              string `json:"db"`
	APIKey          string `json:"api_key"`
	UIPassword      string `json:"ui_password"`
	ScanInterval    string `json:"scan_interval"`
	DiscoveryPort   *int   `json:"discovery_port"`
	NodeBinariesDir string `json:"node_binaries_dir"`
	NoBrowser       *bool  `json:"no_browser"`
}

func main() {
	restarted := os.Getenv("CONVERTARR_RESTARTED") == "1"
	_ = os.Unsetenv("CONVERTARR_RESTARTED")
	updater.CleanupOldBinary()
	exeDir := executableDir()
	defaultDB := filepath.Join(exeDir, "data", "convertarr.db")

	configFlag := flag.String("config", envOrDefault("CONVERTARR_CONFIG", ""), "Optional controller.json config path")
	listenFlag := flag.String("listen", ":8090", "HTTP listen address")
	dbFlag := flag.String("db", defaultDB, "SQLite database path")
	apiKeyFlag := flag.String("api-key", "", "Shared cluster secret for worker nodes (auto-generated if omitted)")
	uiPassFlag := flag.String("ui-password", "", "Optional password protecting the Web UI")
	scanFlag := flag.Duration("scan-interval", 5*time.Minute, "Periodic library scan interval (0 to disable)")
	discPortFlag := flag.Int("discovery-port", discovery.DefaultUDPPort, "UDP LAN discovery port (0 to disable)")
	binDirFlag := flag.String("node-binaries-dir", "", "Directory containing pre-built node binaries for 1-click download")
	noBrowserFlag := flag.Bool("no-browser", false, "Disable opening Web UI automatically in browser")
	flag.Parse()

	visited := map[string]bool{}
	flag.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	fileCfg := loadControllerConfig(*configFlag, exeDir)

	listenAddr := resolveStr(visited["listen"], *listenFlag, os.Getenv("CONVERTARR_LISTEN"), fileCfg.Listen, ":8090")
	dbPath := resolveStr(visited["db"], *dbFlag, os.Getenv("CONVERTARR_DB"), fileCfg.DB, defaultDB)
	apiKey := resolveStr(visited["api-key"], *apiKeyFlag, os.Getenv("CONVERTARR_API_KEY"), fileCfg.APIKey, "")
	uiPassword := resolveStr(visited["ui-password"], *uiPassFlag, os.Getenv("CONVERTARR_UI_PASSWORD"), fileCfg.UIPassword, "")
	binariesDir := resolveStr(visited["node-binaries-dir"], *binDirFlag, os.Getenv("CONVERTARR_NODE_BINARIES_DIR"), fileCfg.NodeBinariesDir, "")

	scanInterval := *scanFlag
	if !visited["scan-interval"] {
		if raw := envOrDefault("CONVERTARR_SCAN_INTERVAL", fileCfg.ScanInterval); raw != "" {
			if d, err := time.ParseDuration(raw); err == nil {
				scanInterval = d
			}
		}
	}

	discoveryPort := *discPortFlag
	if !visited["discovery-port"] {
		if raw := os.Getenv("CONVERTARR_DISCOVERY_PORT"); raw != "" {
			if p, err := strconv.Atoi(raw); err == nil {
				discoveryPort = p
			}
		} else if fileCfg.DiscoveryPort != nil {
			discoveryPort = *fileCfg.DiscoveryPort
		}
	}

	noBrowser := *noBrowserFlag
	if !visited["no-browser"] {
		if v := os.Getenv("CONVERTARR_NO_BROWSER"); v == "1" || v == "true" {
			noBrowser = true
		} else if fileCfg.NoBrowser != nil {
			noBrowser = *fileCfg.NoBrowser
		}
	}

	if restarted {
		noBrowser = true
	}

	db, err := database.Open(dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer db.Close()

	repo := database.NewRepository(db)

	if apiKey == "" {
		var generated bool
		apiKey, generated, err = repo.GetOrCreateAPIKey()
		if err != nil {
			log.Fatalf("get/create api key: %v", err)
		}
		if generated {
			log.Printf("[controller] generated new cluster API key: %s", apiKey)
		} else {
			log.Printf("[controller] loaded cluster API key from database: %s", apiKey)
		}
	} else {
		_ = repo.SetSetting("api_key", apiKey)
		log.Printf("[controller] using configured cluster API key")
	}

	httpPort := parseHTTPPort(listenAddr)
	lanURL := fmt.Sprintf("http://%s:%d", discovery.DetectLANIP(), httpPort)

	hub := controller.NewHub(repo)
	sc := scanner.NewScanner(repo, hub)
	srv := controller.NewServer(repo, hub, sc, apiKey, uiPassword)
	srv.SetOnboardingOptions(lanURL, discoveryPort, binariesDir)

	githubRepo := envOrDefault("CONVERTARR_GITHUB_REPO", "goudadaa/Convertarr")
	updMgr := controller.NewUpdateManager(repo, hub, githubRepo, binariesDir)
	srv.SetUpdateManager(updMgr)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go srv.StartLeaseReaper(ctx)
	go updMgr.RunPeriodicCheck(ctx)
	discDone := make(chan struct{})
	if discoveryPort > 0 && httpPort > 0 {
		go func() {
			defer close(discDone)
			log.Printf("[discovery] UDP LAN auto-discovery listening on :%d (advertising %s)", discoveryPort, lanURL)
			if err := discovery.ServeResponder(ctx, discoveryPort, httpPort); err != nil {
				log.Printf("[discovery] responder stopped: %v", err)
			}
		}()
	} else {
		close(discDone)
	}
	if scanInterval > 0 {
		go func() {
			sc.ScanAll(ctx)
			sc.RunPeriodic(ctx, scanInterval)
		}()
	}

	ln, err := listenWithRetry(listenAddr, 5*time.Second)
	if err != nil {
		log.Fatalf("listen %s: %v", listenAddr, err)
	}

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	var restartMu sync.Mutex
	var restartExePath string
	updMgr.SetRestartHook(func(exePath string) {
		restartMu.Lock()
		restartExePath = exePath
		restartMu.Unlock()
		stop()
	})

	go func() {
		log.Printf("[controller] version=%s listening on %s | LAN URL: %s | UI auth: %v", version.Version, listenAddr, lanURL, uiPassword != "")
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server error: %v", err)
		}
	}()

	if !noBrowser && httpPort > 0 {
		go func() {
			time.Sleep(350 * time.Millisecond)
			openBrowser(fmt.Sprintf("http://localhost:%d", httpPort))
		}()
	}

	<-ctx.Done()
	log.Printf("[controller] shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
	select {
	case <-discDone:
	case <-time.After(2 * time.Second):
	}
	_ = db.Close()

	restartMu.Lock()
	targetExe := restartExePath
	restartMu.Unlock()
	if targetExe != "" {
		log.Printf("[updater] launching updated controller binary: %s", targetExe)
		if err := updater.RestartSelf(targetExe, os.Args[1:]); err != nil {
			log.Printf("[updater] restart failed: %v", err)
			os.Exit(1)
		}
	}
}

func listenWithRetry(addr string, maxWait time.Duration) (net.Listener, error) {
	deadline := time.Now().Add(maxWait)
	for {
		ln, err := net.Listen("tcp", addr)
		if err == nil || time.Now().After(deadline) {
			return ln, err
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func executableDir() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return "."
}

func loadControllerConfig(explicitPath, exeDir string) controllerFileConfig {
	var paths []string
	if explicitPath != "" {
		paths = append(paths, explicitPath)
	} else {
		paths = append(paths, filepath.Join(exeDir, "controller.json"), "controller.json")
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cfg controllerFileConfig
		if err := json.Unmarshal(b, &cfg); err == nil {
			log.Printf("[controller] loaded config from %s", p)
			return cfg
		}
	}
	return controllerFileConfig{}
}

func resolveStr(flagSet bool, flagVal, envVal, fileVal, defVal string) string {
	if flagSet {
		return flagVal
	}
	if envVal != "" {
		return envVal
	}
	if fileVal != "" {
		return fileVal
	}
	return defVal
}

func parseHTTPPort(listenAddr string) int {
	_, portStr, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return 8090
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 {
		return 8090
	}
	return p
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
