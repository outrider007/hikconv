// Package hik čte nahrávky z Hikvision NVR (IMKH + MPEG-PS) a odstraňuje z nich šifrování.
package hik

import (
	"sync/atomic"

	"github.com/outrider007/hikconv/internal/lang"
)

var (
	ErrNotHikvision     = lang.NewError("soubor není nahrávka z Hikvision (chybí hlavička IMKH)", "the file is not a Hikvision recording (the IMKH header is missing)")
	ErrMissingKey       = lang.NewError("nahrávka je šifrovaná, ale chybí šifrovací klíč (SIFROVACI_KLIC v .env)", "the recording is encrypted, but the encryption key is missing (SIFROVACI_KLIC in .env)")
	ErrWrongKey         = lang.NewError("šifrovací klíč k této nahrávce nesedí", "the encryption key does not fit this recording")
	ErrUnsupportedCodec = lang.NewError("nepodporovaný formát obrazu (podporované jsou jen H.264 a H.265)", "unsupported video format (only H.264 and H.265 are supported)")
	ErrCodecChanged     = lang.NewError("formát obrazu se během nahrávky změnil; stáhni z NVR každou část zvlášť", "the video format changes during the recording; download each part from the NVR separately")
	ErrNoVideo          = lang.NewError("v nahrávce není žádný úplný snímek", "there is no complete frame in the recording")
)

// Options jsou volby pro Decrypt.
type Options struct {
	Key    string        // může být prázdný u nešifrovaných nahrávek
	Frames *atomic.Int64 // průběžně se zvyšuje o zapsané snímky, může být nil
}

// Stats popisuje, co Decrypt zapsal na výstup.
type Stats struct {
	Codec             Codec   // formát obrazu
	Frames            int     // počet úplných snímků (přístupových jednotek) na výstupu
	Duration          float64 // čas mezi prvním a posledním snímkem na výstupu v sekundách
	AudioPackets      int     // počet zvukových paketů na výstupu
	Encrypted         bool    // vstup obsahoval šifrované pakety
	DroppedIncomplete bool    // poslední useknutý snímek byl zahozen
	Skipped           int64   // bajty, které uprostřed nahrávky nešly přečíst (poškozený soubor)
	IncompleteFrames  int     // snímky uvnitř nahrávky s jiným počtem řezů, než je obvyklé
	LeadIn            float64 // sekundy obrazu před prvním klíčovým snímkem, které na výstupu nejsou
	Gaps              int     // nápadně dlouhé mezery mezi sousedními snímky
	GapSeconds        float64 // jejich celková délka
	TimeJumps         int     // časové značky, které nenavazovaly a na výstupu jsou srovnané
	Undecryptable     int     // klíčové snímky, které nešly odšifrovat, přestože jiné ano
	LostTail          float64 // sekundy obrazu za posledním snímkem na výstupu, které nešly přečíst
	UnsupportedAudio  int     // vynechané zvukové pakety v jiném formátu než G.711
	AudioType         byte    // typ takového zvuku podle mapy proudů
	Rules             []Rules // čáry VCA, nový záznam při každé změně
	BadRules          int     // pakety, ve kterých čáry nešly přečíst
	LockedPrivate     int     // šifrované privátní pakety; můžou v nich být čáry, přečíst je neumíme
}

// Decrypt je implementován v decrypt.go:
//
//	func Decrypt(ctx context.Context, r io.Reader, w io.Writer, opts Options) (Stats, error)
//
// Zapisuje hlavičku IMKH a MPEG-PS bez šifrování a bez privátních dat (0xBD).
//
//	func Check(path string) error
//	func IsRecording(path string) bool
//	func Probe(path string) Codec
//
// Rychle zjistí podle hlavičky, zda jde o nahrávku. Check odliší i soubor, který nejde přečíst.
