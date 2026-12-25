package toolsapi

import (
	"crypto/md5"
	"crypto/rand"
)

const (
	saltChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789./"
	saltLen   = 8
	apr1Chars = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	apr1Magic = "$apr1$"
)

type Random interface{ Salt() string }

type CryptoRandom struct{}

func (CryptoRandom) Salt() string {
	b := make([]byte, saltLen)
	rand.Read(b)
	for i := range b {
		b[i] = saltChars[b[i]&63]
	}
	return string(b)
}

func apr1(password, salt string) string {
	pw, sl := []byte(password), []byte(salt)
	inner := md5.Sum([]byte(password + salt + password))
	h := md5.New()
	h.Write(pw)
	h.Write([]byte(apr1Magic))
	h.Write(sl)
	for left := len(pw); left > 0; left -= 16 {
		h.Write(inner[:min(16, left)])
	}
	for i := len(pw); i > 0; i >>= 1 {
		if i&1 == 1 {
			h.Write([]byte{0})
		} else {
			h.Write(pw[:1])
		}
	}
	sum := h.Sum(nil)
	for i := range 1000 {
		h.Reset()
		if i&1 == 1 {
			h.Write(pw)
		} else {
			h.Write(sum)
		}
		if i%3 != 0 {
			h.Write(sl)
		}
		if i%7 != 0 {
			h.Write(pw)
		}
		if i&1 == 1 {
			h.Write(sum)
		} else {
			h.Write(pw)
		}
		sum = h.Sum(sum[:0])
	}
	out := []byte(apr1Magic + salt + "$")
	put := func(v uint, n int) {
		for range n {
			out = append(out, apr1Chars[v&0x3f])
			v >>= 6
		}
	}
	for _, g := range [][3]int{{0, 6, 12}, {1, 7, 13}, {2, 8, 14}, {3, 9, 15}, {4, 10, 5}} {
		put(uint(sum[g[0]])<<16|uint(sum[g[1]])<<8|uint(sum[g[2]]), 4)
	}
	put(uint(sum[11]), 2)
	return string(out)
}
