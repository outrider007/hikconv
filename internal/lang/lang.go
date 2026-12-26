// Package lang vybírá jazyk hlášení: na českém systému česky, jinde anglicky.
// Obě znění stojí v kódu vedle sebe, aby se při úpravě nezapomnělo na druhé.
package lang

import (
	"os"
	"strings"
)

var czech = isCzech(os.Getenv("HIKCONV_LANG"), systemLanguage)

func isCzech(override string, system func() string) bool {
	switch strings.ToLower(override) {
	case "cs":
		return true
	case "en":
		return false
	}
	name, _, _ := strings.Cut(strings.ReplaceAll(system(), "-", "_"), "_")
	name, _, _ = strings.Cut(name, ".")
	return strings.EqualFold(name, "cs")
}

// SetCzech přepne jazyk; slouží testům, které porovnávají znění hlášení.
func SetCzech(on bool) { czech = on }

// T vrátí text v jazyce uživatele.
func T(cs, en string) string {
	if czech {
		return cs
	}
	return en
}

// Decimal přepíše v čísle desetinnou tečku podle zvyklostí jazyka.
func Decimal(number string) string {
	if czech {
		return strings.Replace(number, ".", ",", 1)
	}
	return number
}

type message struct{ cs, en string }

func (m *message) Error() string { return T(m.cs, m.en) }

// NewError je errors.New se dvěma zněními. Každá chyba je jiná hodnota, takže funguje errors.Is.
func NewError(cs, en string) error { return &message{cs, en} }
