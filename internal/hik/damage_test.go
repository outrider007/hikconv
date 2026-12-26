package hik

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

func TestDamageIsReported(t *testing.T) {
	r := sample(1000)
	_, clean, err := decrypt(bytes.NewReader(r.in), testKey)
	if err != nil || clean.Skipped != 0 || clean.IncompleteFrames != 0 || clean.LeadIn != 0 {
		t.Fatalf("nepoškozená nahrávka: %+v, %v", clean, err)
	}

	// Vynulovaný úsek uvnitř klíčového snímku.
	zeroed := bytes.Clone(r.in)
	clear(zeroed[2000:6000])
	if _, st, err := decrypt(bytes.NewReader(zeroed), testKey); err != nil || st.Skipped == 0 {
		t.Errorf("vynulovaný úsek: %+v, %v", st, err)
	}

	// Chybí celý prostřední řez, takže pakety na sebe dál navazují.
	m := newRecording(100000)
	m.frame(true, false, 10) // zahodí se, není klíčový
	m.frame(true, true, 200, 200, 200)
	m.frame(true, false, 200, 200, 200)
	from := m.cuts[len(m.cuts)-3]
	to := m.cuts[len(m.cuts)-2]
	m.frame(true, false, 200, 200, 200)
	cut := slices.Concat(m.in[:from], m.in[to:])
	// První P snímek nemá s čím srovnat, chybějící řez se proto hledá až v dalším.
	_, st, err := decrypt(bytes.NewReader(cut), testKey)
	if err != nil || st.Frames != 3 {
		t.Fatalf("%+v, %v", st, err)
	}
	m.frame(true, false, 200, 200)
	m.frame(true, false, 200, 200, 200)
	if _, st, err = decrypt(bytes.NewReader(m.in), testKey); err != nil || st.IncompleteFrames != 1 {
		t.Errorf("chybějící řez: %+v, %v", st, err)
	}
}

func TestLeadInIsReported(t *testing.T) {
	r := newRecording(1000)
	for range 50 { // 50 × 3600 tiků = 2 s
		r.frame(true, false, 300, 300)
	}
	r.frame(true, true, 300, 300)
	r.frame(true, false, 300, 300)
	_, st, err := decrypt(bytes.NewReader(r.in), testKey)
	if err != nil || st.Frames != 2 || st.LeadIn != 2 {
		t.Errorf("%+v, %v", st, err)
	}
}

// breakVPS poškodí šifrovaný obsah n-té VPS, takže na ni klíč nesedí.
func breakVPS(t *testing.T, in []byte, n int) {
	t.Helper()
	at := 0
	for ; n >= 0; n-- {
		i := bytes.Index(in[at:], []byte{0, 0, 0, 1, 0x40, 1})
		if i < 0 {
			t.Fatal("VPS nenalezena")
		}
		at += i + 6
	}
	in[at] ^= 0xFF
}

// Poškozená VPS ani změna klíče nesmí zahodit, co odšifrovat jde.
func TestUndecryptablePart(t *testing.T) {
	const gop = 25 // 25 × 3600 tiků = 1 s
	build := func() *recording {
		r := newRecording(1000)
		for i := range 5 * gop {
			r.frame(true, i%gop == 0, 300, 300)
			r.audioPacket(true)
		}
		return r
	}
	for _, c := range []struct {
		name     string
		broken   []int
		frames   int
		gaps     int
		leadIn   float64
		lostTail float64
	}{
		{"uprostřed", []int{2}, 4 * gop, 1, 0, 0},
		{"na začátku", []int{0}, 4 * gop, 0, 1, 0},
		{"změna klíče", []int{2, 3, 4}, 2 * gop, 0, 0, 3},
	} {
		r := build()
		for _, n := range c.broken {
			breakVPS(t, r.in, n)
		}
		_, st, err := decrypt(bytes.NewReader(r.in), testKey)
		if err != nil || st.Frames != c.frames || st.Undecryptable != len(c.broken) ||
			st.Gaps != c.gaps || st.LeadIn != c.leadIn || st.LostTail != c.lostTail {
			t.Errorf("%s: %+v, %v", c.name, st, err)
		}
	}

	r := build()
	for n := range 5 {
		breakVPS(t, r.in, n)
	}
	for _, in := range [][]byte{r.in, r.in[:r.frameEnds[gop+2]]} {
		if out, _, err := decrypt(bytes.NewReader(in), testKey); !errors.Is(err, ErrWrongKey) || len(out) > 0 {
			t.Errorf("klíč nesedí nikde: %v, zapsáno %d B", err, len(out))
		}
	}
}

// Ztracený první řez připočte zbylé řezy k předchozímu snímku. Ostatní snímky jsou v pořádku.
func TestLostFirstSlice(t *testing.T) {
	r := newRecording(100000)
	r.frame(true, true, 200, 200, 200)
	for range 10 {
		r.frame(true, false, 200, 200, 200)
	}
	// Čtvrtý snímek od konce: pack, tři řezy. Zmizí pack a první řez.
	end := len(r.cuts) - 3*4
	in := slices.Concat(r.in[:r.cuts[end-5]], r.in[r.cuts[end-3]:])
	_, st, err := decrypt(bytes.NewReader(in), testKey)
	if err != nil || st.Frames != 10 || st.IncompleteFrames != 1 || st.DroppedIncomplete {
		t.Errorf("%+v, %v", st, err)
	}
}

func TestGapsAreReported(t *testing.T) {
	r := newRecording(1000)
	r.frame(true, true, 300, 300)
	for range 5 {
		r.frame(true, false, 300, 300)
	}
	r.pts += 3 * 90000
	r.frame(true, false, 300, 300)
	_, st, err := decrypt(bytes.NewReader(r.in), testKey)
	if err != nil || st.Gaps != 1 || st.GapSeconds != 3.04 {
		t.Errorf("mezera: %+v, %v", st, err)
	}

	// Dlouhá mezera nesmí schovat další, a to ani hned za prvním snímkem.
	for _, before := range []int{0, 1, 1200} {
		r := newRecording(1000)
		r.frame(true, true, 30, 30)
		for range before {
			r.frame(true, false, 30, 30)
		}
		r.pts += 3600 * 90000
		for range 3 {
			r.frame(true, false, 30, 30)
		}
		r.pts += 10 * 90000
		r.frame(true, false, 30, 30)
		if _, st, err = decrypt(bytes.NewReader(r.in), testKey); err != nil || st.Gaps != 2 || int(st.GapSeconds) != 3610 {
			t.Errorf("dvě mezery po %d snímcích: %+v, %v", before, st, err)
		}
	}

	// Kamera nastavená na snímek za dvě sekundy žádné mezery nemá.
	slow := newRecording(1000)
	for i := range 6 {
		slow.frame(true, i == 0, 300, 300)
		slow.pts += 2 * 90000
	}
	if _, st, err = decrypt(bytes.NewReader(slow.in), testKey); err != nil || st.Gaps != 0 {
		t.Errorf("pomalá kamera: %+v, %v", st, err)
	}
}

func TestUnknownPacketIsReported(t *testing.T) {
	r := sample(1000)
	for id, damaged := range map[byte]bool{0xBB: false, 0xBE: false, 0xBF: false, 0xE4: true, 0xC8: true} {
		extra := []byte{0, 0, 1, id, 0, 4, 1, 2, 3, 4}
		in := slices.Concat(r.in[:headerSize], extra, r.in[headerSize:])
		_, st, err := decrypt(bytes.NewReader(in), testKey)
		if err != nil || (st.Skipped == int64(len(extra))) != damaged || !damaged && st.Skipped != 0 {
			t.Errorf("%#x: %+v, %v", id, st, err)
		}
	}
	in := append(bytes.Clone(r.in), bytes.Repeat([]byte{7}, 500)...)
	if _, st, err := decrypt(bytes.NewReader(in), testKey); err != nil || st.Skipped != 500 {
		t.Errorf("nečitelný konec: %+v, %v", st, err)
	}
}

// outputTimes vrátí časy paketů daného druhu na výstupu.
func outputTimes(t *testing.T, out []byte, id byte) []int64 {
	t.Helper()
	in := newPSReader(bytes.NewReader(out[headerSize:]))
	var times []int64
	for {
		p, err := in.next(t.Context())
		if err != nil {
			return times
		}
		if p.id == id && p.hasPTS {
			times = append(times, p.pts)
		}
	}
}

func TestTimeJumps(t *testing.T) {
	const step, base = 3600, 1000 * 90000
	regular := func(i int) int64 { return base + int64(i)*step }
	for _, c := range []struct {
		name         string
		video, audio func(i int) int64
		jumps        int
	}{
		{"v pořádku", regular, regular, 0},
		{"jeden snímek napřed", func(i int) int64 {
			if i == 20 {
				return regular(i) + 100*90000
			}
			return regular(i)
		}, regular, 1},
		{"jeden snímek pozadu", func(i int) int64 {
			if i == 20 {
				return regular(i) - 100*90000
			}
			return regular(i)
		}, regular, 1},
		{"jeden zvuk napřed", regular, func(i int) int64 {
			if i == 20 {
				return regular(i) + 100*90000
			}
			return regular(i)
		}, 1},
		{"jeden zvuk pozadu", regular, func(i int) int64 {
			if i == 20 {
				return regular(i) - 100*90000
			}
			return regular(i)
		}, 1},
		{"restart kamery", func(i int) int64 {
			if i >= 20 {
				return int64(i-20) * step
			}
			return regular(i)
		}, func(i int) int64 {
			if i >= 20 {
				return int64(i-20) * step
			}
			return regular(i)
		}, 1},
		{"zvuk o 2^31 napřed", regular, func(i int) int64 { return regular(i) + 1<<31 }, 0},
		{"zvuk o 2^31 pozadu", regular, func(i int) int64 { return (regular(i) - 1<<31 + ptsModulo) % ptsModulo }, 0},
		{"zvuk o 2^31 vedle až od půlky", regular, func(i int) int64 { return regular(i) + int64(i/20)<<31 }, 0},
		{"zvuk celý posunutý", regular, func(i int) int64 { return regular(i) + 5000*90000 }, 1},
	} {
		r := newRecording(1000)
		for i := range 40 {
			r.pts = c.video(i)
			r.frame(true, i == 0, 300, 300)
			r.pts = c.audio(i)
			b := make([]byte, 320) // 40 ms, stejně jako snímek
			r.add(pes(idAudio, 0, r.pts, b), nil)
		}
		out, st, err := decrypt(bytes.NewReader(r.in), testKey)
		if err != nil || st.Frames != 40 || st.TimeJumps != c.jumps || st.Gaps != 0 || st.Duration != 39*step/90000.0 {
			t.Errorf("%s: %+v, %v", c.name, st, err)
		}
		for _, id := range []byte{idVideo, idAudio} {
			for i, at := range outputTimes(t, out, id) {
				if at != regular(i) {
					t.Errorf("%s: paket %#x číslo %d má čas %d místo %d", c.name, id, i, at, regular(i))
					break
				}
			}
		}
	}
}

// Zvuk běžící uprostřed mezery v obraze je v pořádku, časy se nesmí měnit.
func TestAudioInsideGap(t *testing.T) {
	r := newRecording(1000)
	audio := func() { r.audioPacket(true) }
	for i := range 10 {
		r.frame(true, i == 0, 300, 300)
		audio()
	}
	for range 20 {
		r.pts += 90000
		audio()
	}
	r.pts += 60 * 90000
	audio() // zvuk po mezeře smí přijít dřív než obraz
	r.frame(true, false, 300, 300)
	if st := check(t, r, bytes.NewReader(r.in)); st.TimeJumps != 0 || st.Gaps != 1 {
		t.Errorf("%+v", st)
	}
}

// Snímky zobrazené v jiném pořadí, než jsou uložené, mají v hlavičce i DTS. Ten se nevrací.
func TestReorderedFrames(t *testing.T) {
	r := newRecording(1000)
	for i, shown := range []int64{0, 8, 4, 2, 6, 16, 12, 10, 14} {
		r.pack()
		clear := pes(idVideo, 0, -1, append(bytes.Clone(sc4), r.unit(1, 300, 0x80)...))
		if i == 0 {
			vps := pes(idVideo, 0, -1, append(bytes.Clone(sc4), r.unit(32, 24, vpsStart...)...))
			if testH264 {
				r.streamMap(avcStreamType)
			}
			r.add(vps, vps)
		}
		times := make([]byte, 10)
		times[0], times[5] = 0x31, 0x11
		writeTime(times, 90000+shown*3600)
		writeTime(times[5:], int64(90000+(i-3)*3600))
		p := slices.Concat(clear[:7], []byte{0xC0, 10}, times, clear[11:])
		n := len(p) - 6
		p[4], p[5] = byte(n>>8), byte(n)
		r.add(p, p)
		r.frames++
	}
	if st := check(t, r, bytes.NewReader(r.in)); st.TimeJumps != 0 || st.Duration != 8*0.04 {
		t.Errorf("%+v", st)
	}
}

func TestUnsupportedAudio(t *testing.T) {
	for typ, off := range map[byte]bool{0x90: false, 0x91: false, 0x96: true, 0x0F: true} {
		r := sample(1000)
		in := bytes.ReplaceAll(r.in, []byte{0x90, 0xC0, 0, 0}, []byte{typ, 0xC0, 0, 0})
		_, st, err := decrypt(bytes.NewReader(in), testKey)
		want := Stats{AudioPackets: r.audio}
		if off {
			want = Stats{UnsupportedAudio: r.audio, AudioType: typ}
		}
		if err != nil || st.AudioPackets != want.AudioPackets || st.UnsupportedAudio != want.UnsupportedAudio || st.AudioType != want.AudioType {
			t.Errorf("typ %#x: %+v, %v", typ, st, err)
		}
	}
}
