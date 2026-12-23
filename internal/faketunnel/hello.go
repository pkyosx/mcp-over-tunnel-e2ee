package faketunnel

import (
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

// Describe says in words what one TLS record shows to someone without a key.
func Describe(rec []byte) string {
	if len(rec) < 5 {
		return fmt.Sprintf("%d stray bytes", len(rec))
	}
	body := rec[5:]
	switch rec[0] {
	case 20:
		return "ChangeCipherSpec (a leftover for old middleboxes, carries nothing)"
	case 21:
		return "alert, readable"
	case 22:
		if s := describeHello(body); s != "" {
			return s
		}
		return fmt.Sprintf("handshake message, %d bytes", len(body))
	case 23:
		return fmt.Sprintf("ciphertext, %d bytes: %s…", len(body), hex.EncodeToString(body[:min(16, len(body))]))
	}
	return fmt.Sprintf("unknown record type %d", rec[0])
}

// reader takes fields off the front; after running short it returns zeros.
type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n int) []byte {
	if n > len(r.b) {
		r.b, r.bad = nil, true
		return make([]byte, n)
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}
func (r *reader) u8() int           { return int(r.take(1)[0]) }
func (r *reader) u16() int          { return int(binary.BigEndian.Uint16(r.take(2))) }
func (r *reader) sub(n int) *reader { return &reader{b: r.take(n)} }

func describeHello(msg []byte) string {
	r := &reader{b: msg}
	kind := r.u8()
	r.take(3) // length
	if kind != 1 && kind != 2 {
		return ""
	}
	r.take(2) // legacy version, always TLS 1.2
	random := r.take(32)
	r.take(r.u8()) // legacy session id
	var b strings.Builder
	line := func(name, value string) { fmt.Fprintf(&b, "\n    %-13s %s", name, value) }
	if kind == 1 {
		b.WriteString("ClientHello, readable")
		line("random", short(random))
		suites := r.sub(r.u16())
		var names []string
		for len(suites.b) > 0 {
			names = append(names, tls.CipherSuiteName(uint16(suites.u16())))
		}
		line("ciphers", strings.Join(names, ", "))
		r.take(r.u8()) // compression methods
	} else {
		b.WriteString("ServerHello, readable")
		line("random", short(random))
		line("cipher", tls.CipherSuiteName(uint16(r.u16())))
		r.take(1)
	}
	exts := r.sub(r.u16())
	for len(exts.b) > 0 {
		id := exts.u16()
		ext := exts.sub(exts.u16())
		switch {
		case id == 0:
			ext.take(3)
			line("server name", string(ext.take(ext.u16())))
		case id == 43:
			if kind == 1 {
				ext = ext.sub(ext.u8())
			}
			var versions []string
			for len(ext.b) > 0 {
				versions = append(versions, tls.VersionName(uint16(ext.u16())))
			}
			line("version", strings.Join(versions, ", "))
		case id == 51:
			if kind == 1 {
				ext = ext.sub(ext.u16())
			}
			for len(ext.b) > 0 {
				group := tls.CurveID(ext.u16())
				key := ext.take(ext.u16())
				line("one-time key", fmt.Sprintf("%s, %d bytes: %s", group, len(key), short(key)))
			}
		}
	}
	if r.bad {
		return ""
	}
	return b.String()
}

func short(b []byte) string { return hex.EncodeToString(b[:min(12, len(b))]) + "…" }
