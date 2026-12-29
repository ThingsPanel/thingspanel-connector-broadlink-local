package main

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"sync/atomic"
)

func checksum(p []byte) uint16 {
	s := uint16(0xbeaf)
	for _, v := range p {
		s += uint16(v)
	}
	return s
}
func crypt(key, p []byte, enc bool) []byte {
	b, _ := aes.NewCipher(key)
	iv, _ := hex.DecodeString("562e17996d093d28ddb3ba695a2e6f58")
	o := make([]byte, len(p))
	if enc {
		cipher.NewCBCEncrypter(b, iv).CryptBlocks(o, p)
	} else {
		cipher.NewCBCDecrypter(b, iv).CryptBlocks(o, p)
	}
	return o
}
func main() {
	var changed atomic.Bool
	go func() {
		http.HandleFunc("/change", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" {
				w.WriteHeader(405)
				return
			}
			changed.Store(true)
			w.WriteHeader(200)
		})
		if e := http.ListenAndServe("127.0.0.1:8080", nil); e != nil {
			log.Fatal(e)
		}
	}()
	initial, _ := hex.DecodeString("097628343fe99e23765c1513accf8b02")
	sessionKey := []byte("1234567890abcdef")
	c, e := net.ListenUDP("udp4", &net.UDPAddr{Port: 80})
	if e != nil {
		log.Fatal(e)
	}
	for {
		buf := make([]byte, 2048)
		n, peer, e := c.ReadFromUDP(buf)
		if e != nil {
			log.Fatal(e)
		}
		if n < 72 || (n-56)%16 != 0 {
			continue
		}
		buf = buf[:n]
		cmd := binary.LittleEndian.Uint16(buf[0x26:])
		key := sessionKey
		if cmd == 0x65 {
			key = initial
		}
		want := binary.LittleEndian.Uint16(buf[0x20:])
		buf[0x20] = 0
		buf[0x21] = 0
		if checksum(buf) != want || binary.LittleEndian.Uint16(buf[0x24:]) != 0x947a || hex.EncodeToString(buf[0x2a:0x30]) != "ffeeddccbbaa" {
			continue
		}
		p := crypt(key, buf[0x38:], false)
		if checksum(p) != binary.LittleEndian.Uint16(buf[0x34:]) {
			continue
		}
		out := make([]byte, 32)
		switch cmd {
		case 0x65:
			binary.LittleEndian.PutUint32(out, 0x1234)
			copy(out[4:], sessionKey)
		case 0x6a:
			if binary.LittleEndian.Uint32(buf[0x30:]) != 0x1234 {
				continue
			}
			switch p[0] {
			case 1:
				out[4] = 1
			case 8:
				out[5] = 0x34
				out[6] = 0x12
				if changed.Load() {
					out[5] = 0x78
					out[6] = 0x56
				}
			default:
				continue
			}
		default:
			continue
		}
		h := append([]byte{}, buf[:0x38]...)
		binary.LittleEndian.PutUint16(h[0x26:], cmd+1)
		binary.LittleEndian.PutUint32(h[0x30:], 0x1234)
		binary.LittleEndian.PutUint16(h[0x34:], checksum(out))
		h = append(h, crypt(key, out, true)...)
		binary.LittleEndian.PutUint16(h[0x20:], checksum(h))
		c.WriteToUDP(h, peer)
	}
}
