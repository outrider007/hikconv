package hik

import (
	"bytes"
	"reflect"
	"slices"
	"testing"
)

// rulesBody složí obsah privátního paketu s tvary.
func rulesBody(shapes ...Shape) []byte {
	b := append([]byte{0, 3, 9, 9, 9, 9}, rulesStart...)
	b = append(b, byte(len(shapes)), 0)
	for i, s := range shapes {
		flag := byte(0)
		if s.Closed {
			flag = 0x40
		}
		b = append(b, flag, byte(len(s.Points)<<3), byte(i+1))
		for _, p := range s.Points {
			for _, v := range []float64{p.X, p.Y} {
				n := int(v * (1 << 15))
				b = append(b, 0x80|byte(n>>8), byte(n))
			}
		}
		b = append(b, 0, 0, 0, 0, 0)
	}
	return b
}

var (
	testLine = Shape{Points: []Point{{0.25, 0.5}, {0.75, 0.125}}}
	testArea = Shape{Closed: true, Points: []Point{{0, 0}, {0.5, 0}, {0.5, 0.5}, {0, 0.75}}}
)

func TestParseRules(t *testing.T) {
	for _, want := range [][]Shape{nil, {testLine}, {testLine, testArea, testLine}} {
		b := rulesBody(want...)
		if got, found, ok := parseRules(append(b, 1, 2, 3)); !found || !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%v: %v %v %v", want, got, found, ok)
		}
		start := bytes.Index(b, rulesStart) + len(rulesStart)
		for cut := range b {
			if _, found, ok := parseRules(b[:cut]); ok || found != (cut >= start) {
				t.Errorf("useknuté na %d B: %v %v", cut, found, ok)
			}
		}
	}
	good := rulesBody(testLine)
	shape := bytes.Index(good, rulesStart) + len(rulesStart) + 2
	for name, edit := range map[string]func(b []byte){
		"víc tvarů":        func(b []byte) { b[shape-2] = 200 },
		"moc bodů":         func(b []byte) { b[shape+1] = 31 << 3 },
		"jeden bod":        func(b []byte) { b[shape+1] = 1 << 3 },
		"zbytek v počtu":   func(b []byte) { b[shape+1] |= 1 },
		"souřadnice":       func(b []byte) { b[shape+3] &= 0x7F },
		"druhá souřadnice": func(b []byte) { b[shape+5] &= 0x7F },
	} {
		b := slices.Clone(good)
		edit(b)
		if shapes, found, ok := parseRules(b); ok || !found || shapes != nil {
			t.Errorf("%s: %v %v %v", name, shapes, found, ok)
		}
	}
	if _, found, _ := parseRules([]byte{0, 4, 0x23, 0x25, 0, 2, 0, 0, 0, 0, 0, 0}); found {
		t.Error("jiný druh privátních dat")
	}
}

func TestRulesInStats(t *testing.T) {
	r := newRecording(1000)
	put := func(b []byte) { r.add(pes(idPrivate, 0, r.pts, b), nil) }
	line := []Shape{testLine}
	for i := range 20 {
		switch {
		case i == 7:
			put(rulesBody(testLine)[:20]) // poškozený paket čáry nezmění
		case i < 10:
			put(rulesBody(testLine))
		case i < 15:
			put(rulesBody(testLine, testArea))
		default:
			put(rulesBody())
		}
		r.private()
		r.frame(true, i == 0, 300, 300)
	}
	st := check(t, r, bytes.NewReader(r.in))
	if st.BadRules != 1 || len(st.Rules) != 3 {
		t.Fatalf("%+v", st)
	}
	want := []Rules{{0, line}, {9 * 0.04, []Shape{testLine, testArea}}, {14 * 0.04, nil}}
	for i, w := range want {
		// Změna smí platit už od snímku před ní.
		if got := st.Rules[i]; !reflect.DeepEqual(got.Shapes, w.Shapes) || got.At < w.At-1e-9 || got.At > w.At+0.041 {
			t.Errorf("%d: %+v, čekáno %+v", i, got, w)
		}
	}
}
