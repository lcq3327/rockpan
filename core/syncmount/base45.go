// Package syncmount 实现桌面端到移动端的二维码网盘同步挂载加密协议（离线 PIN 直传单码/分片 + 局域网一次性加密拉取）。
package syncmount

import (
	"errors"
	"strings"
)

// RFC 9285 Base45 字符表（纯大写 QR Alphanumeric 模式，密度高于 Base64 约 30%）。
const base45Charset = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $%*+-./:"

var base45Index = func() [128]int8 {
	var tbl [128]int8
	for i := range tbl {
		tbl[i] = -1
	}
	for i := 0; i < len(base45Charset); i++ {
		tbl[base45Charset[i]] = int8(i)
	}
	return tbl
}()

// ErrInvalidBase45 表示输入字符串包含非法 Base45 字符或长度/数值溢出。
var ErrInvalidBase45 = errors.New("syncmount: 非法 Base45 编码数据")

// EncodeBase45 将字节序列编码为 RFC 9285 Base45 字符串。
func EncodeBase45(src []byte) string {
	if len(src) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow((len(src)*3 + 1) / 2)
	for i := 0; i < len(src); i += 2 {
		if i+1 < len(src) {
			n := int(src[i])<<8 | int(src[i+1])
			c := n % 45
			n /= 45
			d := n % 45
			e := n / 45
			b.WriteByte(base45Charset[c])
			b.WriteByte(base45Charset[d])
			b.WriteByte(base45Charset[e])
		} else {
			n := int(src[i])
			c := n % 45
			d := n / 45
			b.WriteByte(base45Charset[c])
			b.WriteByte(base45Charset[d])
		}
	}
	return b.String()
}

// DecodeBase45 将 RFC 9285 Base45 字符串还原为字节序列。
func DecodeBase45(s string) ([]byte, error) {
	if len(s) == 0 {
		return nil, nil
	}
	if len(s)%3 == 1 {
		return nil, ErrInvalidBase45
	}
	out := make([]byte, 0, (len(s)/3)*2+1)
	lookup := func(ch byte) (int, bool) {
		if ch >= 128 {
			return 0, false
		}
		v := base45Index[ch]
		if v < 0 {
			return 0, false
		}
		return int(v), true
	}
	for i := 0; i < len(s); i += 3 {
		if i+2 < len(s) {
			c, ok1 := lookup(s[i])
			d, ok2 := lookup(s[i+1])
			e, ok3 := lookup(s[i+2])
			if !ok1 || !ok2 || !ok3 {
				return nil, ErrInvalidBase45
			}
			n := c + d*45 + e*45*45
			if n > 0xFFFF {
				return nil, ErrInvalidBase45
			}
			out = append(out, byte(n>>8), byte(n&0xFF))
		} else {
			c, ok1 := lookup(s[i])
			d, ok2 := lookup(s[i+1])
			if !ok1 || !ok2 {
				return nil, ErrInvalidBase45
			}
			n := c + d*45
			if n > 0xFF {
				return nil, ErrInvalidBase45
			}
			out = append(out, byte(n))
		}
	}
	return out, nil
}
