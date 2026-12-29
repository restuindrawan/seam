package clip

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// EncodeUTF16 makes Windows clipboard text: CRLF line endings, zero-terminated.
func EncodeUTF16(b []byte) []byte {
	s := strings.ReplaceAll(string(b), "\x00", "")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
	var out []byte
	for _, u := range append(utf16.Encode([]rune(s)), 0) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

// DecodeUTF16 reads Windows clipboard text up to its terminating zero.
func DecodeUTF16(b []byte) []byte {
	var u []uint16
	for ; len(b) >= 2; b = b[2:] {
		c := binary.LittleEndian.Uint16(b)
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return []byte(strings.ReplaceAll(string(utf16.Decode(u)), "\r\n", "\n"))
}
