package updater

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"krilvox/internal/model"
)

// ReleasesAPI — последний релиз Krilvox на GitHub.
const ReleasesAPI = "https://api.github.com/repos/krilvox/krilvox/releases/latest"

type AppAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type AppRelease struct {
	TagName string     `json:"tag_name"`
	Name    string     `json:"name"`
	HTMLURL string     `json:"html_url"`
	Assets  []AppAsset `json:"assets"`
}

func ParseLatestAppRelease(data []byte) (*AppRelease, error) {
	var rel AppRelease
	if err := json.Unmarshal(data, &rel); err != nil {
		return nil, fmt.Errorf("некорректный ответ GitHub: %w", err)
	}
	if strings.TrimSpace(rel.TagName) == "" {
		return nil, fmt.Errorf("в ответе GitHub нет версии релиза")
	}
	return &rel, nil
}

var appHTTPClient = &http.Client{Timeout: 15 * time.Second}

// FetchLatestAppRelease запрашивает последний релиз Krilvox на GitHub.
func FetchLatestAppRelease() (*AppRelease, error) {
	req, err := http.NewRequest(http.MethodGet, ReleasesAPI, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Krilvox/"+model.AppVersion)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := appHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GitHub API: HTTP %d", resp.StatusCode)
	}
	return ParseLatestAppRelease(body)
}

// IsNewerVersion сравнивает числовые части версий (v0.3.0 vs 0.3.1).
func IsNewerVersion(current, latest string) bool {
	cur := versionParts(current)
	lat := versionParts(latest)
	n := len(cur)
	if len(lat) > n {
		n = len(lat)
	}
	for i := 0; i < n; i++ {
		var a, b int
		if i < len(cur) {
			a = cur[i]
		}
		if i < len(lat) {
			b = lat[i]
		}
		if b > a {
			return true
		}
		if b < a {
			return false
		}
	}
	return false
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}

// AssetDownloadURL выбирает файл обновления под текущую платформу.
func (r *AppRelease) AssetDownloadURL(goos, goarch string) string {
	var suffix string
	switch goos {
	case "windows":
		suffix = "-win64-setup.exe"
	case "linux":
		suffix = "-linux-amd64"
	case "darwin":
		suffix = "-macos-" + goarch + ".dmg"
	}
	if suffix != "" {
		for _, a := range r.Assets {
			if strings.HasSuffix(strings.ToLower(a.Name), strings.ToLower(suffix)) {
				return a.BrowserDownloadURL
			}
		}
	}
	return ""
}

// SetupDownloadURL — ссылка на установщик Windows из релиза (или страница релиза).
func (r *AppRelease) SetupDownloadURL() string {
	for _, a := range r.Assets {
		name := strings.ToLower(a.Name)
		if strings.HasSuffix(name, "-win64-setup.exe") || strings.HasSuffix(name, ".exe") {
			return a.BrowserDownloadURL
		}
	}
	return r.HTMLURL
}
