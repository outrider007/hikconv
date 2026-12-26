package hik

import (
	"bytes"
	"context"
	"crypto/aes"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

const testKey = "testovaci-klic"

// testH264 přepne umělé nahrávky na H.264, viz TestH264.
var testH264 bool

// recording skládá umělou nahrávku a zároveň očekávaný výstup.
type recording struct {
	in, want []byte
	pesSize  int // největší obsah jednoho PES
	pts      int64
	rnd      *rand.Rand

	frames    int
	audio     int
	frameEnds []int // konce posledních obrazových PES snímků v in
	wantEnds  []int // totéž ve want
	cuts      []int // konce všech paketů v in
}

func newRecording(pesSize int) *recording {
	r := &recording{pesSize: pesSize, pts: 1000, rnd: rand.New(rand.NewSource(1))}
	h := make([]byte, headerSize)
	copy(h, "IMKH")
	r.add(h, h)
	return r
}

func (r *recording) add(in, want []byte) {
	r.in = append(r.in, in...)
	r.want = append(r.want, want...)
	r.cuts = append(r.cuts, len(r.in))
}

func (r *recording) pack() {
	p := []byte{0, 0, 1, 0xBA, 0x44, 0, 4, 0, 4, 1, 0, 0, 3, 0xFE, 255, 255, 255, 255, 255, 255}
	r.add(p, p)
}

func (r *recording) streamMap(videoType byte) {
	p := []byte{0, 0, 1, 0xBC, 0, 24, 0xE0, 0xFF,
		0, 2, 0x40, 0, // popis programu
		0, 10, videoType, 0xE0, 0, 2, 0x42, 0, 0x90, 0xC0, 0, 0,
		0xDE, 0xAD, 0xBE, 0xEF, 0, 0}
	r.add(p, p)
}

func pes(id, scrambling byte, pts int64, payload []byte) []byte {
	head := []byte{0x80 | scrambling<<4, 0, 2, 0xFF, 0xFF}
	if pts >= 0 {
		head = []byte{0x80 | scrambling<<4, 0x80, 5,
			0x21 | byte(pts>>29)&0x0E, byte(pts >> 22), 1 | byte(pts>>14)&0xFE, byte(pts >> 7), 1 | byte(pts<<1)}
	}
	n := len(head) + len(payload)
	return append(append([]byte{0, 0, 1, id, byte(n >> 8), byte(n)}, head...), payload...)
}

func encryptBlocks(b []byte, limit int) []byte {
	key := make([]byte, 16)
	copy(key, testKey)
	c, _ := aes.NewCipher(key)
	out := bytes.Clone(b)
	for i := 0; i+16 <= min(len(b), limit); i += 16 {
		c.Encrypt(out[i:], out[i:])
	}
	return out
}

func (r *recording) audioPacket(encrypted bool) {
	b := make([]byte, 325) // záměrně ne násobek 16
	r.rnd.Read(b)
	if encrypted {
		r.add(pes(idAudio, 2, r.pts, encryptBlocks(b, len(b))), pes(idAudio, 0, r.pts, b))
	} else {
		r.add(pes(idAudio, 0, r.pts, b), pes(idAudio, 0, r.pts, b))
	}
	r.audio++
}

func (r *recording) private() {
	r.add(pes(idPrivate, 0, r.pts, []byte{0, 0, 1, 0xE0, 0, 0, 1, 0x26, 1, 0x80}), nil)
}

// unit vyrobí NAL s tělem dané délky; head jsou první bajty těla.
func (r *recording) unit(typ byte, size int, head ...byte) []byte {
	n := make([]byte, 2+size)
	for i := range n {
		n[i] = byte(1 + r.rnd.Intn(255)) // bez nul, ať nevznikne startkód
	}
	if testH264 {
		n = n[1:]
		n[0] = map[byte]byte{32: 0x67, 33: 0x68, 34: 0x66, 19: 0x65, 1: 0x21}[typ]
		if typ == 32 {
			head = []byte{0x4D, 0, 0x33}
		}
		copy(n[1:], head)
		return n
	}
	n[0], n[1] = typ<<1, 1
	copy(n[2:], head)
	return n
}

func videoType() byte {
	if testH264 {
		return avcStreamType
	}
	return hevcStreamType
}

func (r *recording) video(encrypted bool, startCode, unit []byte, pts int64) {
	clear := append(bytes.Clone(startCode), unit...)
	data, sc := clear, byte(0)
	if encrypted {
		readable := 2
		if testH264 {
			readable = 0
		}
		data = append(append(bytes.Clone(startCode), unit[:readable]...), encryptBlocks(unit[readable:], encryptedLimit)...)
		sc = 2
	}
	for i := 0; i < len(data); i += r.pesSize {
		j := min(i+r.pesSize, len(data))
		r.add(pes(idVideo, sc, pts, data[i:j]), pes(idVideo, 0, pts, clear[i:j]))
		pts = -1
	}
}

var (
	sc4      = []byte{0, 0, 0, 1}
	sc3      = []byte{0, 0, 1}
	vpsStart = []byte{0x0C, 1, 0xFF, 0xFF}
)

func (r *recording) frame(encrypted, key bool, sizes ...int) {
	pts, typ := r.pts, byte(1)
	r.pack()
	if key {
		typ = 19
		r.streamMap(videoType())
		r.video(encrypted, sc4, r.unit(32, 24, vpsStart...), pts)
		r.video(encrypted, sc4, r.unit(33, 45), -1)
		r.video(encrypted, sc4, r.unit(34, 9), -1)
		pts = -1
	}
	for i, size := range sizes {
		first := byte(0x80)
		if i > 0 {
			first = 0x40
		}
		r.video(encrypted, sc4, r.unit(typ, size, first), pts)
		pts = -1
	}
	r.endFrame()
}

func (r *recording) endFrame() {
	r.frames++
	r.pts += 3600
	r.frameEnds = append(r.frameEnds, len(r.in))
	r.wantEnds = append(r.wantEnds, len(r.want))
}

func sample(pesSize int) *recording {
	r := newRecording(pesSize)
	r.frame(true, true, 9000, 4096, 4111)
	r.private()
	r.frame(false, false, 700, 20, 3)
	r.audioPacket(true)
	r.frame(true, false, 5000, 15, 1)
	r.audioPacket(true)
	r.private()
	r.frame(true, false, 16, 17, 31)
	r.frame(true, true, 4097, 300, 4095)
	r.audioPacket(false)
	return r
}

func decrypt(r io.Reader, key string) ([]byte, Stats, error) {
	var out bytes.Buffer
	st, err := Decrypt(context.Background(), r, &out, Options{Key: key})
	return out.Bytes(), st, err
}

func check(t *testing.T, r *recording, in io.Reader) Stats {
	t.Helper()
	out, st, err := decrypt(in, testKey)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, r.want) {
		i := 0
		for i < min(len(out), len(r.want)) && out[i] == r.want[i] {
			i++
		}
		t.Fatalf("výstup se liší od bajtu %d (délka %d, čekáno %d)", i, len(out), len(r.want))
	}
	if st.Frames != r.frames || st.AudioPackets != r.audio || st.DroppedIncomplete {
		t.Fatalf("stats = %+v, čekáno %d snímků a %d zvuků", st, r.frames, r.audio)
	}
	return st
}

func TestDecryptPESSizes(t *testing.T) {
	// Startkód šifrované NAL musí být v jednom PES vcelku, proto nejméně 4.
	for _, size := range []int{4, 5, 6, 7, 13, 16, 17, 100, 1000, 4096, 4102, 60000} {
		r := sample(size)
		st := check(t, r, bytes.NewReader(r.in))
		if !st.Encrypted || st.Duration != 4*3600/90000.0 {
			t.Errorf("PES %d: stats = %+v", size, st)
		}
	}
}

func TestDecryptSmallReads(t *testing.T) {
	r := sample(100)
	check(t, r, iotest.OneByteReader(bytes.NewReader(r.in)))
	check(t, r, iotest.DataErrReader(bytes.NewReader(r.in)))
}

func TestDecryptUnencrypted(t *testing.T) {
	r := newRecording(50)
	r.frame(false, true, 6000, 200)
	r.audioPacket(false)
	r.frame(false, false, 300, 30)
	r.private()
	for _, key := range []string{"", testKey} {
		out, st, err := decrypt(bytes.NewReader(r.in), key)
		if err != nil || !bytes.Equal(out, r.want) || st.Encrypted || st.Frames != 2 {
			t.Fatalf("err = %v, stats = %+v", err, st)
		}
	}
}

// Nešifrovaný PES může obsahovat víc NAL i konec jednoho snímku a začátek dalšího.
func TestDecryptManyUnitsInOnePES(t *testing.T) {
	r := newRecording(1 << 15)
	var es []byte
	put := func(sc, unit []byte) { es = append(append(es, sc...), unit...) }
	put(sc4, r.unit(32, 24, vpsStart...))
	put(sc3, r.unit(33, 40))
	put(sc3, r.unit(34, 8))
	put(sc3, r.unit(19, 500, 0x80))
	put(sc3, r.unit(19, 500, 0x40))
	first := len(es)
	put(sc4, r.unit(1, 100, 0x80))
	put(sc3, r.unit(1, 100, 0x40))
	r.frames = 2
	r.pack()
	r.streamMap(videoType())
	r.add(pes(idVideo, 0, 1000, es), pes(idVideo, 0, 1000, es))
	check(t, r, bytes.NewReader(r.in))

	// Stejný proud rozsekaný všude, tedy i uprostřed startkódů a hlaviček.
	for size := 1; size < 40; size++ {
		r := newRecording(0)
		r.frames = 2
		r.pack()
		r.streamMap(videoType())
		for i := 0; i < len(es); i += size {
			p := pes(idVideo, 0, -1, es[i:min(i+size, len(es))])
			r.add(p, p)
		}
		check(t, r, bytes.NewReader(r.in))
	}

	// Druhému snímku chybí řez: z paketu zbude jen část prvního snímku.
	cut := bytes.LastIndex(es, sc3)
	r = newRecording(0)
	r.pack()
	r.streamMap(videoType())
	r.add(pes(idVideo, 0, 1000, es[:cut]), pes(idVideo, 0, 1000, es[:first]))
	out, st, err := decrypt(bytes.NewReader(r.in), "")
	if err != nil || st.Frames != 1 || !st.DroppedIncomplete || !bytes.Equal(out, r.want) {
		t.Fatalf("err = %v, stats = %+v", err, st)
	}
}

func TestDecryptThreeByteStartCode(t *testing.T) {
	r := newRecording(1000)
	r.pack()
	r.video(true, sc3, r.unit(32, 24, vpsStart...), 1000)
	r.video(true, sc3, r.unit(19, 5000, 0x80), -1)
	r.endFrame()
	r.pack()
	r.video(true, sc3, r.unit(1, 5000, 0x80), 2000)
	r.endFrame()
	check(t, r, bytes.NewReader(r.in))
}

// První řez kratší než jeden blok: o začátku snímku se rozhodne až s další NAL.
func TestDecryptTinySlices(t *testing.T) {
	r := newRecording(1000)
	r.frame(true, true, 5, 5)
	for range 3 {
		r.frame(true, false, 5, 1)
		r.audioPacket(true)
		r.frame(true, false, 1, 15)
	}
	check(t, r, bytes.NewReader(r.in))
}

// Startkód v šifrovaných datech nesmí začít novou NAL.
func TestDecryptStartCodeInCiphertext(t *testing.T) {
	key := make([]byte, 16)
	copy(key, testKey)
	c, _ := aes.NewCipher(key)
	fake := []byte{7, 7, 0, 0, 0, 1, 0x26, 1, 0x80, 0, 0, 1, 0x40, 1, 7, 7}
	c.Decrypt(fake, fake)

	r := newRecording(1000)
	r.frame(true, true, 100)
	r.pack()
	u := r.unit(1, 3000, 0x80)
	for i := 2 + 16; i < 2+16*100; i += 48 {
		copy(u[i:], fake)
	}
	r.video(true, sc4, u, r.pts)
	r.endFrame()
	if bytes.Count(r.in, []byte{7, 7, 0, 0, 0, 1, 0x26}) < 30 {
		t.Fatal("v šifrovaných datech není startkód")
	}
	check(t, r, bytes.NewReader(r.in))
}

// Useknutí na každém bajtu: na výstupu smí být jen úplné snímky.
func TestDecryptTruncated(t *testing.T) {
	for _, pesSize := range []int{1000, 60000} {
		r := newRecording(pesSize)
		r.frame(true, true, 2500, 1200)
		r.private()
		r.frame(false, false, 1500, 90)
		r.audioPacket(true)
		r.frame(true, false, 1500, 90)
		r.frame(true, true, 1500, 1200)
		r.frame(true, false, 40, 2)

		onBoundary := map[int]bool{}
		for _, c := range r.cuts {
			onBoundary[c] = true
		}
		for cut := range r.in {
			out, st, err := decrypt(bytes.NewReader(r.in[:cut]), testKey)
			complete := 0
			for complete < len(r.frameEnds) && r.frameEnds[complete] <= cut {
				complete++
			}
			if st.Frames == 0 {
				if cut >= headerSize && err != ErrNoVideo || cut < headerSize && err != ErrNotHikvision {
					t.Fatalf("řez %d: %v", cut, err)
				}
				if len(out) > 0 {
					t.Fatalf("řez %d: zapsáno %d B bez snímku", cut, len(out))
				}
			} else if err != nil {
				t.Fatalf("řez %d: %v", cut, err)
			}

			// Známé omezení: konec přesně mezi PES posledního řezu se nepozná.
			if onBoundary[cut] && st.Frames == complete+1 {
				continue
			}
			// Ze zbytku kratšího než 4 B není jasné, zda snímek nepokračuje.
			tail := complete > 0 && !onBoundary[cut] &&
				(onBoundary[cut-1] || onBoundary[cut-2] || onBoundary[cut-3])
			if st.Frames != complete && !(tail && st.Frames == complete-1) {
				t.Fatalf("PES %d, řez %d: %d snímků, úplných je %d (konce %v)", pesSize, cut, st.Frames, complete, r.frameEnds)
			}
			if st.Frames > 0 {
				end := r.wantEnds[st.Frames-1]
				if !bytes.Equal(out[:end], r.want[:end]) {
					t.Fatalf("řez %d: poškozený výstup", cut)
				}
				if bytes.Contains(out[end:], []byte{0, 0, 1, idVideo}) {
					t.Fatalf("řez %d: zbytek neúplného snímku na výstupu", cut)
				}
			}
		}
	}
}

func TestDecryptEndsBetweenSlices(t *testing.T) {
	r := newRecording(60000)
	r.frame(true, true, 500, 500, 500)
	r.audioPacket(true)
	want := len(r.want)
	r.frame(true, false, 500, 500) // třetí řez chybí
	out, st, err := decrypt(bytes.NewReader(r.in), testKey)
	if err != nil || st.Frames != 1 || !st.DroppedIncomplete || !bytes.Equal(out, r.want[:want]) {
		t.Fatalf("err = %v, stats = %+v", err, st)
	}
}

func TestDecryptKey(t *testing.T) {
	r := sample(1000)
	for key, want := range map[string]error{"": ErrMissingKey, "spatny-tajny": ErrWrongKey} {
		out, _, err := decrypt(bytes.NewReader(r.in), key)
		if !errors.Is(err, want) || len(out) > 0 {
			t.Errorf("err = %v, zapsáno %d B", err, len(out))
		}
		if key != "" && strings.Contains(err.Error(), key) {
			t.Error("klíč je v chybě")
		}
	}
}

func TestDecryptErrors(t *testing.T) {
	mpeg4 := newRecording(1000)
	mpeg4.pack()
	mpeg4.streamMap(0x10)
	mpeg4.video(false, sc4, []byte{0xB0, 1, 2, 3}, 0)

	audioOnly := newRecording(1000)
	audioOnly.pack()
	audioOnly.audioPacket(true)

	for _, c := range []struct {
		name string
		in   []byte
		want error
	}{
		{"prázdný", nil, ErrNotHikvision},
		{"krátký", []byte("IMKH"), ErrNotHikvision},
		{"jiný", make([]byte, 5000), ErrNotHikvision},
		{"jen hlavička", audioOnly.in[:headerSize], ErrNoVideo},
		{"jen zvuk", audioOnly.in, ErrNoVideo},
		{"MPEG-4", mpeg4.in, ErrUnsupportedCodec},
	} {
		if out, _, err := decrypt(bytes.NewReader(c.in), testKey); err != c.want || len(out) > 0 {
			t.Errorf("%s: err = %v, zapsáno %d B", c.name, err, len(out))
		}
	}

	boom := errors.New("bum")
	r := sample(1000)
	if _, _, err := decrypt(io.MultiReader(bytes.NewReader(r.in[:9000]), iotest.ErrReader(boom)), testKey); err != boom {
		t.Errorf("chyba čtení: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Decrypt(ctx, bytes.NewReader(r.in), io.Discard, Options{Key: testKey}); err != context.Canceled {
		t.Errorf("zrušení: %v", err)
	}
	if _, err := Decrypt(context.Background(), bytes.NewReader(r.in), failingWriter{}, Options{Key: testKey}); err != io.ErrClosedPipe {
		t.Errorf("chyba zápisu: %v", err)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestDecryptResync(t *testing.T) {
	junk := [][]byte{
		{0xFF},
		{0, 0, 0, 0, 0},
		{0, 0, 1, 0x26, 9, 9},
		make([]byte, 4095),
		bytes.Repeat([]byte{0, 0, 1}, 5000),
		{0, 0, 1, 0xE0, 0, 0}, // PES bez délky
		bytes.Repeat([]byte{0, 0, 1, 0xE0, 0xFF, 0xFF, 0}, 20000),
	}
	r := sample(1000)
	var in []byte
	prev := 0
	for i, cut := range r.cuts {
		in = append(append(in, r.in[prev:cut]...), junk[i%len(junk)]...)
		prev = cut
	}
	check(t, r, bytes.NewReader(in))
}

// Obraz před prvním VPS se nedá dekódovat, výstup proto začíná až jím.
func TestDecryptStartsMidStream(t *testing.T) {
	head := newRecording(1000)
	head.frame(true, false, 3000, 40)
	head.audioPacket(true)
	r := sample(1000)
	in := append(bytes.Clone(r.in[:headerSize]), pes(idVideo, 2, -1, make([]byte, 900))...)
	in = append(append(in, head.in[headerSize:]...), r.in[headerSize:]...)
	check(t, r, bytes.NewReader(in))
}

func TestDecryptPTSWrap(t *testing.T) {
	r := newRecording(1000)
	r.pts = 1<<33 - 3600
	r.frame(true, true, 100)
	r.frame(true, false, 100)
	r.pts &= 1<<33 - 1
	r.frame(true, false, 100)
	if st := check(t, r, bytes.NewReader(r.in)); st.Duration != 0.08 {
		t.Errorf("Duration = %v", st.Duration)
	}
}

// Nekonečné pokračování jednoho snímku nesmí růst v paměti bez omezení.
func TestDecryptPendingLimit(t *testing.T) {
	r := newRecording(1000)
	r.frame(true, true, 100)
	start := bytes.Clone(r.in)
	chunk := pes(idVideo, 0, -1, bytes.Repeat([]byte{5}, 60000))
	parts := []io.Reader{bytes.NewReader(start)}
	for range 3 * maxPending / len(chunk) {
		parts = append(parts, bytes.NewReader(chunk))
	}
	parts = append(parts, bytes.NewReader(start[headerSize:]))
	_, st, err := decrypt(io.MultiReader(parts...), testKey)
	if err != nil || st.Frames != 1 {
		t.Fatalf("err = %v, stats = %+v", err, st)
	}
}

func TestIsRecording(t *testing.T) {
	dir := t.TempDir()
	for name, c := range map[string]struct {
		data string
		want bool
	}{"ano": {"IMKH....", true}, "ne": {"\x00\x00\x00\x20ftyp", false}, "krátký": {"IMK", false}} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(c.data), 0o600); err != nil {
			t.Fatal(err)
		}
		if IsRecording(p) != c.want {
			t.Errorf("%s: čekáno %v", name, c.want)
		}
	}
	if IsRecording(dir) || IsRecording(filepath.Join(dir, "není")) {
		t.Error("složka ani chybějící soubor nejsou nahrávka")
	}
}

func FuzzDecrypt(f *testing.F) {
	small := newRecording(100)
	small.frame(true, true, 60, 20)
	small.audioPacket(true)
	small.private()
	small.frame(false, false, 60, 20)
	small.frame(true, false, 60, 20)
	f.Add(small.in)
	f.Add(small.in[:len(small.in)-30])
	small.add(pes(idPrivate, 0, 0, rulesBody(testLine, testArea)), nil)
	small.frame(true, false, 60, 20)
	f.Add(small.in)
	clear := newRecording(9)
	clear.frame(false, true, 40, 5)
	clear.frame(false, false, 40, 5)
	f.Add(clear.in)
	testH264 = true
	avc := newRecording(100)
	avc.frame(true, true, 60, 20)
	avc.frame(false, false, 60, 20)
	avc.frame(true, false, 60, 20)
	testH264 = false
	f.Add(avc.in)
	f.Add([]byte("IMKH"))
	f.Fuzz(func(t *testing.T, in []byte) {
		out, st, err := decrypt(bytes.NewReader(in), testKey)
		if len(out) > len(in) {
			t.Fatalf("výstup je delší než vstup: %d > %d", len(out), len(in))
		}
		if err != nil {
			return
		}
		if st.Frames == 0 || !bytes.HasPrefix(out, in[:headerSize]) {
			t.Fatalf("úspěch bez snímku nebo hlavičky: %+v", st)
		}
		// Výstup už není šifrovaný, takže druhý průchod nepotřebuje klíč.
		if _, st, err := decrypt(bytes.NewReader(out), ""); err == ErrMissingKey || st.Encrypted {
			t.Fatalf("na výstupu zůstal šifrovaný paket: %v", err)
		}
	})
}
