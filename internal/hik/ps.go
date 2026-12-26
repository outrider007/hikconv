package hik

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
)

// ID paketů MPEG-PS, které nás zajímají.
const (
	idEnd      = 0xB9
	idPack     = 0xBA
	idSystem   = 0xBB
	idMap      = 0xBC
	idPrivate  = 0xBD
	idPadding  = 0xBE
	idPrivate2 = 0xBF
	idAudio    = 0xC0
	idVideo    = 0xE0
)

// errTruncated znamená, že soubor skončil uprostřed paketu.
var errTruncated = errors.New("truncated packet")

type packet struct {
	id   byte   // 0, pokud soubor skončil dřív, než šlo typ poznat
	data []byte // celý paket včetně hlavičky
	body int    // začátek obsahu PES; 0, pokud hlavička PES chybí nebo není celá

	pts    int64 // čas, podle kterého jdou pakety za sebou: DTS, a když chybí, PTS
	hasPTS bool
}

func (p *packet) payload() []byte { return p.data[p.body:] }

// parsePES najde obsah a PTS. Vrací false, když hlavička není platná nebo celá.
func (p *packet) parsePES() bool {
	d := p.data
	if len(d) < 9 || d[6]>>6 != 2 || len(d) < 9+int(d[8]) {
		return false
	}
	p.body = 9 + int(d[8])
	for _, t := range p.timestamps() {
		p.pts, p.hasPTS = readTime(t), true
	}
	return true
}

// timestamps vrátí místa v hlavičce PES, kde leží PTS a případně za ním DTS.
func (p *packet) timestamps() [][]byte {
	d := p.data
	switch {
	case p.body == 0 || d[7]&0x80 == 0 || d[8] < 5:
		return nil
	case d[7]&0x40 == 0 || d[8] < 10:
		return [][]byte{d[9:14]}
	}
	return [][]byte{d[9:14], d[14:19]}
}

// shiftTime posune časové značky zapsané v paketu.
func (p *packet) shiftTime(delta int64) {
	if delta%ptsModulo == 0 {
		return
	}
	for _, t := range p.timestamps() {
		writeTime(t, ((readTime(t)+delta)%ptsModulo+ptsModulo)%ptsModulo)
	}
}

func readTime(b []byte) int64 {
	return int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
}

func writeTime(b []byte, v int64) {
	b[0] = b[0]&0xF1 | byte(v>>30&7)<<1
	b[1], b[2] = byte(v>>22), byte(v>>15)<<1|b[2]&1
	b[3], b[4] = byte(v>>7), byte(v)<<1|b[4]&1
}

// takeScrambling vrátí scrambling_control a v paketu ho vynuluje.
func (p *packet) takeScrambling() byte {
	sc := p.data[6] >> 4 & 3
	p.data[6] &^= 0x30
	return sc
}

type psReader struct {
	br      *bufio.Reader
	skipped int64 // nečekané bajty, které se musely přeskočit
}

func (r *psReader) skip(n int) {
	n, _ = r.br.Discard(n)
	r.skipped += int64(n)
}

func newPSReader(r io.Reader) *psReader {
	// Buffer musí pojmout největší možný PES (6 + 65535 B).
	return &psReader{br: bufio.NewReaderSize(r, 128<<10)}
}

// peek vrací nejvýš n bajtů. Méně jich vrátí jen na konci souboru, a to bez chyby.
func (r *psReader) peek(n int) ([]byte, error) {
	b, err := r.br.Peek(n)
	if err == io.EOF {
		err = nil
	}
	return b, err
}

// next vrací další paket, který patří na výstup, nebo privátní s čarami VCA; ostatní přeskakuje. Na konci
// vrací io.EOF, nebo errTruncated spolu s tím, co z posledního paketu zbylo.
func (r *psReader) next(ctx context.Context) (packet, error) {
	for {
		if err := ctx.Err(); err != nil {
			return packet{}, err
		}
		h, err := r.peek(14)
		if err != nil {
			return packet{}, err
		}
		if len(h) < 4 {
			if len(h) > 0 && bytes.HasPrefix([]byte{0, 0, 1}, h) {
				return packet{}, errTruncated
			}
			return packet{}, io.EOF
		}
		if !bytes.HasPrefix(h, []byte{0, 0, 1}) || h[3] < idEnd {
			if err := r.resync(); err != nil {
				return packet{}, err
			}
			continue
		}

		id := h[3]
		var size int
		switch {
		case id == idEnd:
			r.br.Discard(4)
			continue
		case id == idPack && len(h) < 14, id != idPack && len(h) < 6:
			return packet{id: id}, errTruncated
		case id == idPack:
			if h[4]>>6 != 1 { // není to hlavička MPEG-2
				r.skip(3)
				continue
			}
			size = 14 + int(h[13]&7)
		default:
			size = 6 + int(h[4])<<8 + int(h[5])
		}

		b, err := r.peek(size)
		if err != nil {
			return packet{}, err
		}
		truncated := len(b) < size
		p := packet{id: id, data: b}
		isPES := id == idAudio || id == idVideo
		if isPES && !p.parsePES() && (!truncated || len(b) > 6 && b[6]>>6 != 2) {
			r.skip(3)
			continue
		}
		if !isPES && id != idPack && id != idMap && !truncated {
			switch id {
			case idPrivate:
				p.data = bytes.Clone(b)
				r.br.Discard(size)
				if p.parsePES() {
					return p, nil
				}
			case idSystem, idPadding, idPrivate2:
				r.br.Discard(size)
			default:
				r.skip(size) // v nahrávkách se nevyskytuje, nejspíš poškozená hlavička
			}
			continue
		}
		p.data = bytes.Clone(b) // b platí jen do dalšího čtení
		if truncated {
			return p, errTruncated
		}
		r.br.Discard(size)
		return p, nil
	}
}

// resync zahodí část nečekaných bajtů. Pokaždé se posune aspoň o jeden bajt:
// platný začátek na aktuální pozici by next přijal a resync by nevolal.
func (r *psReader) resync() error {
	const window = 4096
	w, err := r.peek(window)
	if err != nil {
		return err
	}
	for i := 1; i+4 <= len(w); i++ {
		if w[i] != 0 || w[i+1] != 0 || w[i+2] != 1 {
			continue
		}
		switch w[i+3] {
		case idPack, idMap, idPrivate, idAudio, idVideo:
			r.skip(i)
			return nil
		}
	}
	if len(w) < window {
		r.skip(len(w))
		return io.EOF
	}
	r.skip(len(w) - 3) // startkód může přesahovat přes konec okna
	return nil
}

// probe najde první mapu proudů s obrazem, bez ní aspoň čitelné SPS z H.264.
func probe(r io.Reader) Codec {
	in := newPSReader(io.LimitReader(r, probeLimit))
	in.br.Discard(headerSize)
	for {
		p, err := in.next(context.Background())
		if err != nil {
			return H265
		}
		if t, ok := streamType(p.data, idVideo); p.id == idMap && ok {
			if f := formatOf(t); f != nil {
				return f.codec
			}
			return H265
		}
		if p.id == idVideo && p.body > 0 && p.data[6]&0x30 == 0 {
			if b := p.payload(); startCode(b) > 0 && len(b) > startCode(b) && b[startCode(b)]&0x9F == avcSPS {
				return H264
			}
		}
	}
}

// streamType najde v program stream map (0xBC) typ proudu s daným ID.
func streamType(d []byte, id byte) (byte, bool) {
	if len(d) < 10 {
		return 0, false
	}
	i := 10 + int(d[8])<<8 + int(d[9]) // za program_stream_info
	for i += 2; i+4 <= len(d)-4; {     // za délkou mapy; poslední 4 B jsou CRC
		if d[i+1] == id {
			return d[i], true
		}
		i += 4 + int(d[i+2])<<8 + int(d[i+3])
	}
	return 0, false
}
