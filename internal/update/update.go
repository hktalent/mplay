// Package update 负责「桌面版自更新」：查 GitHub 最新 release、按平台挑包、
// 下载并校验、把新二进制覆盖到当前可执行文件，然后重启自己。
//
// 设计取舍：
//   - 只做桌面版（网页/容器版没有「覆盖二进制」的意义，容器里更新等于白干），
//     由 main 决定是否装配 Manager；nil 时 API 直接返回 enabled=false。
//   - 只依赖官方 release 资产命名（scripts/package-desktop.sh 产出）：
//     mplay-desktop-<ver>-macos-universal.zip
//     mplay-desktop-<ver>-linux-x64.tar.gz
//     mplay-desktop-<ver>-windows-x64.zip
//   - 覆盖后立即重启：用一段「等旧进程退出 → 起新进程」的脚本完成，
//     这样不会出现两个进程抢同一个端口，也不需要额外的辅助二进制。
//   - macOS 的 .app 是 ad-hoc 签名，覆盖其中的 mplay 会破坏签名，
//     所以覆盖后尽量用 codesign --force --deep -s - 重新签一遍。
package update

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultRepo 是发布源；留成变量方便 fork 后改。
var DefaultRepo = "hktalent/mplay"

// Release 是一次查询到的上游版本。
type Release struct {
	Repo        string    `json:"repo"`
	Version     string    `json:"version"` // 去掉 v 前缀
	Tag         string    `json:"tag"`
	Notes       string    `json:"notes"`
	PublishedAt time.Time `json:"publishedAt"`
	Assets      []Asset   `json:"assets"`
}

// Asset 是 release 里的一个文件。
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Size int64  `json:"size"`
}

// Status 是给前端的快照。
type Status struct {
	Enabled     bool   `json:"enabled"`
	Current     string `json:"current"`
	Latest      string `json:"latest,omitempty"`
	HasUpdate   bool   `json:"hasUpdate"`
	Notes       string `json:"notes,omitempty"`
	PublishedAt string `json:"publishedAt,omitempty"`
	Asset       string `json:"asset,omitempty"`
	Size        int64  `json:"size,omitempty"`
	CheckedAt   string `json:"checkedAt,omitempty"`
	Error       string `json:"error,omitempty"`
}

// Manager 缓存一次查询结果（10 分钟），避免每次打开设置都打 GitHub。
type Manager struct {
	Repo     string
	Current  string
	Enabled  bool
	CacheDir string

	mu       sync.Mutex
	cached   *Release
	cachedAt time.Time
}

// New 创建 Manager；enabled=false 时所有接口只回报「不支持」。
func New(repo, current, cacheDir string, enabled bool) *Manager {
	if repo == "" {
		repo = DefaultRepo
	}
	return &Manager{Repo: repo, Current: current, CacheDir: cacheDir, Enabled: enabled}
}

// ---------- GitHub 查询 ----------

type ghAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

type ghRelease struct {
	Tag         string    `json:"tag_name"`
	Body        string    `json:"body"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []ghAsset `json:"assets"`
}

func httpClient() *http.Client { return &http.Client{Timeout: 45 * time.Second} }

func getJSON(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mplay-updater")
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub 返回 %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v); err != nil {
		return fmt.Errorf("解析 release 失败: %w", err)
	}
	return nil
}

// Latest 查最新正式 release（跳过 draft / prerelease）。
func Latest(ctx context.Context, repo string) (*Release, error) {
	var r ghRelease
	url := "https://api.github.com/repos/" + repo + "/releases/latest"
	if err := getJSON(ctx, url, &r); err != nil {
		// latest 接口会跳过草稿；如果上游只发了预发布，这个接口会 404，
		// 再退回列表接口取第一个非草稿。
		var list []ghRelease
		if err2 := getJSON(ctx, "https://api.github.com/repos/"+repo+"/releases?per_page=10", &list); err2 != nil {
			return nil, err
		}
		for i := range list {
			if !list[i].Draft && !list[i].Prerelease {
				r = list[i]
				break
			}
		}
		if r.Tag == "" {
			return nil, fmt.Errorf("上游还没有正式 release")
		}
	}
	rel := &Release{
		Repo:        repo,
		Tag:         r.Tag,
		Version:     strings.TrimPrefix(r.Tag, "v"),
		Notes:       strings.TrimSpace(r.Body),
		PublishedAt: r.PublishedAt,
	}
	for _, a := range r.Assets {
		rel.Assets = append(rel.Assets, Asset{Name: a.Name, URL: a.URL, Size: a.Size})
	}
	return rel, nil
}

// ---------- 版本比较 ----------

// CompareVersions 比较 a、b 两个版本号：a>b 返回 1，相等 0，a<b -1。
// 只按数字段比较，忽略 v 前缀和预发布后缀（2.4.3-beta.1 == 2.4.3）。
func CompareVersions(a, b string) int {
	pa := versionParts(a)
	pb := versionParts(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return 0
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	// 预发布/构建元数据不参与比较
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	var out []int
	for _, seg := range strings.Split(v, ".") {
		n, err := strconv.Atoi(strings.TrimSpace(seg))
		if err != nil {
			return out
		}
		out = append(out, n)
	}
	return out
}

// ---------- 选包 / 下载 / 解包 ----------

// PickAsset 按当前平台挑桌面包。goos/goarch 允许测试时注入。
func PickAsset(rel *Release, goos, goarch string) *Asset {
	if rel == nil {
		return nil
	}
	type cand struct {
		a     *Asset
		score int
	}
	var cands []cand
	archTag := map[string][]string{
		"amd64": {"amd64", "x64", "x86_64"},
		"arm64": {"arm64", "aarch64"},
	}[goarch]
	for i := range rel.Assets {
		a := &rel.Assets[i]
		lower := strings.ToLower(a.Name)
		if !strings.Contains(lower, "desktop-") {
			continue
		}
		score := 0
		switch goos {
		case "windows":
			if !strings.Contains(lower, "windows") {
				continue
			}
			if strings.HasSuffix(lower, ".zip") {
				score += 3
			}
		case "darwin":
			if !strings.Contains(lower, "macos") && !strings.Contains(lower, "darwin") {
				continue
			}
			// 优先带 .app 的 zip；-cli 包只有裸二进制，更新后窗口壳会丢。
			if strings.Contains(lower, "-cli") {
				score -= 6
			}
			if strings.HasSuffix(lower, ".zip") {
				score += 3
			}
		default:
			if !strings.Contains(lower, "linux") {
				continue
			}
			if strings.Contains(lower, "-cli") {
				score -= 2
			}
			if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
				score += 2
			}
		}
		for _, tag := range archTag {
			if strings.Contains(lower, tag) {
				score += 5
				break
			}
		}
		if strings.Contains(lower, "universal") {
			score += 4
		}
		cands = append(cands, cand{a: a, score: score})
	}
	if len(cands) == 0 {
		return nil
	}
	best := cands[0]
	for _, c := range cands[1:] {
		if c.score > best.score {
			best = c
		}
	}
	return best.a
}

func (m *Manager) currentRelease() *Release {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cached
}

// Check 查询最新版本；10 分钟内复用缓存，refresh=true 强制刷新。
func (m *Manager) Check(ctx context.Context, refresh bool) (*Status, error) {
	if !m.Enabled {
		return &Status{Enabled: false, Current: m.Current}, nil
	}
	m.mu.Lock()
	if !refresh && m.cached != nil && time.Since(m.cachedAt) < 10*time.Minute {
		st := statusOf(m.Current, m.cached)
		m.mu.Unlock()
		return st, nil
	}
	m.mu.Unlock()

	rel, err := Latest(ctx, m.Repo)
	if err != nil {
		return &Status{Enabled: true, Current: m.Current, Error: err.Error()}, err
	}
	m.mu.Lock()
	m.cached = rel
	m.cachedAt = time.Now()
	m.mu.Unlock()
	return statusOf(m.Current, rel), nil
}

func statusOf(current string, rel *Release) *Status {
	st := &Status{
		Enabled:     true,
		Current:     current,
		Latest:      rel.Version,
		HasUpdate:   CompareVersions(rel.Version, current) > 0,
		Notes:       trimNotes(rel.Notes),
		PublishedAt: rel.PublishedAt.Format("2006-01-02"),
		CheckedAt:   time.Now().Format(time.RFC3339),
	}
	if a := PickAsset(rel, runtime.GOOS, runtime.GOARCH); a != nil {
		st.Asset = a.Name
		st.Size = a.Size
	}
	return st
}

func trimNotes(s string) string {
	s = strings.TrimSpace(s)
	const max = 900
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

func (m *Manager) download(ctx context.Context, url, dest string, want int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "mplay-updater")
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败：%s", resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := io.Copy(f, resp.Body)
	if err != nil {
		return err
	}
	if want > 0 && n != want {
		return fmt.Errorf("下载不完整：%d/%d 字节", n, want)
	}
	return nil
}

// verifySum 用 release 里的 SHA256SUMS 校验包（有就校验，没有就放过）。
func (m *Manager) verifySum(ctx context.Context, archivePath, archiveName string) error {
	rel := m.currentRelease()
	if rel == nil {
		return nil
	}
	var sumsURL string
	for _, a := range rel.Assets {
		if a.Name == "SHA256SUMS" {
			sumsURL = a.URL
			break
		}
	}
	if sumsURL == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "mplay-updater")
	resp, err := httpClient().Do(req)
	if err != nil {
		return nil // 校验文件拿不到不该挡住更新
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	want := ""
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && strings.TrimPrefix(fields[1], "*") == archiveName {
			want = strings.ToLower(fields[0])
			break
		}
	}
	if want == "" {
		return nil
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != want {
		return errors.New("校验失败：下载包与 SHA256SUMS 不一致")
	}
	return nil
}

// extractBinary 从 zip / tar.gz 里取出 mplay 可执行文件。
func extractBinary(archive, dest, goos string) error {
	lower := strings.ToLower(archive)
	if strings.HasSuffix(lower, ".zip") {
		return extractFromZip(archive, dest, goos)
	}
	return extractFromTarGz(archive, dest, goos)
}

func isMplayBinary(name, goos string) bool {
	base := strings.ToLower(filepath.ToSlash(name))
	switch goos {
	case "windows":
		return strings.HasSuffix(base, "mplay.exe")
	case "darwin":
		// .app 包里是 Contents/MacOS/mplay；老式目录包里是 bin/mplay
		return strings.HasSuffix(base, "/contents/macos/mplay") || strings.HasSuffix(base, "/bin/mplay")
	default:
		return strings.HasSuffix(base, "/bin/mplay") || base == "mplay"
	}
}

func extractFromZip(path, dest, goos string) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !isMplayBinary(f.Name, goos) {
			continue
		}
		src, err := f.Open()
		if err != nil {
			return err
		}
		if err := writeExec(dest, src); err != nil {
			src.Close()
			return err
		}
		src.Close()
		return nil
	}
	return errors.New("包里没找到 mplay 可执行文件")
}

func extractFromTarGz(path, dest, goos string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg || !isMplayBinary(hdr.Name, goos) {
			continue
		}
		if err := writeExec(dest, tr); err != nil {
			return err
		}
		return nil
	}
	return errors.New("包里没找到 mplay 可执行文件")
}

func writeExec(dest string, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp := dest + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dest)
}

// ---------- 应用更新 ----------

// Apply 下载最新包、校验、解出二进制、覆盖当前可执行文件，然后（后台）重启。
// 调用方应在返回成功后尽快让进程退出（本函数会自己安排重启脚本）。
func (m *Manager) Apply(ctx context.Context) (*Status, error) {
	if !m.Enabled {
		return &Status{Enabled: false, Current: m.Current}, errors.New("当前运行方式不支持自更新")
	}
	st, err := m.Check(ctx, true)
	if err != nil {
		return st, err
	}
	if !st.HasUpdate {
		return st, errors.New("已经是最新版本")
	}
	rel := m.currentRelease()
	asset := PickAsset(rel, runtime.GOOS, runtime.GOARCH)
	if asset == nil {
		return st, fmt.Errorf("上游 release 里没有当前平台（%s/%s）的桌面包", runtime.GOOS, runtime.GOARCH)
	}

	dir := filepath.Join(m.CacheDir, "update", rel.Version)
	archive := filepath.Join(dir, asset.Name)
	if err := m.download(ctx, asset.URL, archive, asset.Size); err != nil {
		return st, err
	}
	if err := m.verifySum(ctx, archive, asset.Name); err != nil {
		return st, err
	}
	newBin := filepath.Join(dir, "mplay.new")
	if runtime.GOOS == "windows" {
		newBin += ".exe"
	}
	if err := extractBinary(archive, newBin, runtime.GOOS); err != nil {
		return st, err
	}
	if err := m.replaceSelf(newBin); err != nil {
		return st, err
	}
	st.Notes = "已更新到 v" + rel.Version + "，正在重启…"
	return st, nil
}

func selfPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

// replaceSelf 把新二进制放到当前可执行文件的位置，并安排重启。
func (m *Manager) replaceSelf(newBin string) error {
	exe, err := selfPath()
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		// Windows 不允许覆盖正在运行的同名文件：交给重启脚本在进程退出后再 copy
		return m.scheduleWindows(exe, newBin)
	}
	backup := exe + ".old"
	_ = os.Remove(backup)
	if err := os.Rename(exe, backup); err != nil {
		return fmt.Errorf("备份旧版本失败: %w", err)
	}
	if err := copyFile(newBin, exe, 0o755); err != nil {
		// 回滚，别把用户的应用搞没
		_ = os.Rename(backup, exe)
		return fmt.Errorf("写入新版本失败: %w", err)
	}
	if runtime.GOOS == "darwin" {
		resignApp(exe)
	}
	return m.scheduleUnix(exe)
}

// resignApp 覆盖 .app 里的二进制后重签，否则 macOS 会认为签名失效。
func resignApp(exe string) {
	idx := strings.Index(filepath.ToSlash(exe), ".app/Contents/MacOS/")
	if idx < 0 {
		return
	}
	appDir := filepath.ToSlash(exe)[:idx+len(".app")]
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codesign", "--force", "--deep", "--sign", "-", appDir)
	_ = cmd.Run()
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	_ = os.Chmod(tmp, mode)
	return os.Rename(tmp, dst)
}
