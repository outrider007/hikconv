package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/outrider007/hikconv/internal/lang"
)

const keyName = "SIFROVACI_KLIC"

// loadKey najde šifrovací klíč. Chybějící klíč není chyba: nešifrované nahrávky ho nepotřebují.
// Výslovně zadaný soubor má přednost před proměnnou prostředí, ta před výchozími .env.
// Výchozí .env, který nejde přečíst, se přeskočí s poznámkou do notes: bývá to třeba složka
// s prostředím Pythonu, která s klíčem nesouvisí.
func loadKey(envFile string, notes io.Writer) (string, error) {
	if envFile != "" {
		key, err := keyFromFile(envFile)
		if err == nil && key == "" {
			err = fmt.Errorf(lang.T("v souboru %s chybí %s", "the file %s does not contain %s"), envFile, keyName)
		}
		return key, err
	}
	// Claude Desktop předá nevyplněné nastavení jako nerozvinutý text ${user_config...}.
	if key := strings.TrimSpace(os.Getenv(keyName)); key != "" && !strings.HasPrefix(key, "${") {
		return key, nil
	}
	candidates := []string{".env"}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), ".env"))
	}
	for _, path := range candidates {
		key, err := keyFromFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(notes, lang.T("Pozor: přeskakuji %s, %v\n", "Warning: skipping %s, %v\n"), path, err)
		}
		if key != "" {
			return key, nil
		}
	}
	return "", nil
}

func keyFromFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf(lang.T("nejde přečíst soubor s klíčem: %w", "the file with the key cannot be read: %w"), err)
	}
	return parseKey(decodeText(data)), nil
}

func parseKey(text string) string {
	for line := range strings.Lines(text) {
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		name = strings.TrimSpace(strings.TrimPrefix(name, "export "))
		if !ok || name != keyName {
			continue
		}
		value = strings.TrimSpace(value)
		if n := len(value); n >= 2 && (value[0] == '"' || value[0] == '\'') && value[n-1] == value[0] {
			value = value[1 : n-1]
		}
		return value
	}
	return ""
}

// decodeText zvládne i soubory z Windows: Poznámkový blok přidává BOM, starší PowerShell píše UTF-16.
func decodeText(data []byte) string {
	for _, enc := range []struct {
		bom   string
		order binary.ByteOrder
	}{{"\xFF\xFE", binary.LittleEndian}, {"\xFE\xFF", binary.BigEndian}} {
		rest, ok := bytes.CutPrefix(data, []byte(enc.bom))
		if !ok {
			continue
		}
		units := make([]uint16, len(rest)/2)
		for i := range units {
			units[i] = enc.order.Uint16(rest[2*i:])
		}
		return string(utf16.Decode(units))
	}
	return string(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")))
}
