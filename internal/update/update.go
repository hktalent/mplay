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
	"log"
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

// APIBase 默认是 GitHub API；桌面版可用 MPLAY_UPDATE_API 指到自建镜像/测试服。
var APIBase = "https://api.github.com"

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
	ID   int64  `json:"id,omitempty"`
	Size int64  `json:"size"`
}

// Status 是给前端的快照。
type Status struct {
	Enabled      bool   `json:"enabled"`
	Current      string `json:"current"`
	Latest       string `json:"latest,omitempty"`
	HasUpdate    bool   `json:"hasUpdate"`
	Notes        string `json:"notes,omitempty"`
	PublishedAt  string `json:"publishedAt,omitempty"`
	Asset        string `json:"asset,omitempty"`
	Size         int64  `json:"size,omitempty"`
	CheckedAt    string `json:"checkedAt,omitempty"`
	Ready        bool   `json:"ready,omitempty"`
	ReadyVersion string `json:"readyVersion,omitempty"`
	Downloading  bool   `json:"downloading,omitempty"`
	Error        string `json:"error,omitempty"`
}

// Manager 缓存一次查询结果（10 分钟），避免每次打开设置都打 GitHub。
type Manager struct {
	Repo     string
	Current  string
	Enabled  bool
	CacheDir string

	mu          sync.Mutex
	cached      *Release
	cachedAt    time.Time
	ready       *prepared
	lastErr     string
	downloading bool
	applied     bool
	prepareMu   sync.Mutex
}

// prepared 是已经下载、解包并通过版本校验、等待覆盖的新二进制。
type prepared struct {
	Version string
	Asset   string
	Archive string
	NewBin  string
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
	ID   int64  `json:"id"`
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

// 大文件下载单独给足时间：GitHub 的 release-assets 在国内可能很慢，
// 45 秒总超时会把 10MB 的桌面包直接掐断。
func downloadClient() *http.Client { return &http.Client{Timeout: 10 * time.Minute} }

// assetURL 优先走 GitHub API 的 asset 下载地址。browser_download_url 通常
// 指向 github.com，部分网络下不可达；API 地址仍可用时会 302 到实际存储。
func assetURL(rel *Release, a *Asset) string {
	if a == nil {
		return ""
	}
	if a.ID > 0 {
		return strings.TrimRight(APIBase, "/") + "/repos/" + rel.Repo + "/releases/assets/" + strconv.FormatInt(a.ID, 10)
	}
	return a.URL
}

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
	url := strings.TrimRight(APIBase, "/") + "/repos/" + repo + "/releases/latest"
	if err := getJSON(ctx, url, &r); err != nil {
		// latest 接口会跳过草稿；如果上游只发了预发布，这个接口会 404，
		// 再退回列表接口取第一个非草稿。
		var list []ghRelease
		if err2 := getJSON(ctx, strings.TrimRight(APIBase, "/")+"/repos/"+repo+"/releases?per_page=10", &list); err2 != nil {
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
		rel.Assets = append(rel.Assets, Asset{Name: a.Name, URL: a.URL, ID: a.ID, Size: a.Size})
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
		return m.decorate(st), nil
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
	return m.decorate(statusOf(m.Current, rel)), nil
}

func statusOf(current string, rel *Release) *Status {
	actual := releaseVersion(rel)
	latest := actual
	// 不把比当前更旧的版本显示成「最新」：上游 tag 打错时会出现
	// v3.0.0 的包实际是 2.3.6，这里直接按当前版本兜底，避免界面误导。
	if CompareVersions(latest, current) < 0 {
		latest = current
	}
	st := &Status{
		Enabled:     true,
		Current:     current,
		Latest:      latest,
		HasUpdate:   CompareVersions(latest, current) > 0,
		Notes:       trimNotes(rel.Notes),
		PublishedAt: rel.PublishedAt.Format("2006-01-02"),
		CheckedAt:   time.Now().Format(time.RFC3339),
	}
	if actual != rel.Version {
		st.Notes = "上游 tag " + rel.Tag + " 宣告 v" + rel.Version + "，但发布说明实际是 v" + actual + "；已按实际版本判断。\n" + st.Notes
	}
	if a := PickAsset(rel, runtime.GOOS, runtime.GOARCH); a != nil {
		st.Asset = a.Name
		st.Size = a.Size
	}
	return st
}

// releaseVersion 优先采信 release notes 的第一行版本号。
// 上游偶尔会打错 tag（例如 v3.0.0 里装的是 2.3.6），只看 tag 会把用户降级；
// 真正的二进制版本还会在下载后执行 -version 再校验一次。
func releaseVersion(rel *Release) string {
	if rel == nil {
		return ""
	}
	for _, line := range strings.Split(rel.Notes, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if strings.HasPrefix(line, "## v") {
			v := strings.TrimSpace(strings.TrimPrefix(line, "## v"))
			for i, r := range v {
				if !(r >= '0' && r <= '9') && r != '.' {
					v = v[:i]
					break
				}
			}
			if v != "" && CompareVersions(v, rel.Version) != 0 {
				return v
			}
			break
		}
	}
	return rel.Version
}

func (m *Manager) setLastErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil {
		m.lastErr = ""
	} else {
		m.lastErr = err.Error()
	}
}

func (m *Manager) decorate(st *Status) *Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st.Error == "" && m.lastErr != "" {
		st.Error = m.lastErr
	}
	if m.downloading {
		st.Downloading = true
	}
	if m.ready != nil {
		st.Ready = true
		st.ReadyVersion = m.ready.Version
	}
	return st
}

// Start 起一个低频后台检查：启动 20 秒后查一次，之后每 6 小时查一次；
// 发现新版本就在后台下载并校验，用户点「重启并更新」时不用再等下载。
func (m *Manager) Start(ctx context.Context) {
	if !m.Enabled {
		return
	}
	go func() {
		timer := time.NewTimer(20 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				m.autoCheck(ctx)
				timer.Reset(6 * time.Hour)
			}
		}
	}()
}

func (m *Manager) autoCheck(ctx context.Context) {
	st, err := m.Check(ctx, false)
	if err != nil {
		m.setLastErr(err)
		log.Printf("[update] 自动检查失败: %v", err)
		return
	}
	m.setLastErr(nil)
	if st == nil || !st.HasUpdate {
		return
	}
	if _, err := m.Prepare(ctx); err != nil {
		m.setLastErr(err)
		log.Printf("[update] 后台下载 v%s 失败: %v", st.Latest, err)
		return
	}
	m.setLastErr(nil)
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
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := downloadClient().Do(req)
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
	for i := range rel.Assets {
		if rel.Assets[i].Name == "SHA256SUMS" {
			sumsURL = assetURL(rel, &rel.Assets[i])
			if sumsURL == "" {
				sumsURL = rel.Assets[i].URL
			}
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
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := downloadClient().Do(req)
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

// Prepare 下载最新包、校验、解包并验证包内二进制真实版本，成功后停在 ready 状态。
// 重复调用是幂等的；自动检查和用户点击共用同一条路径。
func (m *Manager) Prepare(ctx context.Context) (*Status, error) {
	if !m.Enabled {
		return &Status{Enabled: false, Current: m.Current}, errors.New("当前运行方式不支持自更新")
	}
	m.prepareMu.Lock()
	defer m.prepareMu.Unlock()

	st, err := m.Check(ctx, false)
	if err != nil {
		return st, err
	}
	if !st.HasUpdate {
		return st, errors.New("已经是最新版本")
	}
	rel := m.currentRelease()
	if rel == nil {
		return st, errors.New("没有可用的发布信息")
	}
	m.mu.Lock()
	if m.ready != nil && CompareVersions(m.ready.Version, st.Latest) >= 0 {
		m.mu.Unlock()
		return m.decorate(st), nil
	}
	m.downloading = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.downloading = false
		m.mu.Unlock()
	}()

	asset := PickAsset(rel, runtime.GOOS, runtime.GOARCH)
	if asset == nil {
		return st, fmt.Errorf("上游 release 里没有当前平台（%s/%s）的桌面包", runtime.GOOS, runtime.GOARCH)
	}
	dir := filepath.Join(m.CacheDir, "update", st.Latest)
	archive := filepath.Join(dir, asset.Name)
	url := assetURL(rel, asset)
	if err := m.download(ctx, url, archive, asset.Size); err != nil {
		// API asset 地址失败时，回退到标准的 browser_download_url；
		// 反过来也可以，这里以外网可达性优先。
		if url != asset.URL {
			if err2 := m.download(ctx, asset.URL, archive, asset.Size); err2 == nil {
				goto downloaded
			}
		}
		return st, err
	}
downloaded:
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
	actual, err := probeVersion(newBin)
	if err != nil {
		return st, fmt.Errorf("无法校验下载包版本，已拒绝覆盖: %w", err)
	}
	if CompareVersions(actual, m.Current) <= 0 {
		return st, fmt.Errorf("发布包实际版本 v%s 不高于当前 v%s，已拒绝覆盖（上游可能打错了 tag）", actual, m.Current)
	}
	if CompareVersions(actual, st.Latest) < 0 {
		return st, fmt.Errorf("发布包实际版本 v%s 低于 tag v%s，已拒绝覆盖", actual, st.Latest)
	}
	m.mu.Lock()
	m.ready = &prepared{Version: actual, Asset: asset.Name, Archive: archive, NewBin: newBin}
	m.mu.Unlock()
	st.Latest = actual
	st.Ready = true
	st.ReadyVersion = actual
	return st, nil
}

// probeVersion 执行新二进制的 -version，确认 release 里真正装的是哪个版本。
func probeVersion(bin string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-version")
	cmd.Env = append(os.Environ(), "MPLAY_UPDATE_SKIP_CHECK=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("执行 %s -version 失败: %v (%s)", filepath.Base(bin), err, strings.TrimSpace(string(out)))
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) >= 2 && fields[0] == "mplay" {
		return strings.TrimPrefix(fields[1], "v"), nil
	}
	return "", fmt.Errorf("无法解析版本输出: %q", strings.TrimSpace(string(out)))
}

// Apply 准备新版本、覆盖当前可执行文件，然后（后台）重启。
func (m *Manager) Apply(ctx context.Context) (*Status, error) {
	if !m.Enabled {
		return &Status{Enabled: false, Current: m.Current}, errors.New("当前运行方式不支持自更新")
	}
	st, err := m.Prepare(ctx)
	if err != nil {
		return st, err
	}
	m.mu.Lock()
	ready := m.ready
	m.mu.Unlock()
	if ready == nil {
		return st, errors.New("新版本尚未准备好")
	}
	if err := m.replaceSelf(ready.NewBin, ready.Version, true); err != nil {
		return st, err
	}
	m.mu.Lock()
	m.applied = true
	m.mu.Unlock()
	m.setLastErr(nil)
	st.Notes = "已更新到 v" + ready.Version + "，正在重启…"
	return st, nil
}

// InstallOnExit 在用户正常关闭窗口/退出时，把后台已下载好的版本直接覆盖，
// 不强行拉起新窗口；下次打开就是新版本。失败不影响退出。
func (m *Manager) InstallOnExit() error {
	if !m.Enabled {
		return nil
	}
	m.mu.Lock()
	ready := m.ready
	applied := m.applied
	m.mu.Unlock()
	if ready == nil || applied {
		return nil
	}
	return m.replaceSelf(ready.NewBin, ready.Version, false)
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

// replaceSelf 把新二进制放到当前可执行文件的位置；relaunch=true 时安排自动重启。
func (m *Manager) replaceSelf(newBin, version string, relaunch bool) error {
	exe, err := selfPath()
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		// Windows 不允许覆盖正在运行的同名文件：交给重启脚本在进程退出后再 copy
		return m.scheduleWindows(exe, newBin, relaunch)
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
	_ = os.Remove(backup)
	if runtime.GOOS == "darwin" {
		updateAppVersion(exe, version)
		resignApp(exe)
	}
	if !relaunch {
		return nil
	}
	return m.scheduleUnix(exe)
}

// updateAppVersion 同步 Info.plist，Finder 里显示的版本号才不会停在旧版。
func updateAppVersion(exe, version string) {
	idx := strings.Index(filepath.ToSlash(exe), ".app/Contents/MacOS/")
	if idx < 0 || version == "" {
		return
	}
	appDir := filepath.ToSlash(exe)[:idx+len(".app")]
	plist := filepath.Join(appDir, "Contents", "Info.plist")
	if _, err := os.Stat(plist); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "/usr/libexec/PlistBuddy", "-c", "Set :CFBundleShortVersionString "+version, plist).Run()
	_ = exec.CommandContext(ctx, "/usr/libexec/PlistBuddy", "-c", "Set :CFBundleVersion "+version, plist).Run()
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
