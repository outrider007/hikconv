package hik

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func useH264(t *testing.T) {
	testH264 = true
	t.Cleanup(func() { testH264 = false })
}

// TestH264 pustí obecné testy znovu s nahrávkami v H.264.
func TestH264(t *testing.T) {
	useH264(t)
	for name, test := range map[string]func(*testing.T){
		"PESSizes": TestDecryptPESSizes, "SmallReads": TestDecryptSmallReads, "Unencrypted": TestDecryptUnencrypted,
		"ManyUnitsInOnePES": TestDecryptManyUnitsInOnePES, "TinySlices": TestDecryptTinySlices,
		"Truncated": TestDecryptTruncated, "EndsBetweenSlices": TestDecryptEndsBetweenSlices, "Key": TestDecryptKey,
		"Resync": TestDecryptResync, "StartsMidStream": TestDecryptStartsMidStream, "PTSWrap": TestDecryptPTSWrap,
		"PendingLimit": TestDecryptPendingLimit, "Damage": TestDamageIsReported, "LeadIn": TestLeadInIsReported,
		"LostFirstSlice": TestLostFirstSlice, "Gaps": TestGapsAreReported, "TimeJumps": TestTimeJumps,
		"AudioInsideGap": TestAudioInsideGap, "ReorderedFrames": TestReorderedFrames, "UnsupportedAudio": TestUnsupportedAudio,
	} {
		t.Run(name, test)
	}
}

// Krátké SPS je čitelné, klíč se pak musí ověřit až na klíčovém snímku.
func TestH264ShortSPS(t *testing.T) {
	useH264(t)
	r := newRecording(1000)
	for i := range 40 {
		r.pack()
		pts := r.pts
		if i%10 == 0 {
			r.streamMap(avcStreamType)
			r.video(true, sc4, []byte{0x67, 0x42, 0, 0x1E, 0x95, 0xA8}, pts)
			r.video(true, sc4, []byte{0x68, 0xCE, 0x3C, 0x80}, -1)
			r.video(true, sc4, r.unit(19, 3000, 0x88), -1)
		} else {
			r.video(true, sc4, r.unit(1, 3000, 0x9A), pts)
		}
		r.endFrame()
	}
	if st := check(t, r, bytes.NewReader(r.in)); st.Codec != H264 || st.Undecryptable != 0 {
		t.Errorf("%+v", st)
	}
	for _, key := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		if out, st, err := decrypt(bytes.NewReader(r.in), key); !errors.Is(err, ErrWrongKey) || len(out) > 0 {
			t.Errorf("klíč %q: %+v, %v, zapsáno %d B", key, st, err, len(out))
		}
	}
}

func TestH264Undecryptable(t *testing.T) {
	useH264(t)
	r := newRecording(1000)
	var keyFrames []int
	for i := range 100 {
		if i%25 == 0 {
			keyFrames = append(keyFrames, len(r.in))
		}
		r.frame(true, i%25 == 0, 300, 300)
	}
	in := bytes.Clone(r.in)
	in[keyFrames[2]+bytes.Index(in[keyFrames[2]:], sc4)+4] ^= 0xFF
	_, st, err := decrypt(bytes.NewReader(in), testKey)
	if err != nil || st.Frames != 75 || st.Undecryptable != 1 || st.Gaps != 1 {
		t.Errorf("poškozené SPS: %+v, %v", st, err)
	}

	// Nahrávka bez klíčového snímku nesmí svádět vinu na klíč.
	r = newRecording(1000)
	r.pack()
	r.streamMap(avcStreamType)
	for range 20 {
		r.frame(true, false, 300, 300)
	}
	if _, _, err := decrypt(bytes.NewReader(r.in), testKey); err != ErrNoVideo {
		t.Errorf("bez klíčového snímku: %v", err)
	}
	if _, _, err := decrypt(bytes.NewReader(r.in), "jiny"); err != ErrWrongKey {
		t.Errorf("bez klíčového snímku a se špatným klíčem: %v", err)
	}
}

func TestCodec(t *testing.T) {
	useH264(t)
	avc := sample(1000)
	// Bez mapy proudů se H.264 pozná podle čitelného SPS.
	r := newRecording(1000)
	r.pack()
	r.video(false, sc4, r.unit(32, 24), r.pts)
	r.video(false, sc4, r.unit(19, 300, 0x88), -1)
	r.endFrame()
	if st := check(t, r, bytes.NewReader(r.in)); st.Codec != H264 {
		t.Errorf("bez mapy: %+v", st)
	}

	noMap := r.in
	testH264 = false
	hevc := sample(1000)
	for name, c := range map[string]struct {
		in   []byte
		want Codec
	}{"H.264": {avc.in, H264}, "H.264 bez mapy": {noMap, H264}, "H.265": {hevc.in, H265}, "bez mapy": {hevc.in[:headerSize], H265}, "jiný soubor": {[]byte("x"), H265}} {
		path := filepath.Join(t.TempDir(), "x")
		if err := os.WriteFile(path, c.in, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := Probe(path); got != c.want {
			t.Errorf("%s: %s", name, got)
		}
	}

	both := slices.Concat(hevc.in, avc.in[headerSize:])
	if _, _, err := decrypt(bytes.NewReader(both), testKey); err != ErrCodecChanged {
		t.Errorf("změna formátu: %v", err)
	}
}

// Změna formátu se musí poznat i po poškozeném klíčovém snímku a po části, která nejde odšifrovat.
func TestCodecChangeAfterDamage(t *testing.T) {
	useH264(t)
	avc := sample(1000)
	testH264 = false
	for name, broken := range map[string][]int{"poškozený poslední snímek": {1}, "nečitelný začátek": {0, 1}} {
		r := newRecording(1000)
		for i := range 20 {
			r.frame(true, i%10 == 0, 300, 300)
		}
		for _, n := range broken {
			breakVPS(t, r.in, n)
		}
		both := slices.Concat(r.in, avc.in[headerSize:])
		if _, _, err := decrypt(bytes.NewReader(both), testKey); err != ErrCodecChanged {
			t.Errorf("%s: %v", name, err)
		}
	}
}
