package node

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// FileConfig stores zero-CLI persistent settings for a worker node.
type FileConfig struct {
	ControllerURL string `json:"controller_url"`
	APIKey        string `json:"api_key"`
	Name          string `json:"name,omitempty"`
	ScratchDir    string `json:"scratch_dir,omitempty"`
}

// LoadFileConfig searches explicitPath, <exeDir>/node.json, and <UserConfigDir>/Convertarr/node.json.
func LoadFileConfig(explicitPath string) (FileConfig, string) {
	var candidates []string
	if explicitPath != "" {
		candidates = append(candidates, explicitPath)
	} else {
		if exe, err := os.Executable(); err == nil {
			candidates = append(candidates, filepath.Join(filepath.Dir(exe), "node.json"))
		}
		candidates = append(candidates, "node.json")
		if cfgDir, err := os.UserConfigDir(); err == nil {
			candidates = append(candidates, filepath.Join(cfgDir, "Convertarr", "node.json"))
		}
	}

	for _, p := range candidates {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cfg FileConfig
		if err := json.Unmarshal(b, &cfg); err == nil {
			return cfg, p
		}
	}
	return FileConfig{}, ""
}

// SaveFileConfig persists node.json to preferredPath, <exeDir>/node.json, or <UserConfigDir>/Convertarr/node.json.
func SaveFileConfig(preferredPath string, cfg FileConfig) (string, error) {
	var candidates []string
	if preferredPath != "" {
		candidates = append(candidates, preferredPath)
	} else {
		if exe, err := os.Executable(); err == nil {
			candidates = append(candidates, filepath.Join(filepath.Dir(exe), "node.json"))
		}
		if cfgDir, err := os.UserConfigDir(); err == nil {
			candidates = append(candidates, filepath.Join(cfgDir, "Convertarr", "node.json"))
		}
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}

	var lastErr error
	for _, p := range candidates {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			lastErr = err
			continue
		}
		if err := os.WriteFile(p, append(data, '\n'), 0o600); err != nil {
			lastErr = err
			continue
		}
		return p, nil
	}
	return "", lastErr
}

// DefaultScratchDir picks <exeDir>/scratch if writable, otherwise <UserConfigDir>/Convertarr/scratch.
func DefaultScratchDir() string {
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "scratch")
		if isDirWritable(cand) {
			return cand
		}
	}
	if cfgDir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(cfgDir, "Convertarr", "scratch")
	}
	return "./scratch"
}

func isDirWritable(dir string) bool {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	probe := filepath.Join(dir, ".write_test")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		return false
	}
	_ = os.Remove(probe)
	return true
}
