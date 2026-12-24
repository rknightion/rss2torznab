package unit3d

import (
	"bytes"
	"crypto/sha1" // #nosec G505 -- the BitTorrent infohash is defined as SHA-1
	"encoding/hex"
	"errors"
	"math"
	"strconv"
)

// maxDepth bounds nesting so a hostile file cannot exhaust the stack.
const maxDepth = 64

var errBencode = errors.New("not a bencoded torrent")

// infoHash checks that b is a bencoded dictionary with an "info" dictionary and returns the hex
// SHA-1 of the info dictionary's raw bytes. Bytes after the top-level dictionary are ignored.
func infoHash(b []byte) (string, error) {
	d := &bdec{b: b}
	if !d.consume('d') {
		return "", errBencode
	}
	var info []byte
	for {
		if d.pos >= len(d.b) {
			return "", errBencode
		}
		if d.b[d.pos] == 'e' {
			break
		}
		k, err := d.str()
		if err != nil {
			return "", err
		}
		start := d.pos
		if err := d.skip(1); err != nil {
			return "", err
		}
		if bytes.Equal(k, []byte("info")) {
			if d.b[start] != 'd' {
				return "", errBencode
			}
			info = d.b[start:d.pos]
		}
	}
	if info == nil {
		return "", errBencode
	}
	sum := sha1.Sum(info) // #nosec G401 -- the infohash is defined as SHA-1
	return hex.EncodeToString(sum[:]), nil
}

type bdec struct {
	b   []byte
	pos int
}

func (d *bdec) consume(c byte) bool {
	if d.pos < len(d.b) && d.b[d.pos] == c {
		d.pos++
		return true
	}
	return false
}

// digits reads an ASCII digit run up to term and returns its value.
func (d *bdec) digits(term byte, allowNeg bool) (int64, error) {
	neg := allowNeg && d.consume('-')
	ds := d.pos
	for d.pos < len(d.b) && d.b[d.pos] >= '0' && d.b[d.pos] <= '9' {
		d.pos++
	}
	run := d.b[ds:d.pos]
	if len(run) == 0 || len(run) > 18 || (len(run) > 1 && run[0] == '0') || (neg && len(run) == 1 && run[0] == '0') {
		return 0, errBencode
	}
	if !d.consume(term) {
		return 0, errBencode
	}
	n, err := strconv.ParseInt(string(run), 10, 64)
	if err != nil {
		return 0, errBencode
	}
	if neg {
		n = -n
	}
	return n, nil
}

// str reads a length-prefixed byte string.
func (d *bdec) str() ([]byte, error) {
	n, err := d.digits(':', false)
	if err != nil || n < 0 || n > math.MaxInt {
		return nil, errBencode
	}
	length := int(n)
	if length > len(d.b)-d.pos {
		return nil, errBencode
	}
	s := d.b[d.pos : d.pos+length]
	d.pos += length
	return s, nil
}

// skip consumes one value of any type.
func (d *bdec) skip(depth int) error {
	if depth > maxDepth || d.pos >= len(d.b) {
		return errBencode
	}
	switch c := d.b[d.pos]; {
	case c == 'i':
		d.pos++
		_, err := d.digits('e', true)
		return err
	case c >= '0' && c <= '9':
		_, err := d.str()
		return err
	case c == 'l':
		d.pos++
		for {
			if d.pos >= len(d.b) {
				return errBencode
			}
			if d.consume('e') {
				return nil
			}
			if err := d.skip(depth + 1); err != nil {
				return err
			}
		}
	case c == 'd':
		d.pos++
		for {
			if d.pos >= len(d.b) {
				return errBencode
			}
			if d.consume('e') {
				return nil
			}
			if _, err := d.str(); err != nil {
				return err
			}
			if err := d.skip(depth + 1); err != nil {
				return err
			}
		}
	}
	return errBencode
}
