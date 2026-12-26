package hik

import (
	"bytes"
	"crypto/aes"
	"os"
)

// Codec je formát obrazu v nahrávce, pojmenovaný stejně jako v ffmpeg.
type Codec string

const (
	H264 Codec = "h264"
	H265 Codec = "hevc"
)

// probeLimit stačí na několik klíčových snímků; mapa proudů je před každým z nich.
const probeLimit = 32 << 20

// Probe zjistí formát obrazu ze začátku nahrávky. Když to nejde, počítá s H.265.
func Probe(path string) Codec {
	if Check(path) != nil {
		return H265
	}
	f, err := os.Open(path)
	if err != nil {
		return H265
	}
	defer f.Close()
	return probe(f)
}

// verdict říká, co o klíči prozradil první odšifrovaný blok NAL.
type verdict int

const (
	keyUnknown verdict = iota
	keyFits
	keyWrong
)

// format popisuje, čím se od sebe H.264 a H.265 při čtení liší.
type format struct {
	codec  Codec
	header int // délka hlavičky NAL
	clear  int // kolik z ní zůstává v šifrované NAL čitelné

	unitType      func(header byte) byte
	valid         func(head []byte) bool
	slice         func(t byte) bool
	key           func(t byte) bool // řez klíčového snímku
	params        func(t byte) bool // jednotka, bez které dekódování nemůže začít
	startsPicture func(t byte) bool // jiná jednotka než řez, která za řezem zahajuje nový snímek
}

var hevc = &format{
	codec: H265, header: 2, clear: 2,
	unitType: func(h byte) byte { return h >> 1 & 63 },
	// forbidden_zero_bit = 0, nuh_layer_id = 0, temporal_id_plus1 > 0.
	valid:  func(h []byte) bool { return h[0]&0x81 == 0 && h[1]&0xF8 == 0 && h[1]&7 != 0 },
	slice:  func(t byte) bool { return t < 32 },
	key:    func(t byte) bool { return t >= 16 && t <= 23 },
	params: func(t byte) bool { return t == nalVPS },
	startsPicture: func(t byte) bool {
		return t >= 32 && t <= 35 || t == 39 || t >= 41 && t <= 44 || t >= 48 && t <= 55
	},
}

// V H.264 je na rozdíl od H.265 zašifrovaná i hlavička NAL.
var avc = &format{
	codec: H264, header: 1, clear: 0,
	unitType:      func(h byte) byte { return h & 31 },
	valid:         func(h []byte) bool { return h[0]&0x80 == 0 && h[0]&31 >= 1 && h[0]&31 <= 20 },
	slice:         func(t byte) bool { return t >= 1 && t <= 5 },
	key:           func(t byte) bool { return t == avcIDR },
	params:        func(t byte) bool { return t == avcSPS },
	startsPicture: func(t byte) bool { return t >= 6 && t <= 9 || t >= 14 && t <= 18 },
}

const (
	nalVPS = 32 // H.265

	avcSlice = 1
	avcIDR   = 5
	avcSEI   = 6
	avcSPS   = 7
	avcPPS   = 8
)

// formatOf vrátí formát podle typu proudu v mapě, u nepodporovaného nil.
func formatOf(streamType byte) *format {
	switch streamType {
	case hevcStreamType:
		return hevc
	case avcStreamType:
		return avc
	}
	return nil
}

// checkVPS ověří klíč podle hlavičky VPS a prvního bloku za ní, které jsou vždy stejné.
func checkVPS(head, block []byte) verdict {
	if head[0] == 0x40 && head[1] == 1 && bytes.HasPrefix(block, []byte{0x0C, 1, 0xFF, 0xFF}) {
		return keyFits
	}
	return keyWrong
}

// checkAVC ověří klíč podle prvního bloku NAL. Její typ je zašifrovaný, proto se musí vědět,
// co se na daném místě čeká: opening znamená první šifrovanou jednotku za mapou proudů,
// tedy SPS, nebo klíčový snímek, když je SPS kratší než blok, a tím pádem čitelné (hasSPS).
func checkAVC(block [aes.BlockSize]byte, opening, hasSPS bool) verdict {
	ref, b := block[0]&0x60 != 0, block[1:]
	forbidden := block[0]&0x80 != 0
	switch t := block[0] & 31; {
	case forbidden:
	case t == avcSPS && ref:
		switch b[0] { // profile_idc
		case 66, 77, 88, 100, 110, 122, 244:
			if b[1]&3 == 0 { // reserved_zero_2bits
				return keyFits
			}
		}
	case t == avcIDR && ref && hasSPS:
		// first_mb_in_slice = 0 a slice_type I (7 nebo 2)
		if b[0] == 0x88 || b[0]&0xF0 == 0xB0 {
			return keyFits
		}
	case t == avcSlice || t == avcSEI || t == avcPPS:
		return keyUnknown
	}
	if opening {
		return keyWrong
	}
	return keyUnknown
}
