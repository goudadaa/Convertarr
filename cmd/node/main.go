package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"

	"convertarr/internal/discovery"
	"convertarr/internal/media"
	"convertarr/internal/node"
	"convertarr/internal/protocol"
	"convertarr/internal/tray"
	"convertarr/internal/updater"
)

func main() {
	updater.CleanupOldBinary()
	configFlag := flag.String("config", os.Getenv("CONVERTARR_CONFIG"), "Optional node.json config file path")
	ctrlFlag := flag.String("controller", "", "Controller base URL (auto-discovered on LAN if omitted)")
	apiKeyFlag := flag.String("api-key", "", "Cluster API key (auto-paired via Web UI if omitted)")
	nameFlag := flag.String("name", "", "Worker node display name (defaults to hostname)")
	scratchFlag := flag.String("scratch", "", "Local scratch directory")
	discPortFlag := flag.Int("discovery-port", discovery.DefaultUDPPort, "UDP LAN auto-discovery port")
	noTrayFlag := flag.Bool("no-tray", false, "Disable Windows system tray icon")
	flag.Parse()

	visited := map[string]bool{}
	flag.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	fileCfg, loadedCfgPath := node.LoadFileConfig(*configFlag)

	controllerURL := resolveStr(visited["controller"], *ctrlFlag, os.Getenv("CONVERTARR_CONTROLLER"), fileCfg.ControllerURL, "")
	apiKey := resolveStr(visited["api-key"], *apiKeyFlag, os.Getenv("CONVERTARR_API_KEY"), fileCfg.APIKey, "")
	nodeName := resolveStr(visited["name"], *nameFlag, os.Getenv("CONVERTARR_NODE_NAME"), fileCfg.Name, "")
	scratchDir := resolveStr(visited["scratch"], *scratchFlag, os.Getenv("CONVERTARR_SCRATCH"), fileCfg.ScratchDir, node.DefaultScratchDir())

	if nodeName == "" {
		host, _ := os.Hostname()
		if host != "" {
			nodeName = host
		} else {
			nodeName = "convertarr-node"
		}
	}

	discPort := *discPortFlag
	if !visited["discovery-port"] {
		if raw := os.Getenv("CONVERTARR_DISCOVERY_PORT"); raw != "" {
			if p, err := strconv.Atoi(raw); err == nil {
				discPort = p
			}
		}
	}

	noTray := *noTrayFlag
	if !visited["no-tray"] {
		if v := os.Getenv("CONVERTARR_NO_TRAY"); v == "1" || v == "true" {
			noTray = true
		}
	}

	_ = os.MkdirAll(scratchDir, 0o755)
	logPath := filepath.Join(scratchDir, "node.log")
	if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		defer lf.Close()
		log.SetOutput(io.MultiWriter(os.Stderr, lf))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var workerMu sync.RWMutex
	var activeWorker *node.Worker

	var restartMu sync.Mutex
	var restartExePath string
	requestRestart := func(exePath string) {
		restartMu.Lock()
		restartExePath = exePath
		restartMu.Unlock()
		stop()
	}

	trayApp := tray.NewApp(tray.State{
		Kind:          tray.StatusConnecting,
		Summary:       "Starting...",
		ControllerURL: controllerURL,
		LogPath:       logPath,
	}, tray.Callbacks{
		OnTogglePause: func() {
			workerMu.RLock()
			w := activeWorker
			workerMu.RUnlock()
			if w != nil {
				w.SetManualPause(!w.IsManualPaused())
			}
		},
		OnQuit: func() {
			stop()
		},
	})

	runPipeline := func() {
		defer stop()

		// 1. Discover Controller on LAN if not configured
		for controllerURL == "" {
			if ctx.Err() != nil {
				return
			}
			log.Printf("[node] searching LAN (UDP :%d) for Convertarr Controller...", discPort)
			trayApp.UpdateState(tray.State{
				Kind:    tray.StatusConnecting,
				Summary: "Searching LAN for Controller...",
				LogPath: logPath,
			})
			found, err := discovery.DiscoverController(ctx, discPort, 8*time.Second, "http://127.0.0.1:8090")
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("[node] discovery retry: %v", err)
				continue
			}
			controllerURL = found
			log.Printf("[node] discovered Controller at %s", controllerURL)
		}

		trayApp.UpdateState(tray.State{
			Kind:          tray.StatusConnecting,
			Summary:       "Probing hardware encoders...",
			ControllerURL: controllerURL,
			LogPath:       logPath,
		})

		det := media.ProbeEncoders(ctx)
		caps := protocol.Capabilities{
			NVENC: det.NVENC,
			QSV:   det.QSV,
			CPU:   det.CPU,
		}

		// 2. Auto-pair via Web UI if API key is missing
		if apiKey == "" {
			nodeID, err := node.LoadOrCreateNodeID(scratchDir)
			if err != nil {
				log.Printf("[node] load node.id error: %v", err)
				return
			}
			issuedKey, err := node.PairWithController(ctx, controllerURL, nodeID, nodeName, caps, func(code string) {
				trayApp.UpdateState(tray.State{
					Kind:          tray.StatusConnecting,
					Summary:       fmt.Sprintf("Approve in Web UI (%s)", code),
					ControllerURL: controllerURL,
					LogPath:       logPath,
				})
			})
			if err != nil {
				log.Printf("[node] pairing stopped: %v", err)
				return
			}
			apiKey = issuedKey
			saveTarget := *configFlag
			if saveTarget == "" {
				saveTarget = loadedCfgPath
			}
			if savedPath, err := node.SaveFileConfig(saveTarget, node.FileConfig{
				ControllerURL: controllerURL,
				APIKey:        apiKey,
				Name:          nodeName,
				ScratchDir:    scratchDir,
			}); err == nil {
				log.Printf("[node] saved credentials to %s", savedPath)
			} else {
				log.Printf("[node] warning: failed to save node.json: %v", err)
			}
		}

		// 3. Start worker
		w, err := node.NewWorker(node.Config{
			ControllerURL: controllerURL,
			APIKey:        apiKey,
			Name:          nodeName,
			ScratchDir:    scratchDir,
			PreProbedCaps: &caps,
		})
		if err != nil {
			log.Printf("[node] init worker error: %v", err)
			return
		}

		workerMu.Lock()
		activeWorker = w
		workerMu.Unlock()

		w.SetRestartCallback(requestRestart)

		w.SetStateCallback(func(s node.StateSnapshot) {
			kind := tray.StatusOffline
			summary := "Connecting..."
			if s.Updating {
				kind = tray.StatusConnecting
				summary = "Updating node..."
			} else if s.Connected {
				if s.Paused {
					kind = tray.StatusPaused
					summary = "Paused"
					if s.PauseReason != "" {
						summary = "Paused (" + s.PauseReason + ")"
					}
				} else {
					kind = tray.StatusOnline
					if s.ActiveJobs > 0 {
						summary = fmt.Sprintf("Encoding (%d active)", s.ActiveJobs)
					} else {
						summary = "Idle"
					}
				}
			}
			trayApp.UpdateState(tray.State{
				Kind:          kind,
				Summary:       summary,
				ControllerURL: controllerURL,
				ManualPaused:  s.ManualPaused,
				LogPath:       logPath,
			})
		})

		if err := w.Run(ctx); err != nil {
			log.Printf("[node] worker exited: %v", err)
		}
	}

	if runtime.GOOS == "windows" && !noTray {
		pipelineDone := make(chan struct{})
		go func() {
			defer close(pipelineDone)
			runPipeline()
		}()
		if err := trayApp.Run(ctx); err != nil {
			log.Printf("[tray] error: %v", err)
		}
		stop()
		select {
		case <-pipelineDone:
		case <-time.After(5 * time.Second):
		}
	} else {
		runPipeline()
	}

	restartMu.Lock()
	targetExe := restartExePath
	restartMu.Unlock()
	if targetExe != "" {
		log.Printf("[updater] launching updated node binary: %s", targetExe)
		if err := updater.RestartSelf(targetExe, os.Args[1:]); err != nil {
			log.Printf("[updater] restart failed: %v", err)
			os.Exit(1)
		}
	}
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
