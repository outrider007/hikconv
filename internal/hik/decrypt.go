package hik

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"io"
	"os"
	"slices"
	"sync/atomic"
)

const (
	headerSize     = 40
	hevcStreamType = 0x24
	avcStreamType  = 0x1B
	alawStreamType = 0x90
	ulawStreamType = 0x91
	encryptedLimit = 4096     // kolik bajtů NAL za její hlavičkou se šifruje
	maxPending     = 64 << 20 // strop paměti pro jeden rozpracovaný snímek
	ptsModulo      = 1 << 33

	minGap       = 90000 / 2  // kratší mezera mezi snímky může být běžné kolísání
	maxBack      = 90000 / 20 // o kolik se čas může vrátit, než se to bere jako skok
	defaultStep  = 90000 / 20 // rozestup snímků, dokud není známý skutečný
	audioSlack   = 2 * 90000  // o kolik se zvuk může lišit od obrazu nebo předchozího zvuku
	ticksPerByte = 90000 / 8000.0

	maxWrongKeys = 3 // kolikrát smí klíč nesedět, než je jisté, že je špatný on, a ne data
)

var magic = []byte("IMKH")

// IsRecording rychle zjistí podle hlavičky, zda jde o nahrávku z Hikvision.
func IsRecording(path string) bool { return Check(path) == nil }

// Check vrátí nil u nahrávky, ErrNotHikvision u jiného souboru a jinou chybu, když
// soubor nejde přečíst, takže se neví, co v něm je.
func Check(path string) error {
	// Otevření pojmenované roury by mohlo čekat donekonečna.
	if fi, err := os.Stat(path); err != nil {
		return err
	} else if !fi.Mode().IsRegular() {
		return ErrNotHikvision
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := make([]byte, len(magic))
	if _, err := io.ReadFull(f, h); err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	if !bytes.Equal(h, magic) {
		return ErrNotHikvision
	}
	return nil
}

// Decrypt zapíše na w nahrávku bez šifrování a bez privátních dat. Výstup začíná
// prvním snímkem s VPS, u H.264 s SPS; bez něj se předchozí obraz stejně nedá dekódovat.
// Při chybě může být na w neúplný výstup; při chybě klíče tam není nic.
func Decrypt(ctx context.Context, r io.Reader, w io.Writer, opts Options) (Stats, error) {
	in := newPSReader(r)
	header := make([]byte, headerSize)
	if _, err := io.ReadFull(in.br, header); err == io.EOF || err == io.ErrUnexpectedEOF {
		return Stats{}, ErrNotHikvision
	} else if err != nil {
		return Stats{}, err
	}
	if !bytes.HasPrefix(header, magic) {
		return Stats{}, ErrNotHikvision
	}

	d := &decrypter{out: bufio.NewWriterSize(w, 256<<10), header: header, format: hevc, frames: opts.Frames}
	if opts.Key != "" {
		k := make([]byte, aes.BlockSize)
		copy(k, opts.Key)
		block, err := aes.NewCipher(k)
		if err != nil {
			return Stats{}, err
		}
		d.block = block
	}

	for d.err == nil {
		p, err := in.next(ctx)
		switch err {
		case nil:
			d.packet(p)
		case io.EOF:
			d.stats.Skipped += in.skipped
			d.finish()
			return d.result()
		case errTruncated:
			d.stats.Skipped += in.skipped
			d.finishTruncated(p)
			return d.result()
		default:
			return d.stats, err
		}
	}
	return d.stats, d.err
}

// decrypter drží pakety rozpracovaného snímku, dokud nezačne další snímek.
// Díky tomu jde odšifrovat bloky přesahující mezi pakety a zahodit useknutý konec.
type decrypter struct {
	out    *bufio.Writer
	header []byte // nezapsaná hlavička IMKH, po zapsání nil
	block  cipher.Block
	format *format
	mapped bool          // formát je z mapy proudů, ne jen odhadnutý
	frames *atomic.Int64 // viz Options.Frames
	err    error         // první chyba; další práce už nemá smysl

	pending     []packet
	pendingSize int
	pic         picture
	nal         nal

	// Řada nul těsně před aktuální pozicí v nešifrovaném videu a místo, kde začala.
	// Startkód totiž může přesahovat mezi pakety.
	zeros, zerosPacket, zerosOffset int

	started bool           // výstup už začal snímkem s VPS nebo SPS
	slices  [2]map[int]int // kolik P/B snímků [0] a klíčových snímků [1] mělo daný počet řezů
	lead    int64          // PTS prvního snímku v souboru, i když se na výstup nedostal
	hasLead bool
	stats   Stats

	keyOK     bool // klíč už aspoň jednou seděl
	wrongKeys int  // kolikrát nesedělo, než poprvé seděl
	opening   bool // od mapy proudů ještě nepřišla šifrovaná NAL, podle které jde klíč ověřit
	nonsense  bool // odšifrovaná NAL v H.264 neměla platnou hlavičku
	audioOff  bool // podle mapy proudů zvuk není G.711

	rules    []Shape // poslední přečtené čáry VCA
	hasRules bool

	// Časy na výstupu. Od časů v nahrávce se liší o shift, a to jen po skoku zpět.
	shift    int64
	lastPTS  int64 // poslední snímek
	hasPTS   bool
	nextPTS  int64 // snímek za ním; zvuk mezi nimi může být až do tohoto času
	seenPTS  int64 // poslední čas obrazu v nahrávce, i když se na výstup nedostal
	audioEnd int64 // konec posledního zvukového paketu
	hasAudio bool
	// Čas zvuku proti obrazu na výstupu navíc k shift. Některé nahrávky ho mají posunutý o 2^31.
	audioShift int64
	ticks      int64
	recent     [15]int64 // poslední rozestupy snímků
	steps      int       // počet všech rozestupů
}

// picture je rozpracovaný snímek (access unit). Začíná v prvním paketu pending,
// před ním můžou být jen pack header a stream map.
type picture struct {
	active    bool
	offset    int // kde v obsahu prvního paketu snímek začíná (jinde než na 0 jen u nešifrovaného videa)
	slices    int
	hasFirst  bool // obsahuje řez s first_slice_segment_in_pic_flag
	hasParams bool // obsahuje VPS, u H.264 SPS
	encrypted bool
	key       bool // klíčový snímek (IRAP)
	pts       int64
	hasPTS    bool
}

// nal je rozpracovaná jednotka NAL.
type nal struct {
	active    bool
	encrypted bool
	known     bool // typ a příslušnost ke snímku už jsou zpracované
	packet    int  // index paketu v pending, kde NAL začíná
	offset    int  // pozice startkódu v obsahu paketu

	head  [3]byte // hlavička a první bajt obsahu
	nhead int

	done   int // odšifrované bajty
	buf    [aes.BlockSize]byte
	nbuf   int
	pieces [][]byte // místa v paketech, odkud pocházejí bajty v buf
}

func (d *decrypter) packet(p packet) {
	switch p.id {
	case idMap:
		if t, ok := streamType(p.data, idVideo); ok {
			// Formát určuje první mapa, stejně jako v Probe. Podle něj je zvolený název i značka výstupu.
			f, written := formatOf(t), d.header == nil
			switch {
			case f == nil && !written:
				d.err = ErrUnsupportedCodec
				return
			case f == nil:
			case f != d.format && (d.mapped || written):
				d.err = ErrCodecChanged
				return
			default:
				d.format, d.mapped = f, true
			}
		}
		d.opening = true
		if t, ok := streamType(p.data, idAudio); ok {
			d.audioOff = t != alawStreamType && t != ulawStreamType
			if d.audioOff {
				d.stats.AudioType = t
			}
		}
		d.push(p)
	case idPrivate:
		if p.takeScrambling() != 0 {
			d.stats.LockedPrivate++
			return
		}
		if shapes, found, ok := parseRules(p.payload()); ok {
			d.rules, d.hasRules = shapes, true
		} else if found {
			d.stats.BadRules++
		}
	case idAudio:
		if d.audioOff { // ffmpeg by neznámý zvuk vydával za G.711 a vznikl by šum
			d.stats.UnsupportedAudio++
			return
		}
		if d.checkScrambling(&p) {
			b := p.payload()
			for ; len(b) >= aes.BlockSize; b = b[aes.BlockSize:] {
				d.block.Decrypt(b, b)
			}
		}
		d.push(p)
	case idVideo:
		d.video(p)
	default:
		d.push(p)
	}
	if d.pendingSize > maxPending {
		// Takhle velký snímek neexistuje, data jsou poškozená. Pokračuje se od dalšího VPS.
		d.stats.Skipped += int64(d.pendingSize)
		d.drop()
		d.started = false
	}
}

func (d *decrypter) push(p packet) {
	d.pending = append(d.pending, p)
	d.pendingSize += p.memory()
}

// memory započítává i režii, aby strop platil i pro záplavu drobných paketů.
func (p *packet) memory() int { return len(p.data) + 100 }

// checkScrambling vrátí, zda je paket šifrovaný, a vynuluje v něm příznak.
func (d *decrypter) checkScrambling(p *packet) bool {
	if p.takeScrambling() == 0 {
		return false
	}
	d.stats.Encrypted = true
	if d.block == nil {
		d.err = ErrMissingKey
	}
	return d.err == nil
}

func (d *decrypter) video(p packet) {
	encrypted := d.checkScrambling(&p)
	if d.err != nil {
		return
	}
	b := p.payload()
	if n := startCode(b); n > 0 && n < len(b) && !encrypted && !d.mapped && d.header != nil && b[n]&0x9F == avcSPS {
		d.format = avc // chybí mapa proudů; v H.265 taková hlavička být nemůže
	}
	if p.hasPTS {
		d.seenPTS = p.pts
		if !d.hasLead {
			d.lead, d.hasLead = p.pts, true
		}
	}
	d.push(p)

	if !encrypted {
		if d.nal.encrypted {
			d.endNAL()
		}
		d.scanClear(b)
		return
	}
	d.zeros = 0
	// Uvnitř šifrovaných dat se startkód může objevit náhodou, proto platí jen na začátku.
	if n := d.nalStart(b, true); n > 0 {
		d.endNAL() // může zapsat předchozí snímek a posunout pending
		d.beginNAL(true, len(d.pending)-1, 0)
		b = b[n:]
	}
	if d.nal.encrypted {
		d.feedEncrypted(b)
	}
}

// scanClear hledá NAL v nešifrovaném videu. Bajty nemění.
func (d *decrypter) scanClear(b []byte) {
	for i, c := range b {
		if n := &d.nal; n.active && n.nhead < d.format.header+1 {
			n.head[n.nhead] = c
			n.nhead++
			if h := d.format.header; n.nhead == h+1 || n.nhead == h && !d.format.slice(d.unitType()) {
				d.nalKnown(n.head[h])
			}
		}
		switch {
		case c == 0:
			if d.zeros == 0 {
				d.zerosPacket, d.zerosOffset = len(d.pending)-1, i
			}
			d.zeros++
			continue
		case c == 1 && d.zeros >= 2:
			d.beginNAL(false, d.zerosPacket, d.zerosOffset)
		}
		d.zeros = 0
	}
}

func (d *decrypter) feedEncrypted(b []byte) {
	n := &d.nal
	clear := d.format.clear
	for len(b) > 0 && n.nhead < clear {
		n.head[n.nhead] = b[0]
		n.nhead++
		b = b[1:]
	}
	if clear > 0 && n.nhead == clear && !d.format.slice(d.unitType()) {
		d.nalKnown(0)
	}
	for len(b) > 0 && n.done < encryptedLimit {
		k := copy(n.buf[n.nbuf:], b)
		n.pieces = append(n.pieces, b[:k])
		n.nbuf += k
		b = b[k:]
		if n.nbuf < len(n.buf) {
			return
		}
		d.block.Decrypt(n.buf[:], n.buf[:])
		if n.done == 0 {
			if !d.checkKey() {
				return
			}
			d.encryptedHead()
			d.pic.encrypted = true
		}
		rest := n.buf[:]
		for _, piece := range n.pieces {
			rest = rest[copy(piece, rest):]
		}
		n.pieces = n.pieces[:0]
		n.nbuf = 0
		n.done += len(n.buf)
	}
}

// encryptedHead zařadí šifrovanou NAL podle začátku jejího už čitelného obsahu.
func (d *decrypter) encryptedHead() {
	n := &d.nal
	copy(n.head[n.nhead:], n.buf[:n.nbuf])
	d.nalKnown(n.head[d.format.header])
}

// checkKey ověří klíč na začátku každého klíčového snímku. Když nesedí, zahodí rozpracovaný
// snímek a pokračuje se od dalšího: jinde klíč sedět může, tady jsou poškozená data nebo jiný klíč.
func (d *decrypter) checkKey() bool {
	v := keyUnknown
	if d.format == avc {
		v = checkAVC(d.nal.buf, d.opening, d.pic.hasParams)
		if v == keyUnknown && !avc.valid(d.nal.buf[:]) {
			d.nonsense = true
			if d.started {
				d.stats.IncompleteFrames++ // poškozený začátek snímku, který se proto nepozná
			}
		}
	} else if d.unitType() == nalVPS {
		v = checkVPS(d.nal.head[:], d.nal.buf[:])
	}
	if v == keyUnknown {
		return true
	}
	d.opening = false
	if v == keyFits {
		d.keyOK = true
		return true
	}
	if !d.keyOK {
		if d.wrongKeys++; d.wrongKeys == maxWrongKeys {
			d.err = ErrWrongKey
			return false
		}
	}
	d.stats.Undecryptable++
	d.drop()
	d.started = false
	return false
}

func (d *decrypter) beginNAL(encrypted bool, packet, offset int) {
	d.nal = nal{active: true, encrypted: encrypted, packet: packet, offset: offset}
}

func (d *decrypter) endNAL() {
	// Obsah kratší než jeden blok není šifrovaný, takže je čitelný rovnou.
	if n := &d.nal; n.encrypted && n.done == 0 && n.nbuf > 0 {
		d.encryptedHead()
	}
	d.nal = nal{}
}

func (d *decrypter) unitType() byte { return d.format.unitType(d.nal.head[0]) }

// nalKnown zařadí NAL do snímku, jakmile je známý její typ a první bajt obsahu.
func (d *decrypter) nalKnown(first byte) {
	n := &d.nal
	if n.known {
		return
	}
	n.known = true
	f := d.format
	if !f.valid(n.head[:]) {
		return
	}
	t := d.unitType()
	slice := f.slice(t)
	// first_slice_segment_in_pic_flag, v H.264 first_mb_in_slice = 0
	firstSlice := slice && first&0x80 != 0

	at := n.packet
	if (firstSlice || f.startsPicture(t)) && (!d.pic.active || d.pic.slices > 0) {
		cut := at
		if n.offset == 0 {
			for cut > 0 && (d.pending[cut-1].id == idPack || d.pending[cut-1].id == idMap) {
				cut--
			}
		}
		d.commit(cut, &d.pending[at])
		d.pic = picture{active: true, offset: n.offset}
		at -= cut
	}
	if !d.pic.active {
		return
	}
	if p := &d.pending[at]; p.hasPTS && !d.pic.hasPTS {
		d.pic.pts, d.pic.hasPTS = p.pts, true
		p.hasPTS = false // v jednom paketu může začínat víc snímků, PTS patří prvnímu
	}
	if slice {
		d.pic.slices++
		d.pic.hasFirst = d.pic.hasFirst || firstSlice
		d.pic.key = f.key(t)
	}
	if f.params(t) {
		d.pic.hasParams = true
	}
}

// commit uzavře rozpracovaný snímek a zapíše prvních n čekajících paketů. V next je
// paket, kterým začíná další snímek, na konci nahrávky nil.
func (d *decrypter) commit(n int, next *packet) {
	// U H.264 může být SPS čitelné, i když je zbytek šifrovaný. Pak rozhoduje až klíčový snímek.
	if d.pic.active && d.pic.hasParams && (d.format == hevc || !d.pic.encrypted || d.keyOK) {
		d.started = true
	}
	if d.started && d.pic.active {
		if d.stats.Frames == 0 && d.pic.hasPTS {
			d.stats.LeadIn = float64(max(ptsDiff(d.pic.pts, d.lead), 0)) / 90000
		}
		d.placePicture(d.pending[:n], next)
	}
	for i := range d.pending[:n] {
		p := &d.pending[i]
		d.pendingSize -= p.memory()
		if d.started {
			d.write(p)
		}
	}
	// Nová kopie, aby staré pole nedrželo zapsané pakety v paměti.
	d.pending = append([]packet(nil), d.pending[n:]...)
	if d.started && d.pic.active {
		d.placeRules()
		if d.pic.hasFirst {
			d.stats.Frames++
			if d.frames != nil {
				d.frames.Add(1)
			}
			counts := &d.slices[d.pic.kind()]
			if *counts == nil {
				*counts = map[int]int{}
			}
			(*counts)[d.pic.slices]++
		} else {
			d.stats.IncompleteFrames++
		}
	}
	d.pic = picture{}
}

// placeRules zapíše do statistik čáry VCA, když se od předchozího snímku změnily.
func (d *decrypter) placeRules() {
	if !d.hasRules {
		return
	}
	d.hasRules = false
	if n := len(d.stats.Rules); n > 0 && slices.EqualFunc(d.stats.Rules[n-1].Shapes, d.rules, Shape.equal) {
		return
	}
	d.stats.Rules = append(d.stats.Rules, Rules{At: float64(max(d.ticks, 0)) / 90000, Shapes: d.rules})
}

func (p *picture) kind() int {
	if p.key {
		return 1
	}
	return 0
}

// usualSlices vrátí nejčastější počet řezů snímku daného druhu, nebo 0. Nejvyšší počet
// by nestačil: po ztrátě prvního řezu se zbylé připočtou k předchozímu snímku.
func (d *decrypter) usualSlices(kind int) int {
	best, most := 0, 0
	for n, count := range d.slices[kind] {
		if count > most || count == most && n > best {
			best, most = n, count
		}
	}
	return best
}

// placePicture určí čas hotového snímku na výstupu a případně ho přepíše v jeho paketech.
// Skok zpět by jinak ffmpeg vyložil jako přetečení PTS a rozhodil by časy celého výstupu.
func (d *decrypter) placePicture(packets []packet, next *packet) {
	if d.pic.hasPTS {
		at := d.pictureTime(d.pic.pts+d.shift, next)
		for i := range packets {
			if packets[i].id == idVideo {
				packets[i].shiftTime(at - d.pic.pts)
			}
		}
		d.lastPTS, d.hasPTS = at, true
	}
	d.nextPTS = d.lastPTS
	if next != nil && next.hasPTS {
		d.nextPTS = next.pts + d.shift
	}
}

// pictureTime vrátí čas, na který snímek patří, a zapíše mezery a skoky do statistik.
func (d *decrypter) pictureTime(at int64, next *packet) int64 {
	if !d.hasPTS {
		return at
	}
	step := ptsDiff(at, d.lastPTS)
	if back := step < -maxBack; back || d.isGap(step) {
		toNext := int64(0)
		if next != nil && next.hasPTS {
			toNext = ptsDiff(next.pts+d.shift, d.lastPTS)
		}
		switch {
		case toNext > 0 && !d.isGap(toNext/2) && (back || toNext < step):
			// Další snímek navazuje na předchozí, takže špatný čas má jen tenhle.
			d.stats.TimeJumps++
			step = toNext / 2
		case back:
			// Čas začal znovu, třeba po restartu kamery.
			d.stats.TimeJumps++
			step = d.usualStep()
			d.shift += d.lastPTS + step - at
		default:
			d.addGap(step)
		}
	}
	// První rozestup nebylo s čím srovnat.
	if first := d.recent[0]; d.steps == 1 && first > minGap && first > 4*step {
		d.addGap(first)
	}
	d.recent[d.steps%len(d.recent)] = step
	d.steps++
	d.ticks += step
	return d.lastPTS + step
}

func (d *decrypter) addGap(step int64) {
	d.stats.Gaps++
	d.stats.GapSeconds += float64(step) / 90000
}

// isGap srovnává s obvyklým rozestupem, aby nevadily kamery nastavené na velmi málo
// snímků za sekundu.
func (d *decrypter) isGap(step int64) bool {
	return step > minGap && d.steps > 0 && step > 4*d.usualStep()
}

// usualStep je medián posledních rozestupů. Na rozdíl od průměru ho nezmění ani dlouhá mezera.
func (d *decrypter) usualStep() int64 {
	recent := slices.Clone(d.recent[:min(d.steps, len(d.recent))])
	if len(recent) == 0 {
		return defaultStep
	}
	slices.Sort(recent)
	return max(recent[(len(recent)-1)/2], 1)
}

// placeAudio opraví čas zvuku, který nenavazuje na předchozí zvuk ani neodpovídá obrazu.
// ffmpeg by podle něj posunul i obraz.
func (d *decrypter) placeAudio(p *packet) {
	length := int64(float64(len(p.payload())) * ticksPerByte)
	if !p.hasPTS {
		d.audioEnd += length
		return
	}
	at := p.pts + d.shift + d.audioShift
	byVideo := d.byVideo(at)
	for _, offset := range []int64{1 << 31, -1 << 31, 1 << 32} {
		if !byVideo && d.hasPTS && d.byVideo(at+offset) {
			at += offset
			d.audioShift += offset
			byVideo = true
		}
	}
	if d.hasPTS && !d.hasAudio && !byVideo {
		// Není podle čeho poznat správný čas, zvuk proto začne s obrazem.
		d.audioShift += d.lastPTS - at
		at = d.lastPTS
		d.stats.TimeJumps++
	} else if d.hasPTS && d.hasAudio {
		step := ptsDiff(at, d.audioEnd)
		switch {
		case max(step, -step) > audioSlack && !byVideo:
			at = d.audioEnd
			d.stats.TimeJumps++
		case step < -2*maxBack:
			at = d.audioEnd - maxBack // skutečný čas se postupně dožene
			d.stats.TimeJumps++
		}
	}
	p.shiftTime(at - p.pts)
	d.audioEnd, d.hasAudio = at+length, true
}

// byVideo říká, zda čas zvuku odpovídá poslednímu snímku, nebo mezeře za ním.
func (d *decrypter) byVideo(at int64) bool {
	return ptsDiff(at, d.lastPTS) > -audioSlack &&
		(ptsDiff(at, d.lastPTS) < audioSlack || ptsDiff(at, d.nextPTS) < audioSlack)
}

// ptsDiff je rozdíl modulo 2^33 převedený na znaménkový, takže přetečení PTS nevadí.
func ptsDiff(a, b int64) int64 {
	diff := (a - b + ptsModulo) % ptsModulo
	if diff >= ptsModulo/2 {
		diff -= ptsModulo
	}
	return diff
}

func (d *decrypter) write(p *packet) {
	if d.err != nil {
		return
	}
	if d.header != nil {
		if _, d.err = d.out.Write(d.header); d.err != nil {
			return
		}
		d.header = nil
	}
	if p.id == idAudio {
		d.placeAudio(p)
		d.stats.AudioPackets++
	}
	_, d.err = d.out.Write(p.data)
}

// drop zahodí rozpracovaný snímek a zapíše jen zvuk, který ho provázel.
func (d *decrypter) drop() {
	for i := range d.pending {
		p := &d.pending[i]
		switch {
		case !d.started:
		case p.id == idAudio:
			d.write(p)
		case i == 0 && d.pic.active && d.pic.offset > 0:
			// Začátek paketu ještě patří předchozímu snímku.
			p.data = p.data[:p.body+d.pic.offset]
			size := len(p.data) - 6
			p.data[4], p.data[5] = byte(size>>8), byte(size)
			d.write(p)
		}
	}
	d.pending, d.pendingSize = nil, 0
	d.pic, d.nal, d.zeros = picture{}, nal{}, 0
}

func (d *decrypter) dropLast() {
	d.stats.DroppedIncomplete = true
	d.drop()
}

// finish uzavře poslední snímek souboru, který skončil na hranici paketu.
func (d *decrypter) finish() {
	d.endNAL()
	if !d.pic.active {
		return
	}
	// Soubor mohl skončit mezi řezy; pozná se to podle předchozích snímků.
	want := d.usualSlices(d.pic.kind())
	if want == 0 {
		want = d.usualSlices(1 - d.pic.kind())
	}
	if d.pic.slices < max(want, 1) {
		d.dropLast()
		return
	}
	d.commit(len(d.pending), nil)
}

// finishTruncated uzavře soubor, který skončil uprostřed paketu p.
func (d *decrypter) finishTruncated(p packet) {
	if p.id != idVideo && p.id != 0 {
		d.finish()
		return
	}
	if p.body > 0 {
		encrypted := p.data[6]>>4&3 != 0
		b := p.payload()
		n := d.nalStart(b, encrypted)
		if n == 0 && len(b) >= 4 { // pokračování předchozí NAL
			d.dropLast()
			return
		}
		f := d.format
		need, readable := f.header+1, f.header
		if encrypted {
			need, readable = f.clear+aes.BlockSize, f.clear
		}
		if n > 0 && (len(b) >= n+need || readable > 0 && len(b) >= n+readable && !f.slice(f.unitType(b[n]))) {
			// O začátku nového snímku se dá rozhodnout; předchozí se případně zapíše.
			d.video(p)
			d.dropLast()
			return
		}
	}
	// Ze zbytku paketu nejde poznat, kam patří. Nový snímek ale začíná novým packem a má PTS.
	last := len(d.pending) - 1
	if p.hasPTS || last >= 0 && (d.pending[last].id == idPack || d.pending[last].id == idMap) {
		d.finish()
		d.stats.DroppedIncomplete = d.stats.DroppedIncomplete || p.id == idVideo
		return
	}
	d.dropLast()
}

func (d *decrypter) result() (Stats, error) {
	if d.err == nil && !d.keyOK && (d.wrongKeys > 0 || d.nonsense && d.stats.Frames == 0) {
		d.err = ErrWrongKey
	}
	if d.err == nil && d.stats.Frames == 0 {
		d.err = ErrNoVideo
	}
	if d.err == nil {
		d.err = d.out.Flush()
	}
	d.stats.Codec = d.format.codec
	d.stats.Duration = float64(max(d.ticks, 0)) / 90000
	for kind, counts := range d.slices {
		usual := d.usualSlices(kind)
		for n, count := range counts {
			if n != usual {
				d.stats.IncompleteFrames += count
			}
		}
	}
	if !d.started && d.hasPTS {
		d.stats.LostTail = float64(max(ptsDiff(d.seenPTS+d.shift, d.lastPTS), 0)) / 90000
	}
	return d.stats, d.err
}

// startCode vrací délku startkódu na začátku b, nebo 0.
func startCode(b []byte) int {
	switch {
	case bytes.HasPrefix(b, []byte{0, 0, 0, 1}):
		return 4
	case bytes.HasPrefix(b, []byte{0, 0, 1}):
		return 3
	}
	return 0
}

// nalStart je jako startCode, ale ověří i hlavičku NAL, je-li celá. Tím se sníží
// riziko, že se za začátek NAL budou považovat náhodné šifrované bajty.
// Šifrovanou hlavičku H.264 ověřit nejde.
func (d *decrypter) nalStart(b []byte, encrypted bool) int {
	n, f := startCode(b), d.format
	if n > 0 && (!encrypted || f.clear > 0) && len(b) >= n+f.header && !f.valid(b[n:]) {
		return 0
	}
	return n
}
