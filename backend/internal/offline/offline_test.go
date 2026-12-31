package offline

import (
	"strings"
	"testing"
)

func TestValidateTorrent(t *testing.T) {
	good := []byte("d4:infod4:name9:UbuntuISO6:lengthi10eee")
	name, err := ValidateTorrent(good)
	if err != nil || name != "UbuntuISO" {
		t.Fatalf("合法种子解析失败: name=%q err=%v", name, err)
	}

	// 路径分隔符与控制字符会被清理
	evil := []byte("d4:infod4:name6:a/../b6:lengthi1eee")
	name, err = ValidateTorrent(evil)
	if err != nil || strings.ContainsAny(name, `/\`) {
		t.Fatalf("非法名称未被清理: name=%q err=%v", name, err)
	}

	for _, bad := range [][]byte{
		nil,
		[]byte("not bencode"),
		[]byte("d4:name4:testee"),
		[]byte("d4:infod4:name4:test"),
		[]byte("l4:infod4:name4:testee"),
	} {
		if _, err := ValidateTorrent(bad); err == nil {
			t.Fatalf("非法种子应被拒绝: %q", string(bad))
		}
	}
}

func TestMagnetInfoHash(t *testing.T) {
	hexHash := strings.Repeat("ab", 20)
	if got := magnetInfoHash("magnet:?xt=urn:btih:" + hexHash + "&dn=x"); got != hexHash {
		t.Fatalf("hex info hash 提取失败: %q", got)
	}
	if got := magnetInfoHash("magnet:?dn=x"); got != "" {
		t.Fatalf("无 xt 应返回空: %q", got)
	}
}

func TestConvertAria2StatusSingleAndFolder(t *testing.T) {
	// 单文件 HTTP
	single := &aria2StatusResult{
		GID: "g1", Status: "active", Dir: "/downloads",
		TotalLength: "100", CompletedLength: "40",
		Files: []aria2File{{Path: "/downloads/file.iso", Length: "100", CompletedLength: "40", Selected: "true"}},
	}
	st := convertAria2Status(single)
	if st.Name != "file.iso" || st.IsDir || len(st.Files) != 1 || st.Progress != 40 || st.CurrentFile != "file.iso" {
		t.Fatalf("单文件状态转换异常: %+v", st)
	}

	// 多文件种子
	multi := &aria2StatusResult{
		GID: "g2", Status: "complete", Dir: "/downloads",
		TotalLength: "30", CompletedLength: "30",
		Files: []aria2File{
			{Path: `\downloads\Tor\a.txt`, Length: "10", CompletedLength: "10", Selected: "true"},
			{Path: `/downloads/Tor/sub/b.txt`, Length: "20", CompletedLength: "20", Selected: "true"},
			{Path: `/downloads/Tor/skip.bin`, Length: "5", CompletedLength: "0", Selected: "false"},
		},
		Bittorrent: &struct {
			Info struct {
				Name string `json:"name"`
			} `json:"info"`
		}{},
	}
	multi.Bittorrent.Info.Name = "Tor"
	st = convertAria2Status(multi)
	if !st.IsDir || st.Name != "Tor" || st.State != StateCompleted || st.Progress != 100 || len(st.Files) != 2 {
		t.Fatalf("多文件状态转换异常: %+v", st)
	}
	rels := map[string]bool{}
	for _, f := range st.Files {
		if !strings.HasPrefix(normalizeSlash(f.Path), "/downloads/Tor/") {
			t.Fatalf("文件路径异常: %q", f.Path)
		}
		rels[f.RelPath] = true
	}
	if !rels["a.txt"] || !rels["sub/b.txt"] {
		t.Fatalf("相对路径计算异常: %v", rels)
	}

	// 错误码文案
	errStatus := &aria2StatusResult{GID: "g3", Status: "error", ErrorCode: "9"}
	st = convertAria2Status(errStatus)
	if st.State != StateError || !strings.Contains(st.Error, "磁盘空间不足") {
		t.Fatalf("错误状态转换异常: %+v", st)
	}
}

func TestConfigSupportAndValidation(t *testing.T) {
	aria := Config{Downloader: DownloaderAria2, Aria2RPCURL: "http://127.0.0.1:6800/jsonrpc"}
	if err := aria.Validate(); err != nil {
		t.Fatalf("合法 aria2 配置校验失败: %v", err)
	}
	if !aria.Supports(SourceHTTP) || !aria.Supports(SourceMagnet) || !aria.Supports(SourceTorrent) {
		t.Fatal("aria2 应支持全部来源类型")
	}
	qb := Config{Downloader: DownloaderQBittorrent, QBittorrentURL: "http://127.0.0.1:8080"}
	if err := qb.Validate(); err != nil {
		t.Fatalf("合法 qBittorrent 配置校验失败: %v", err)
	}
	if qb.Supports(SourceHTTP) || !qb.Supports(SourceMagnet) || !qb.Supports(SourceTorrent) {
		t.Fatal("qBittorrent 应支持磁力与种子、不支持 HTTP")
	}
	bad := Config{Downloader: DownloaderAria2, Aria2RPCURL: "ftp://x"}
	if err := bad.Validate(); err == nil {
		t.Fatal("非法协议应校验失败")
	}
}
