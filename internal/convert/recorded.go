package convert

import (
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

const nameLayout = "20060102150405"

var nameTimes = regexp.MustCompile(`(?:^|_)(\d{14})_(\d{14})(?:[_.]|$)`)

// RecordedAt vyčte z názvu souboru začátek nahrávky v zóně loc (nil = time.Local).
func RecordedAt(filename string, loc *time.Location) (time.Time, bool) {
	t, _, ok := recordedAt(filename, loc)
	return t, ok
}

// recordedAt navíc vrací, zda je čas nejednoznačný (hodina, která se na podzim opakuje).
func recordedAt(filename string, loc *time.Location) (t time.Time, ambiguous, ok bool) {
	if loc == nil {
		loc = time.Local
	}
	wall, _, ok := nameRange(filename)
	if !ok {
		return time.Time{}, false, false
	}
	// Rok mimo rozsah znamená, že rekordér neměl nastavené hodiny.
	if wall.Year() < 2000 || wall.Year() >= 2040 {
		return time.Time{}, false, false
	}

	times := wallTimes(wall, loc)
	return times[0], len(times) > 1, true
}

// wallTimes vrátí okamžiky, kdy hodiny v zóně loc ukazovaly wall: na podzim můžou být dva.
// time.Date při změně času nezaručuje, který vybere, proto se zkusí posun platný den předem
// i den poté.
func wallTimes(wall time.Time, loc *time.Location) []time.Time {
	before := withOffsetAt(wall, wall.Add(-24*time.Hour), loc)
	after := withOffsetAt(wall, wall.Add(24*time.Hour), loc)
	beforeOK, afterOK := sameWall(before, wall), sameWall(after, wall)
	switch {
	case beforeOK && afterOK && !before.Equal(after):
		return []time.Time{before, after}
	case !beforeOK && afterOK:
		return []time.Time{after}
	}
	// Čas přeskočený na jaře neexistuje; posun platný předtím odpovídá hodinám,
	// které se na letní čas ještě nepřestavily.
	return []time.Time{before}
}

// nameRange vyčte z názvu souboru začátek a konec nahrávky na hodinách rekordéru.
func nameRange(filename string) (start, end time.Time, ok bool) {
	m := nameTimes.FindStringSubmatch(filepath.Base(filename))
	if m == nil {
		return time.Time{}, time.Time{}, false
	}
	start, startErr := time.Parse(nameLayout, m[1])
	end, endErr := time.Parse(nameLayout, m[2])
	return start, end, startErr == nil && endErr == nil
}

// tail říká, jak délka obrazu odpovídá času konce v názvu souboru.
type tail struct {
	named   float64 // délka podle názvu v sekundách, u unsure ta delší možná
	missing bool    // obraz je nápadně kratší
	unsure  bool    // čas se kvůli konci letního času opakuje a obraz odpovídá jen kratší možnosti
}

// checkTail porovná délku podle názvu s obrazem, který trvá covered sekund. Rezerva
// pokrývá zaokrouhlení názvu a useknutý poslední snímek.
func checkTail(filename string, covered float64, loc *time.Location) tail {
	const tolerance = 2
	if loc == nil {
		loc = time.Local
	}
	start, end, ok := nameRange(filename)
	if !ok {
		return tail{}
	}
	var longer []float64 // možné délky, na které obraz nestačí
	matches := false
	for _, from := range wallTimes(start, loc) {
		for _, to := range wallTimes(end, loc) {
			named := to.Sub(from).Seconds()
			switch {
			case named < 0:
			case named-covered > tolerance:
				longer = append(longer, named)
			case covered-named <= tolerance:
				matches = true
			}
		}
	}
	if len(longer) == 0 {
		return tail{}
	}
	return tail{named: slices.Min(longer), missing: !matches, unsure: matches}
}

func withOffsetAt(wall, at time.Time, loc *time.Location) time.Time {
	_, offset := at.In(loc).Zone()
	return wall.Add(-time.Duration(offset) * time.Second).In(loc)
}

func sameWall(t, wall time.Time) bool {
	return t.Format(nameLayout) == wall.Format(nameLayout)
}
