package service

import (
	"strings"
	"sync/atomic"

	"panlite/internal/pkg/iploc"
)

// activeIPLocator 是进程级 IP 地理位置查询器（由 service.New 按配置 ipdb.path 加载）。
// 未加载 / 加载失败时 lookupIPLocation 返回空串，不影响业务写入。
var activeIPLocator atomic.Pointer[iploc.Locator]

// SetIPLocator 设置全局 IP 地理位置查询器（nil 表示停用）。
func SetIPLocator(loc *iploc.Locator) {
	activeIPLocator.Store(loc)
}

// LookupIPLocation 返回 IP 对应的地理位置文本（如「中国 陕西省 宝鸡市 电信」）。
func LookupIPLocation(ip string) string {
	loc := activeIPLocator.Load()
	if loc == nil {
		return ""
	}
	return loc.Lookup(ip)
}

// ipLocationOrLookup 优先返回已落库的位置信息；历史记录为空时按 IP 实时补算，兼容旧数据展示。
func ipLocationOrLookup(stored, ip string) string {
	if s := strings.TrimSpace(stored); s != "" {
		return s
	}
	return LookupIPLocation(ip)
}
