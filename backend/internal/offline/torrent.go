package offline

import (
	"errors"
	"fmt"
)

// MaxTorrentSize 是允许上传的 .torrent 文件大小上限（2 MiB）。
const MaxTorrentSize = 2 << 20

const maxBencodeDepth = 32

// ValidateTorrent 校验种子文件是否为合法 bencode 编码且包含 info 字典，并返回种子名称（可能为空）。
func ValidateTorrent(data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("种子文件为空")
	}
	if len(data) > MaxTorrentSize {
		return "", fmt.Errorf("种子文件超过 %d MiB 上限", MaxTorrentSize>>20)
	}
	if data[0] != 'd' {
		return "", errors.New("不是合法的种子文件（顶层应为字典）")
	}
	p := &bparser{data: data}
	if _, err := p.parseDictCaptureInfo(); err != nil {
		return "", err
	}
	if p.pos != len(data) {
		return "", errors.New("不是合法的种子文件（包含多余数据）")
	}
	return p.torrentName, nil
}

type bparser struct {
	data        []byte
	pos         int
	depth       int
	hasInfo     bool
	torrentName string
}

func (p *bparser) parseDictCaptureInfo() (int, error) {
	if p.pos >= len(p.data) || p.data[p.pos] != 'd' {
		return 0, errors.New("不是合法的种子文件（顶层应为字典）")
	}
	p.pos++
	p.depth++
	if p.depth > maxBencodeDepth {
		return 0, errors.New("种子文件嵌套层级过深")
	}
	defer func() { p.depth-- }()
	for {
		if p.pos >= len(p.data) {
			return 0, errors.New("种子文件不完整")
		}
		if p.data[p.pos] == 'e' {
			p.pos++
			break
		}
		key, err := p.parseString()
		if err != nil {
			return 0, err
		}
		start := p.pos
		if err := p.parseValue(); err != nil {
			return 0, err
		}
		if key == "info" {
			if p.data[start] != 'd' {
				return 0, errors.New("种子文件 info 字段格式错误")
			}
			p.hasInfo = true
			name, err := parseDictStringField(p.data[start:p.pos], "name")
			if err == nil {
				p.torrentName = cleanTorrentPathPart(name)
			}
		}
	}
	if !p.hasInfo {
		return 0, errors.New("种子文件缺少 info 字段")
	}
	return p.pos, nil
}

func (p *bparser) parseValue() error {
	if p.pos >= len(p.data) {
		return errors.New("种子文件不完整")
	}
	c := p.data[p.pos]
	switch {
	case c == 'i':
		p.pos++
		start := p.pos
		for p.pos < len(p.data) && p.data[p.pos] != 'e' {
			p.pos++
		}
		if p.pos >= len(p.data) || p.pos == start {
			return errors.New("种子文件整数格式错误")
		}
		p.pos++
		return nil
	case c == 'l':
		p.pos++
		p.depth++
		if p.depth > maxBencodeDepth {
			return errors.New("种子文件嵌套层级过深")
		}
		defer func() { p.depth-- }()
		for {
			if p.pos >= len(p.data) {
				return errors.New("种子文件列表不完整")
			}
			if p.data[p.pos] == 'e' {
				p.pos++
				return nil
			}
			if err := p.parseValue(); err != nil {
				return err
			}
		}
	case c == 'd':
		p.pos++
		p.depth++
		if p.depth > maxBencodeDepth {
			return errors.New("种子文件嵌套层级过深")
		}
		defer func() { p.depth-- }()
		for {
			if p.pos >= len(p.data) {
				return errors.New("种子文件字典不完整")
			}
			if p.data[p.pos] == 'e' {
				p.pos++
				return nil
			}
			if _, err := p.parseString(); err != nil {
				return err
			}
			if err := p.parseValue(); err != nil {
				return err
			}
		}
	default:
		if c >= '0' && c <= '9' {
			_, err := p.parseString()
			return err
		}
		return errors.New("种子文件包含非法字符")
	}
}

func (p *bparser) parseString() (string, error) {
	if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
		return "", errors.New("种子文件字符串格式错误")
	}
	length := 0
	for p.pos < len(p.data) && p.data[p.pos] != ':' {
		c := p.data[p.pos]
		if c < '0' || c > '9' {
			return "", errors.New("种子文件字符串长度格式错误")
		}
		length = length*10 + int(c-'0')
		if length > len(p.data) {
			return "", errors.New("种子文件字符串长度超出范围")
		}
		p.pos++
	}
	if p.pos >= len(p.data) || p.data[p.pos] != ':' {
		return "", errors.New("种子文件字符串格式错误")
	}
	p.pos++
	if p.pos+length > len(p.data) {
		return "", errors.New("种子文件不完整")
	}
	s := string(p.data[p.pos : p.pos+length])
	p.pos += length
	return s, nil
}

// parseDictStringField 从一段字典的 bencode 数据中读取顶层字符串字段。
func parseDictStringField(dict []byte, field string) (string, error) {
	p := &bparser{data: dict}
	if len(dict) == 0 || dict[0] != 'd' {
		return "", errors.New("不是字典")
	}
	p.pos++
	for p.pos < len(dict) {
		if dict[p.pos] == 'e' {
			p.pos++
			break
		}
		key, err := p.parseString()
		if err != nil {
			return "", err
		}
		start := p.pos
		if err := p.parseValue(); err != nil {
			return "", err
		}
		if key == field && start < p.pos && dict[start] >= '0' && dict[start] <= '9' {
			sp := &bparser{data: dict[start:p.pos]}
			return sp.parseString()
		}
	}
	return "", errors.New("字段不存在")
}
