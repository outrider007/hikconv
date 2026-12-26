package hik

import (
	"bytes"
	"slices"
)

// Shape je čára nebo oblast, kterou má kamera nastavenou pro detekci (VCA).
type Shape struct {
	Closed bool    // oblast, její poslední bod se spojuje s prvním
	Points []Point // aspoň dva
}

func (s Shape) equal(t Shape) bool { return s.Closed == t.Closed && slices.Equal(s.Points, t.Points) }

// Point je místo v obraze jako podíl jeho šířky a výšky, 0 až 1.
type Point struct{ X, Y float64 }

// Rules jsou tvary platné od času At v sekundách od prvního snímku na výstupu.
type Rules struct {
	At     float64
	Shapes []Shape
}

var (
	privateVCA = []byte{0, 3}
	rulesStart = []byte{0x23, 0x25, 0, 2, 0, 0, 0, 0}
)

// parseRules přečte tvary z obsahu privátního paketu. Hodnota found říká, že v něm tvary
// mají být, ok že jsou celé a dávají smysl. Popis formátu je v docs/format.md.
func parseRules(b []byte) (shapes []Shape, found, ok bool) {
	if !bytes.HasPrefix(b, privateVCA) {
		return nil, false, false
	}
	_, b, found = bytes.Cut(b, rulesStart)
	if !found {
		return nil, false, false
	}
	if len(b) < 2 {
		return nil, true, false
	}
	count := int(b[0])
	b = b[2:]
	const head, point, tail = 3, 4, 5
	for range count {
		if len(b) < head {
			return nil, true, false
		}
		n := int(b[1] >> 3)
		if b[1]&7 != 0 || n < 2 || len(b) < head+n*point+tail {
			return nil, true, false
		}
		s := Shape{Closed: b[0]&0x40 != 0}
		for p := b[head:][:n*point]; len(p) > 0; p = p[point:] {
			if p[0]&0x80 == 0 || p[2]&0x80 == 0 {
				return nil, true, false
			}
			s.Points = append(s.Points, Point{coordinate(p), coordinate(p[2:])})
		}
		shapes = append(shapes, s)
		b = b[head+n*point+tail:]
	}
	return shapes, true, true
}

func coordinate(b []byte) float64 {
	return float64(int(b[0]&0x7F)<<8|int(b[1])) / (1 << 15)
}
