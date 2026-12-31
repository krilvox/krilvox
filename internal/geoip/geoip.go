// Package geoip определяет страну IPv4-адреса по встроенной компактной базе.
// Данные: IP Geolocation by DB-IP (https://db-ip.com), лицензия CC BY 4.0,
// dbip-country-lite. В бинарник попадает только сжатая таблица диапазонов.
package geoip

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"io"
	"net/netip"
	"sync"
)

//go:embed data.bin.gz
var dataGZ []byte

type table struct {
	starts    []uint32
	ends      []uint32
	codes     []byte
	countries []string
}

var (
	once sync.Once
	tbl  *table
)

func load() *table {
	once.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(dataGZ))
		if err != nil {
			return
		}
		data, err := io.ReadAll(zr)
		_ = zr.Close()
		if err != nil || len(data) < 12 || string(data[:4]) != "KGC2" {
			return
		}
		n := int(binary.LittleEndian.Uint32(data[4:8]))
		nc := int(binary.LittleEndian.Uint32(data[8:12]))
		pos := 12
		if pos+nc*2 > len(data) {
			return
		}
		t := &table{
			starts:    make([]uint32, 0, n),
			ends:      make([]uint32, 0, n),
			codes:     make([]byte, 0, n),
			countries: make([]string, nc),
		}
		for i := 0; i < nc; i++ {
			t.countries[i] = string(data[pos : pos+2])
			pos += 2
		}
		var prev uint32
		for i := 0; i < n; i++ {
			gap, used := uvarint(data[pos:])
			if used == 0 {
				return
			}
			pos += used
			ln, used := uvarint(data[pos:])
			if used == 0 || pos+used >= len(data) {
				return
			}
			pos += used
			code := data[pos]
			pos++
			start := prev + gap
			end := start + ln - 1
			t.starts = append(t.starts, start)
			t.ends = append(t.ends, end)
			t.codes = append(t.codes, code)
			prev = end + 1
		}
		if int(nc) > 0 {
			tbl = t
		}
	})
	return tbl
}

func uvarint(b []byte) (uint32, int) {
	var v uint32
	for i := 0; i < len(b) && i < 5; i++ {
		c := b[i]
		v |= uint32(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			return v, i + 1
		}
	}
	return 0, 0
}

// Country возвращает код страны (ISO 3166-1 alpha-2, нижний регистр) для IP.
// Пустая строка — адрес не IPv4 или не найден в базе.
func Country(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	addr = addr.Unmap()
	if !addr.Is4() {
		return ""
	}
	t := load()
	if t == nil || len(t.starts) == 0 {
		return ""
	}
	v := binary.BigEndian.Uint32(addr.AsSlice())
	lo, hi := 0, len(t.starts)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if t.starts[mid] <= v {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if v < t.starts[lo] || v > t.ends[lo] {
		return ""
	}
	c := t.codes[lo]
	if int(c) >= len(t.countries) {
		return ""
	}
	code := t.countries[c]
	if code == "ZZ" || code == "" {
		return ""
	}
	return lowerASCII(code)
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
