package link

import (
	"crypto/rand"
	"errors"
	"strings"
)

// Crockford base32: no I, L, O or U, so codes are easy to read and type.
const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

const codeLen = 16 // 80 random bits

// NewCode returns a random pairing code such as 7K2M-Q9XD-04TB-HWZ3.
func NewCode() string {
	b := make([]byte, codeLen)
	rand.Read(b)
	for i := range b {
		b[i] = alphabet[b[i]%32]
	}
	return format(string(b))
}

// ParseCode accepts a code however it was typed and returns its standard form.
func ParseCode(s string) (string, error) {
	var out strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch r {
		case '-', ' ', '\t', '\r', '\n':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		if !strings.ContainsRune(alphabet, r) {
			return "", errors.New("the code only contains letters and digits")
		}
		out.WriteRune(r)
	}
	if out.Len() != codeLen {
		return "", errors.New("the code is 16 characters long")
	}
	return format(out.String()), nil
}

func format(s string) string {
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
}
