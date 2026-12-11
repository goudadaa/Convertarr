package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ReleaseInfo describes the latest published GitHub release and its asset URLs/hashes.
type ReleaseInfo struct {
	TagName     string
	HTMLURL     string
	Body        string
	PublishedAt time.Time
	Assets      map[string]string // filename -> browser_download_url
	Checksums   map[string]string // filename -> lowercase sha256
}

type ghReleasePayload struct {
	TagName     string    `json:"tag_name"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// FetchLatestRelease queries GitHub Releases API for repo ("owner/name").
func FetchLatestRelease(ctx context.Context, repo string) (*ReleaseInfo, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	url := fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", strings.TrimSpace(repo))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Convertarr-Updater")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("no releases published yet")
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("GitHub API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload ghReleasePayload
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	info := &ReleaseInfo{
		TagName:     payload.TagName,
		HTMLURL:     payload.HTMLURL,
		Body:        payload.Body,
		PublishedAt: payload.PublishedAt,
		Assets:      make(map[string]string, len(payload.Assets)),
		Checksums:   make(map[string]string),
	}
	for _, a := range payload.Assets {
		info.Assets[a.Name] = a.BrowserDownloadURL
	}

	if csURL, ok := info.Assets["checksums.txt"]; ok {
		if csReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, csURL, nil); err == nil {
			csReq.Header.Set("User-Agent", "Convertarr-Updater")
			if csResp, err := client.Do(csReq); err == nil {
				if csResp.StatusCode == http.StatusOK {
					if b, err := io.ReadAll(io.LimitReader(csResp.Body, 64*1024)); err == nil {
						info.Checksums = parseChecksums(string(b))
					}
				}
				_ = csResp.Body.Close()
			}
		}
	}

	return info, nil
}

func parseChecksums(text string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if len(hash) == 64 && name != "" {
			out[name] = hash
		}
	}
	return out
}
