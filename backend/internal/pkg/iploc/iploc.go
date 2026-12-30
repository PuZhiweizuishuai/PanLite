// Package iploc 基于 ip2region（https://gitee.com/lionsoul/ip2region）离线 xdb 数据库
// 将 IPv4 地址解析为可读地理位置（国家 / 省份 / 城市 / 运营商）。
//
// 说明：
//   - 默认读取项目根目录 ipdata/ip2region_v4.xdb，可通过配置 ipdb.path 覆盖；
//   - xdb Searcher 非并发安全，本包用互斥锁串行查询并缓存热点 IP 结果；
//   - 当前为 IPv4 地址库，IPv6 / 非法 IP 返回空字符串，不影响主流程。
package iploc

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

// DefaultDBFile 是默认的 IPv4 xdb 数据文件名。
const DefaultDBFile = "ip2region_v4.xdb"

const (
	maxCacheEntries = 8192
	reservedLabel   = "内网/保留地址"
)

// Locator 是线程安全的 IP 位置查询器。
type Locator struct {
	path     string
	mu       sync.Mutex // 保护 searcher（非并发安全）与 cache
	searcher *xdb.Searcher
	cache    map[string]string
}

var (
	registryMu sync.Mutex
	registry   = make(map[string]*Locator)
)

// Open 按配置路径加载 IP 地址库；同一文件在进程内复用同一个 Locator。
// 路径解析顺序：配置路径（相对当前目录 / 可执行文件目录）→ 逐级向上查找 ipdata/ip2region_v4.xdb。
func Open(dbPath string) (*Locator, error) {
	resolved, err := resolvePath(dbPath)
	if err != nil {
		return nil, err
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if loc, ok := registry[resolved]; ok {
		return loc, nil
	}
	searcher, err := xdb.NewWithFileOnly(xdb.IPv4, resolved)
	if err != nil {
		return nil, fmt.Errorf("打开 IP 地址库 %s: %w", resolved, err)
	}
	loc := &Locator{
		path:     resolved,
		searcher: searcher,
		cache:    make(map[string]string, 256),
	}
	registry[resolved] = loc
	return loc, nil
}

// Path 返回实际加载的 xdb 文件绝对路径。
func (l *Locator) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Lookup 将 IP 解析为可读位置文本（如「中国 陕西省 西安市 电信」）；
// IPv6、非法 IP 或未加载地址库时返回空字符串。
func (l *Locator) Lookup(rawIP string) string {
	if l == nil {
		return ""
	}
	ip := normalizeIP(rawIP)
	if ip == "" {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if v, ok := l.cache[ip]; ok {
		return v
	}
	loc := ""
	if region, err := l.searcher.Search(ip); err == nil {
		loc = normalizeRegion(region)
	}
	if len(l.cache) >= maxCacheEntries {
		l.cache = make(map[string]string, 256)
	}
	l.cache[ip] = loc
	return loc
}

// normalizeIP 清理端口、空白并仅接受 IPv4（含 IPv4 映射的 IPv6 形式），返回标准点分十进制串。
func normalizeIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.Trim(s, "[]")
	parsed := net.ParseIP(s)
	if parsed == nil {
		return ""
	}
	v4 := parsed.To4()
	if v4 == nil {
		return ""
	}
	return v4.String()
}

// normalizeRegion 将 ip2region 的「国家|省份|城市|运营商|国家码」转换为可读文本，
// 自动剔除 0 / Reserved 等占位值并去重；纯保留地址返回「内网/保留地址」。
func normalizeRegion(region string) string {
	region = strings.TrimSpace(region)
	if region == "" {
		return ""
	}
	parts := strings.Split(region, "|")
	// 新格式第 5 段为国家码（如 CN / US），输出时去掉避免重复
	if len(parts) >= 5 && isCountryCode(strings.TrimSpace(parts[len(parts)-1])) {
		parts = parts[:len(parts)-1]
	}
	allReserved := true
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || p == "0" {
			continue
		}
		if strings.EqualFold(p, "Reserved") {
			continue
		}
		allReserved = false
		if len(out) > 0 && strings.EqualFold(out[len(out)-1], p) {
			continue
		}
		out = append(out, p)
	}
	if allReserved {
		return reservedLabel
	}
	return strings.Join(out, " ")
}

func isCountryCode(s string) bool {
	if len(s) != 2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

func resolvePath(dbPath string) (string, error) {
	dbPath = strings.TrimSpace(dbPath)
	if dbPath == "" {
		dbPath = filepath.Join("ipdata", DefaultDBFile)
	}
	var candidates []string
	seen := make(map[string]struct{})
	add := func(p string) {
		if strings.TrimSpace(p) == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return
		}
		if _, ok := seen[abs]; ok {
			return
		}
		seen[abs] = struct{}{}
		candidates = append(candidates, abs)
	}

	if filepath.IsAbs(dbPath) {
		add(dbPath)
	} else {
		add(dbPath)
		if exe, err := os.Executable(); err == nil {
			exeDir := filepath.Dir(exe)
			add(filepath.Join(exeDir, dbPath))
			add(filepath.Join(exeDir, "..", dbPath))
		}
	}

	starts := []string{}
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	for _, start := range starts {
		dir := start
		for i := 0; i < 6; i++ {
			if !filepath.IsAbs(dbPath) {
				add(filepath.Join(dir, dbPath))
			}
			add(filepath.Join(dir, "ipdata", DefaultDBFile))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("未找到 IP 地理位置数据库（ipdb.path=%q，默认查找 ipdata/%s）", dbPath, DefaultDBFile)
}
