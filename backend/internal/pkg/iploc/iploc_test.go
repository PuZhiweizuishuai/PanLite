package iploc

import (
	"strings"
	"testing"
)

func TestNormalizeRegion(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"中国|陕西省|宝鸡市|电信|CN", "中国 陕西省 宝鸡市 电信"},
		{"中国|北京市|北京市|联通|CN", "中国 北京市 联通"},
		{"United States|California|Mountain View|Google LLC|US", "United States California Mountain View Google LLC"},
		{"Reserved|Reserved|Reserved|0|0", "内网/保留地址"},
		{"0|0|0|0|内网IP", "内网IP"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := normalizeRegion(tc.in); got != tc.want {
			t.Errorf("normalizeRegion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLookupWithBundledDatabase(t *testing.T) {
	loc, err := Open("")
	if err != nil {
		t.Skipf("未找到 ipdata/%s，跳过真实地址库测试: %v", DefaultDBFile, err)
	}
	if !strings.HasSuffix(loc.Path(), DefaultDBFile) {
		t.Fatalf("Path() = %q", loc.Path())
	}
	if got := loc.Lookup("113.140.0.1"); !strings.Contains(got, "中国") || !strings.Contains(got, "陕西") {
		t.Fatalf("113.140.0.1 解析结果异常: %q", got)
	}
	if got := loc.Lookup(" 113.140.0.1:8080 "); !strings.Contains(got, "陕西") {
		t.Fatalf("带端口 IP 解析失败: %q", got)
	}
	if got := loc.Lookup("192.168.1.1"); got != reservedLabel {
		t.Fatalf("内网 IP 解析结果 = %q, want %q", got, reservedLabel)
	}
	if got := loc.Lookup("2001:4860:4860::8888"); got != "" {
		t.Fatalf("IPv6 应返回空串，实际 %q", got)
	}
	if got := loc.Lookup("not-an-ip"); got != "" {
		t.Fatalf("非法 IP 应返回空串，实际 %q", got)
	}
	// 重复查询命中缓存，结果一致
	if a, b := loc.Lookup("8.8.8.8"), loc.Lookup("8.8.8.8"); a == "" || a != b {
		t.Fatalf("重复查询结果不一致: %q vs %q", a, b)
	}
}

func TestNilLocatorLookup(t *testing.T) {
	var loc *Locator
	if got := loc.Lookup("8.8.8.8"); got != "" {
		t.Fatalf("nil Locator 应返回空串，实际 %q", got)
	}
	if loc.Path() != "" {
		t.Fatalf("nil Locator Path() 应为空")
	}
}
