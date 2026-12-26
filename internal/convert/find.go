package convert

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/outrider007/hikconv/internal/hik"
	"github.com/outrider007/hikconv/internal/lang"
)

// UnreadableError vyjmenovává soubory a složky, které nešly otevřít. Mohla v nich být
// nahrávka, proto se o nich musí uživatel dozvědět; ostatní nálezy tím neztrácejí platnost.
type UnreadableError struct{ Paths []string }

func (e *UnreadableError) Error() string {
	return lang.T("nejde přečíst (chybí práva, soubor používá jiný program, nebo je vadný disk): ",
		"cannot be read (missing rights, used by another program, or a bad disk): ") + strings.Join(e.Paths, ", ")
}

// Systémové složky Windows v kořeni každého disku, kam se běžný uživatel nikdy nedostane.
func systemDir(name string) bool {
	return strings.EqualFold(name, "System Volume Information") || strings.EqualFold(name, "$RECYCLE.BIN")
}

// FindRecordings vrátí seřazené nahrávky ze zadaných souborů a složek (rekurzivně).
// Každou nahrávku jen jednou. Ve složkách se přeskočí vše, co nahrávka není, tedy
// i vlastní a dočasné výstupy; u výslovně zadaného souboru je to chyba.
// Když něco ve složce nejde přečíst, vrátí nálezy i *UnreadableError.
func FindRecordings(ctx context.Context, paths []string) ([]string, error) {
	type result struct {
		found []string
		err   error
	}
	done := make(chan result, 1)
	// Čtení z nedostupného síťového disku nejde přerušit, proto se na něj po zrušení nečeká.
	go func() {
		found, err := findRecordings(ctx, paths)
		done <- result{found, err}
	}()
	select {
	case r := <-done:
		return r.found, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func findRecordings(ctx context.Context, paths []string) ([]string, error) {
	s := search{ctx: ctx, seen: map[string]bool{}}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if path != "" && filepath.VolumeName(path) == path {
			// Holé „D:“ znamená aktuální složku na disku D; bez úplné cesty by se špatně skládaly nálezy.
			if abs, err := filepath.Abs(path); err == nil {
				path = abs
			}
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if err := checkRecording(path); err != nil {
				return nil, err
			}
			s.add(path)
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		s.folder(path, entries)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	slices.Sort(s.found)
	if len(s.unreadable) > 0 {
		return s.found, &UnreadableError{s.unreadable}
	}
	return s.found, nil
}

type search struct {
	ctx               context.Context
	found, unreadable []string
	seen              map[string]bool
}

func (s *search) add(path string) {
	id := path
	if abs, err := filepath.Abs(path); err == nil {
		id = abs
	}
	if real, err := filepath.EvalSymlinks(id); err == nil {
		id = real
	}
	if !s.seen[id] {
		s.seen[id] = true
		s.found = append(s.found, path)
	}
}

// folder projde obsah složky. Co nejde přečíst, si jen poznamená a pokračuje dál.
// WalkDir se nehodí: odmítá zadanou složku, která je symlink, a s DirFS i podsložky,
// jejichž název není platné UTF-8.
func (s *search) folder(path string, entries []os.DirEntry) {
	for _, entry := range entries {
		if s.ctx.Err() != nil {
			return
		}
		full := filepath.Join(path, entry.Name())
		if !entry.IsDir() {
			err := checkRecording(full)
			if err == nil {
				s.add(full)
			} else if !errors.Is(err, hik.ErrNotHikvision) {
				s.failed(full, err)
			}
			continue
		}
		if systemDir(entry.Name()) {
			continue
		}
		inside, err := os.ReadDir(full) // při chybě vrátí aspoň to, co přečíst šlo
		if err != nil {
			s.failed(full, err)
		}
		s.folder(full, inside)
	}
}

func (s *search) failed(path string, err error) {
	if !errors.Is(err, fs.ErrNotExist) { // mezitím smazaný soubor nebo odkaz, který nikam nevede
		s.unreadable = append(s.unreadable, path)
	}
}

// checkRecording doplní k chybě cestu.
func checkRecording(path string) error {
	err := hik.Check(path)
	if errors.Is(err, hik.ErrNotHikvision) {
		return fmt.Errorf("%s: %w", path, err)
	}
	return err // chyby systému cestu už obsahují
}
