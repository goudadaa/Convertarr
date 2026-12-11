package controller

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"convertarr/internal/database"
	"convertarr/internal/protocol"
	"convertarr/internal/updater"
	"convertarr/internal/version"
)

type cachedBinHash struct {
	path  string
	mtime int64
	size  int64
	sha   string
}

// UpdateManager handles GitHub Releases checks, native Controller self-updates,
// and pushing binary updates to bare-metal Worker Nodes.
type UpdateManager struct {
	repo       *database.Repository
	hub        *Hub
	githubRepo string
	httpClient *http.Client

	mu                 sync.RWMutex
	binariesDir        string
	latest             *updater.ReleaseInfo
	checkedAt          *time.Time
	checkError         string
	controllerUpdating bool
	hashCache          map[string]cachedBinHash
	restartHook        func(exePath string)
}

func NewUpdateManager(repo *database.Repository, hub *Hub, githubRepo, binariesDir string) *UpdateManager {
	u := &UpdateManager{
		repo:        repo,
		hub:         hub,
		githubRepo:  strings.TrimSpace(githubRepo),
		binariesDir: binariesDir,
		httpClient:  &http.Client{Timeout: 5 * time.Minute},
		hashCache:   make(map[string]cachedBinHash),
	}
	if hub != nil {
		hub.SetUpdateManager(u)
	}
	return u
}

func (u *UpdateManager) SetBinariesDir(dir string) {
	u.mu.Lock()
	u.binariesDir = dir
	u.hashCache = make(map[string]cachedBinHash)
	u.mu.Unlock()
}

func (u *UpdateManager) SetRestartHook(fn func(exePath string)) {
	u.mu.Lock()
	u.restartHook = fn
	u.mu.Unlock()
}

func (u *UpdateManager) AutoUpdateNodes() bool {
	val, err := u.repo.GetSetting("auto_update_nodes")
	if err != nil {
		return true
	}
	return val != "false" && val != "0"
}

func (u *UpdateManager) SetAutoUpdateNodes(enabled bool) error {
	v := "false"
	if enabled {
		v = "true"
	}
	if err := u.repo.SetSetting("auto_update_nodes", v); err != nil {
		return err
	}
	if enabled {
		u.TriggerAllOutdatedNodes()
	}
	u.hub.EmitUpdateStatus(u.Status())
	return nil
}

// HostedBinaryHash returns the cached SHA-256 of the hosted worker binary for targetOS.
func (u *UpdateManager) HostedBinaryHash(targetOS string) (string, bool) {
	u.mu.RLock()
	binDir := u.binariesDir
	u.mu.RUnlock()

	path, _, ok := FindNodeBinary(binDir, targetOS)
	if !ok {
		return "", false
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", false
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	if c, ok := u.hashCache[path]; ok && c.mtime == st.ModTime().UnixNano() && c.size == st.Size() && c.sha != "" {
		return c.sha, true
	}
	sha, err := version.FileSHA256(path)
	if err != nil || sha == "" {
		return "", false
	}
	u.hashCache[path] = cachedBinHash{
		path:  path,
		mtime: st.ModTime().UnixNano(),
		size:  st.Size(),
		sha:   sha,
	}
	return sha, true
}

// NodeNeedsUpdate checks whether node differs from the Controller's hosted binary (or version in Docker).
func (u *UpdateManager) NodeNeedsUpdate(node *protocol.Node) (bool, string) {
	if node == nil || node.Status == protocol.NodeStatusOffline {
		return false, ""
	}
	if node.InDocker {
		if version.Version != "" && version.Version != "dev" && node.Version != "" {
			return version.CompareSemver(node.Version, version.Version) < 0, ""
		}
		return false, ""
	}

	hostedSHA, ok := u.HostedBinaryHash(node.OS)
	if !ok || hostedSHA == "" || node.BinarySHA256 == "" {
		return false, ""
	}
	if !strings.EqualFold(hostedSHA, node.BinarySHA256) {
		return true, hostedSHA
	}
	return false, hostedSHA
}

func (u *UpdateManager) Status() protocol.UpdateStatus {
	u.mu.RLock()
	latest := u.latest
	checkedAt := u.checkedAt
	checkErr := u.checkError
	updating := u.controllerUpdating
	u.mu.RUnlock()

	hashes := map[string]string{}
	if h, ok := u.HostedBinaryHash("windows"); ok {
		hashes["windows"] = h
	}
	if h, ok := u.HostedBinaryHash("linux"); ok {
		hashes["linux"] = h
	}

	st := protocol.UpdateStatus{
		CurrentVersion:     version.Version,
		Commit:             version.Commit,
		InDocker:           version.IsRunningInDocker(),
		AutoUpdateNodes:    u.AutoUpdateNodes(),
		CheckedAt:          checkedAt,
		CheckError:         checkErr,
		ControllerUpdating: updating,
		HostedNodeHashes:   hashes,
	}
	if latest != nil {
		st.LatestVersion = latest.TagName
		st.ReleaseURL = latest.HTMLURL
		st.ReleaseNotes = latest.Body
		st.UpdateAvailable = version.CompareSemver(version.Version, latest.TagName) < 0
	}
	return st
}

func (u *UpdateManager) CheckNow(ctx context.Context) protocol.UpdateStatus {
	if u.githubRepo == "" {
		return u.Status()
	}
	info, err := updater.FetchLatestRelease(ctx, u.githubRepo)
	now := time.Now().UTC()

	u.mu.Lock()
	u.checkedAt = &now
	if err != nil {
		u.checkError = err.Error()
	} else {
		u.latest = info
		u.checkError = ""
	}
	u.mu.Unlock()

	st := u.Status()
	u.hub.EmitUpdateStatus(st)
	return st
}

func (u *UpdateManager) RunPeriodicCheck(ctx context.Context) {
	if u.githubRepo == "" {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Second):
	}
	u.CheckNow(ctx)

	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			u.CheckNow(ctx)
		}
	}
}

func (u *UpdateManager) TriggerNodeUpdate(nodeID string) error {
	node, err := u.repo.GetNode(nodeID)
	if err != nil {
		return err
	}
	u.hub.EnrichNode(node)
	if node.Status == protocol.NodeStatusOffline {
		return errors.New("node is offline")
	}
	if node.InDocker {
		return errors.New("docker worker nodes update via container image re-pull")
	}
	needs, expectedSHA := u.NodeNeedsUpdate(node)
	if !needs {
		return errors.New("node is already up to date")
	}
	if !u.hub.SendNodeSelfUpdate(nodeID, expectedSHA) {
		return errors.New("node is not currently connected via WebSocket")
	}
	return nil
}

func (u *UpdateManager) TriggerAllOutdatedNodes() int {
	nodes, err := u.repo.ListNodes()
	if err != nil {
		return 0
	}
	triggered := 0
	for i := range nodes {
		u.hub.EnrichNode(&nodes[i])
		if nodes[i].Status == protocol.NodeStatusOffline || nodes[i].InDocker || nodes[i].Updating {
			continue
		}
		if needs, expectedSHA := u.NodeNeedsUpdate(&nodes[i]); needs {
			if u.hub.SendNodeSelfUpdate(nodes[i].ID, expectedSHA) {
				triggered++
			}
		}
	}
	return triggered
}

func (u *UpdateManager) TriggerControllerSelfUpdate(ctx context.Context) error {
	if version.IsRunningInDocker() {
		return errors.New("controller is running in Docker; pull the latest GHCR image or use Watchtower")
	}
	if u.githubRepo == "" {
		return errors.New("GitHub repository is not configured")
	}

	u.mu.RLock()
	latest := u.latest
	updating := u.controllerUpdating
	binDir := u.binariesDir
	hook := u.restartHook
	u.mu.RUnlock()

	if updating {
		return errors.New("controller update already in progress")
	}
	if latest == nil {
		u.CheckNow(ctx)
		u.mu.RLock()
		latest = u.latest
		u.mu.RUnlock()
	}
	if latest == nil {
		return errors.New("no GitHub release metadata available")
	}
	if version.CompareSemver(version.Version, latest.TagName) >= 0 {
		return fmt.Errorf("controller is already on %s", version.Version)
	}

	assetName := "controller-linux-amd64"
	if runtime.GOOS == "windows" {
		assetName = "controller-windows-amd64.exe"
	}
	assetURL, ok := latest.Assets[assetName]
	if !ok {
		return fmt.Errorf("release %s missing asset %s", latest.TagName, assetName)
	}

	u.mu.Lock()
	u.controllerUpdating = true
	u.mu.Unlock()
	u.hub.EmitUpdateStatus(u.Status())

	clearUpdating := func() {
		u.mu.Lock()
		u.controllerUpdating = false
		u.mu.Unlock()
		u.hub.EmitUpdateStatus(u.Status())
	}

	tmpDir, err := os.MkdirTemp("", "convertarr-ctrl-update-*")
	if err != nil {
		clearUpdating()
		return err
	}
	defer os.RemoveAll(tmpDir)

	newCtrlPath, err := updater.DownloadAndVerify(ctx, u.httpClient, assetURL, "", tmpDir, latest.Checksums[assetName])
	if err != nil {
		clearUpdating()
		return fmt.Errorf("download controller update: %w", err)
	}

	// Also refresh hosted worker node binaries from the same release so connected nodes auto-update next.
	targetBinDir := resolveWritableBinDir(binDir)
	for _, nodeAsset := range []string{"node-windows-amd64.exe", "node-linux-amd64"} {
		if nURL, ok := latest.Assets[nodeAsset]; ok {
			if p, err := updater.DownloadAndVerify(ctx, u.httpClient, nURL, "", tmpDir, latest.Checksums[nodeAsset]); err == nil {
				dst := filepath.Join(targetBinDir, nodeAsset)
				_ = os.MkdirAll(targetBinDir, 0o755)
				if data, err := os.ReadFile(p); err == nil {
					_ = os.WriteFile(dst, data, 0o755)
				}
			} else {
				log.Printf("[updater] warning: failed to fetch %s: %v", nodeAsset, err)
			}
		}
	}

	exePath, err := updater.ApplyBinarySwap(newCtrlPath)
	if err != nil {
		clearUpdating()
		return fmt.Errorf("apply controller update: %w", err)
	}

	log.Printf("[updater] controller updated to %s; restarting...", latest.TagName)
	if hook != nil {
		go func() {
			time.Sleep(300 * time.Millisecond)
			hook(exePath)
		}()
	}
	return nil
}

func resolveWritableBinDir(configured string) string {
	if configured != "" {
		return configured
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		if info, err := os.Stat(filepath.Join(exeDir, "node-windows-amd64.exe")); err == nil && !info.IsDir() {
			return exeDir
		}
		if info, err := os.Stat(filepath.Join(exeDir, "node-linux-amd64")); err == nil && !info.IsDir() {
			return exeDir
		}
		return filepath.Join(exeDir, "binaries")
	}
	return "dist"
}
