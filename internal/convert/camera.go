package convert

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// cameraMake je výrobce do údajů o videu: nahrávky v tomhle formátu dělá jen Hikvision.
const cameraMake = "Hikvision"

// camera vrátí název kamery pro danou nahrávku, prázdný = neznámý.
func (o Options) camera(input string) string {
	if name := cleanName(o.Camera); name != "" {
		return name
	}
	return CameraName(input)
}

// CameraName vyčte název kamery z části názvu souboru před časy. NVR ji ukládá mezi dvě kopie
// svého názvu (NVR_Dvůr_NVR_…), přehrávač místo ní píše jen den záznamu (20260110_…).
func CameraName(filename string) string {
	base := filepath.Base(filename)
	m := nameTimes.FindStringSubmatchIndex(base)
	if m == nil {
		return ""
	}
	parts := strings.Split(base[:m[0]], "_")
	if day := base[m[2] : m[2]+8]; parts[len(parts)-1] == day {
		parts = parts[:len(parts)-1]
	}
	// Název NVR může sám obsahovat podtržítka.
	for n := 1; 2*n < len(parts); n++ {
		if slices.Equal(parts[:n], parts[len(parts)-n:]) {
			parts = parts[n : len(parts)-n]
			break
		}
	}
	return cleanName(strings.Join(parts, "_"))
}

func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	return strings.TrimSpace(name)
}
